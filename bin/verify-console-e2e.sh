#!/bin/sh
# verify-console-e2e.sh — 控制台的**浏览器**端到端测试（Playwright）
#
# 干什么:
#   真浏览器打开控制台，把四个视图的按钮**点一遍**，断言：
#     - console 里没有 error
#     - 没有未捕获异常
#     - 没有失败的请求 / 5xx
#     - 破坏性流程（删除 / 阈值删 / 整项目删 / 恢复 / 清空）结果正确
#
# 为什么要它:
#   Go 侧单测验 API，验不到"点了按钮会不会报错"。跨设备恢复那个 bug 就是
#   API 全绿、页面一点就炸 —— 只能靠真浏览器兜。
#
# 在哪跑:
#   **容器里**（跟 bin/demo-sessions-docker.sh 同一套合成数据）。测试要删数据，
#   绝不在真实 HOME 上跑。
#
# 用法:
#   bin/verify-console-e2e.sh              # 起容器 → 跑测试 → 拆容器
#   KEEP=1 bin/verify-console-e2e.sh       # 跑完保留容器（想自己点）
#
# 依赖:
#   node + npm（装 playwright-core）、chromium（playwright 浏览器缓存）
#   缺依赖 → **跳过**（退出码 0 + 明确说明），别让 CI 因为没浏览器就红。
set -eu

PROG=$(basename "$0")
REPO=$(cd "$(dirname "$0")/.." && pwd)
E2E_DIR="$REPO/internal/web/e2e"
PORT=${PORT:-14320}
IMG=ccl-console-e2e:latest
CTR=ccl-console-e2e
CTX=$(mktemp -d)
DATA_DIR="$CTX/projects"

skip() { printf '\033[33m跳过\033[0m %s\n' "$1"; exit 0; }

command -v node >/dev/null 2>&1 || skip "node 不在 PATH"
command -v npm  >/dev/null 2>&1 || skip "npm 不在 PATH"
command -v docker >/dev/null 2>&1 || skip "docker 不在 PATH"
command -v curl >/dev/null 2>&1 || skip "curl 不在 PATH"

# ---- 1. playwright-core ----------------------------------------------------

if [ ! -d "$E2E_DIR/node_modules/playwright-core" ]; then
    printf '装 playwright-core（第一次要联网）...\n'
    ( cd "$E2E_DIR" && npm install --no-audit --no-fund --loglevel=error ) \
        || skip "装不上 playwright-core（没网？）"
fi

# ---- 2. chromium -----------------------------------------------------------

CHROMIUM=""
if [ -n "${CHROMIUM:-}" ] && [ -x "$CHROMIUM" ]; then
    :
else
    for d in "$HOME"/.cache/ms-playwright/chromium-*; do
        [ -d "$d" ] || continue
        for rel in chrome-linux64/chrome chrome-linux/chrome; do
            if [ -x "$d/$rel" ]; then CHROMIUM="$d/$rel"; fi
        done
    done
fi
[ -n "$CHROMIUM" ] || skip "找不到 chromium（跑 npx playwright install chromium，或设 CHROMIUM=）"

# ---- 3. 起容器（合成数据）-------------------------------------------------

printf '构建测试镜像...\n'
( cd "$REPO" && CGO_ENABLED=0 go build -trimpath -o "$CTX/ccl" ./cmd/cc-launcher )

# 合成数据复用 demo 脚本的生成器（同一套形态 → 测的就是真会部署的形态）
DEMO_DIR="$CTX/demo"
DEMO_DIR="$DEMO_DIR" sh "$REPO/bin/demo-sessions-docker.sh" --generate-only >/dev/null 2>&1 \
    || { printf '演示数据生成失败\n' >&2; exit 2; }

# 灌一批**遥测**（sessions + metrics）：容器里只挂 Claude Code 的会话记录，
# 没有遥测 → 用量趋势图是空的，"悬停柱子出全部明细"这种 DOM 事件链根本无从
# 验证（Go 侧单测验不到 DOM —— 2026-11-30 跨设备恢复那个 bug 就是 API 全绿、
# 页面一点就炸）。
STATE_DIR="$CTX/state"
mkdir -p "$STATE_DIR"
( cd "$REPO" && CGO_ENABLED=0 go build -trimpath -o "$CTX/dbinspect" ./cmd/dbinspect )
"$CTX/dbinspect" seed --db "$STATE_DIR/telemetry.db" --days 7 >/dev/null \
    || { printf '遥测数据生成失败\n' >&2; exit 2; }

cat > "$CTX/Dockerfile" <<EOF
FROM alpine:3.20
COPY ccl /usr/local/bin/ccl
ENV HOME=/home/test
RUN mkdir -p /home/test/.claude && chmod 777 /home/test /home/test/.claude
EXPOSE 4318
CMD ["/usr/local/bin/ccl", "serve"]
EOF

docker build -q -t "$IMG" "$CTX" >/dev/null
docker rm -f "$CTR" >/dev/null 2>&1 || true
docker run -d --name "$CTR" -p "127.0.0.1:$PORT:4318" \
    --user "$(id -u):$(id -g)" \
    -v "$DEMO_DIR/.claude/projects:/home/test/.claude/projects" \
    -v "$STATE_DIR:/home/test/.cc-launcher" "$IMG" >/dev/null

cleanup() {
    # **KEEP=1 时两样都要留着**：容器**和**它的数据源目录。
    #
    # 曾经只按 KEEP 决定删不删容器，却**无条件** `rm -rf "$CTX"` —— 而
    # telemetry.db 是从 $CTX 里**挂载**进容器的（`-v "$STATE_DIR:/home/test/.cc-launcher"`），
    # 源目录一删，容器里的数据就没了 → 页面报 "telemetry db 不存在"，
    # KEEP=1「留着容器自己点」这个功能等于**坏着**（2026-12-08 实测）。
    if [ "${KEEP:-0}" != "1" ]; then
        docker rm -f "$CTR" >/dev/null 2>&1 || true
        rm -rf "$CTX"
    else
        printf '\n容器与数据都保留着：%s（数据在 %s）\n' "$CTR" "$CTX"
    fi
}
trap cleanup EXIT INT TERM

i=0
CODE=""
while [ $i -lt 60 ]; do
    CODE=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/ui" 2>/dev/null || true)
    if [ -n "$CODE" ] && [ "$CODE" != "000" ]; then break; fi
    i=$((i+1)); sleep 0.25
done
if [ -z "$CODE" ] || [ "$CODE" = "000" ]; then
    printf 'daemon 没起来\n' >&2
    docker logs "$CTR" >&2 || true
    exit 2
fi

TOKEN=$(docker exec "$CTR" cat /home/test/.cc-launcher/web-token)
printf 'daemon 就绪：http://127.0.0.1:%s（token 已取）\n\n' "$PORT"

# ---- 4. 跑测试 ------------------------------------------------------------

set +e
BASE_URL="http://127.0.0.1:$PORT" TOKEN="$TOKEN" CHROMIUM="$CHROMIUM" \
    PROJECTS_DIR="$DEMO_DIR/.claude/projects" \
    node --test "$E2E_DIR/console.test.mjs"
RC=$?
set -e

if [ "${KEEP:-0}" = "1" ]; then
    printf '\n容器保留着：%s（地址 http://127.0.0.1:%s/ui?token=%s）\n' "$CTR" "$PORT" "$TOKEN"
fi
exit $RC
