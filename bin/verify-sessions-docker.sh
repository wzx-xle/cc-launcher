#!/bin/sh
# verify-sessions-docker.sh — 会话视图的**销毁性**验收（全在 Docker 里跑）
#
# 为什么必须隔离:
#
#   会话视图的验收包含**删除**——而删的是 `~/.claude/projects/` 下的真实会话
#   转录。那是用户的历史对话，**不可再生**（没有云端副本，回收站清空即永久
#   丢失）。在真实 HOME 上跑删除类验收，等于拿用户数据做实验。
#
#   本脚本把整条链路（daemon + 假会话数据）关进容器：
#
#     - 容器里是**合成**的 ~/.claude/projects（3 个会话 + 附属目录 + memory/）
#     - 容器里跑**真的 daemon**（ccl serve，:4318）
#     - 宿主只通过 HTTP 驱动它，断言全部在容器内状态上核对
#
#   宿主上**只做只读**的真机检查（GET /api/sessions 等）——读不坏东西。
#
# 用法:
#   bin/verify-sessions-docker.sh            # 跑全部验收
#   CCL_BIN=/path/to/ccl bin/verify-sessions-docker.sh   # 用现成的 binary
#
# 退出码: 0 = 全部通过；1 = 有断言失败；2 = 环境不满足（缺 docker 等）
set -eu

PROG=$(basename "$0")
REPO=$(cd "$(dirname "$0")/.." && pwd)
IMG=ccl-sessions-verify:latest
CTR=ccl-sessions-verify
CTX=$(mktemp -d)
PORT=""

# ---- 小工具 --------------------------------------------------------------

pass=0
fail=0

# ok / bad **总是返回 0** —— 失败数记在计数器里，最后按计数器决定退出码。
# （返回非 0 会让 `set -e` 在断言处直接退出，后面的断言就都跑不到了。）
ok() {
    pass=$((pass+1))
    printf '  \033[32mPASS\033[0m %s\n' "$1"
    return 0
}
bad() {
    fail=$((fail+1))
    printf '  \033[31mFAIL\033[0m %s\n' "$1"
    if [ $# -gt 1 ]; then printf '       %s\n' "$2"; fi
    return 0
}
head1() { printf '\n\033[1m== %s ==\033[0m\n' "$1"; }

# assert_eq <描述> <实际> <期望>
assert_eq() {
    if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "实际=[$2] 期望=[$3]"; fi
    return 0
}

# assert_contains <描述> <大串> <小串>
assert_contains() {
    case "$2" in
        *"$3"*) ok "$1" ;;
        *)      bad "$1" "串里找不到 [$3]：${2}" ;;
    esac
    return 0
}

# assert_not_contains <描述> <大串> <小串>
assert_not_contains() {
    case "$2" in
        *"$3"*) bad "$1" "串里**不该**出现 [$3]：${2}" ;;
        *)      ok "$1" ;;
    esac
    return 0
}

# done 标记：脚本正常跑完（跑到了最后的汇总）才置 1。
done=0
cleanup() {
    if [ "$done" != "1" ]; then
        printf '\n\033[31m脚本提前退出（只跑了 %d 条断言）——上面最后一条 PASS 就是断点\033[0m\n' "$((pass + fail))" >&2
    fi
    if [ "${KEEP:-0}" = "1" ]; then
        printf '\n容器保留：%s\n' "$CTR" >&2
    else
        docker rm -f "$CTR" >/dev/null 2>&1 || true
    fi
    rm -rf "$CTX"
}
trap cleanup EXIT INT TERM

need() {
    command -v "$1" >/dev/null 2>&1 || { printf '缺少依赖：%s\n' "$1" >&2; exit 2; }
}

need docker
need curl
need python3

# ---- 1. 准备 binary ------------------------------------------------------

if [ -n "${CCL_BIN:-}" ]; then
    BIN="$CCL_BIN"
else
    printf '构建静态 binary（容器里没有 libc 依赖）...\n'
    ( cd "$REPO" && CGO_ENABLED=0 go build -trimpath -o "$CTX/ccl" ./cmd/cc-launcher )
    BIN="$CTX/ccl"
fi
[ -x "$BIN" ] || { printf 'binary 不可执行：%s\n' "$BIN" >&2; exit 2; }

# ---- 2. 造合成会话数据 ---------------------------------------------------

HOME_DIR="$CTX/home"
PROJ_ALPHA="$HOME_DIR/.claude/projects/-home-test-workspace-alpha"
PROJ_BETA="$HOME_DIR/.claude/projects/-home-test-workspace-beta"
mkdir -p "$PROJ_ALPHA/a1/subagents" "$PROJ_ALPHA/memory" "$PROJ_BETA/b1/subagents"

# a1：正常会话（attachment 带 cwd + ai-title 带标题 + user 带**不该被读**的 message）
cat > "$PROJ_ALPHA/a1.jsonl" <<'EOF'
{"type":"attachment","cwd":"/home/test/workspace/alpha","uuid":"u1"}
{"type":"user","message":{"role":"user","content":"SECRET-PROMPT-CONTENT-MUST-NOT-LEAK"},"uuid":"u2"}
{"type":"ai-title","aiTitle":"标题甲","uuid":"u3"}
EOF
printf 'agent transcript' > "$PROJ_ALPHA/a1/subagents/agent-1.jsonl"

# a2：老会话（mtime 推到 40 天前 → 阈值删要命中它）
cat > "$PROJ_ALPHA/a2.jsonl" <<'EOF'
{"type":"attachment","cwd":"/home/test/workspace/alpha","uuid":"u4"}
EOF
printf '长期记忆 alpha' > "$PROJ_ALPHA/memory/alpha-note.md"

# b1：另一个项目的会话（含一条只有 message 的记录）
cat > "$PROJ_BETA/b1.jsonl" <<'EOF'
{"type":"user","message":"SECRET-PROMPT-CONTENT-MUST-NOT-LEAK","uuid":"u5"}
{"type":"attachment","cwd":"/home/test/workspace/beta","uuid":"u6"}
EOF
printf 'agent transcript' > "$PROJ_BETA/b1/subagents/agent-1.jsonl"
mkdir -p "$PROJ_BETA/memory"
printf '长期记忆 beta' > "$PROJ_BETA/memory/beta-note.md"

touch -d '40 days ago' "$PROJ_ALPHA/a2.jsonl"

# ---- 3. 构建镜像并起容器 -------------------------------------------------

printf '构建镜像 %s...\n' "$IMG"
# alpine 而不是 scratch：容器里要能 docker exec 跑 cat / stat / find / ls
# 来核对**容器内**的文件状态（scratch 里连 sh 都没有）。
# **数据用 bind mount，不 COPY 进镜像**。
#
# COPY 进镜像 = 数据在 overlayfs 的**只读下层** → 容器里对它的 rename / 覆盖
# 行为不可靠（overlayfs 的 "lower 层目录改名" 会走 copy-up，跨层时甚至报
# EXDEV）→ 恢复/删除这类**要动文件**的断言会偶发失败（2026-11-30 实测：
# 「项目目录回来了」偶发不成立）。
#
# bind mount 之后数据在宿主目录里（可写、可查、可删），容器只挂进去 ——
# 与 demo / E2E 两个脚本一致。
cat > "$CTX/Dockerfile" <<EOF
FROM alpine:3.20
COPY ccl /usr/local/bin/ccl
ENV HOME=/home/test
RUN mkdir -p /home/test/.claude && chmod 777 /home/test /home/test/.claude
EXPOSE 4318
CMD ["/usr/local/bin/ccl", "serve"]
EOF
cp "$BIN" "$CTX/ccl" 2>/dev/null || true   # 已经在 build context 里就别 cp 自己
docker build -q -t "$IMG" "$CTX" >/dev/null

docker rm -f "$CTR" >/dev/null 2>&1 || true
# **以宿主 uid 跑**：否则容器里的 daemon（root）会在宿主目录里写出 root 拥有的
# 文件 → 宿主之后 rm 不掉。
docker run -d --name "$CTR" -p 127.0.0.1::4318 \
    --user "$(id -u):$(id -g)" \
    -v "$CTX/home/.claude/projects:/home/test/.claude/projects" "$IMG" >/dev/null

# 等 daemon 就绪
i=0
PORT=""
while [ $i -lt 60 ]; do
    PORT=$(docker port "$CTR" 4318/tcp 2>/dev/null | head -1 | sed 's/.*://' || true)
    # /ui 未带 token 会返 401 —— **能连上**就算就绪（别用 curl -f，
    # 它会把 401 当成连不上）。
    code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/ui" 2>/dev/null || true)
    if [ -n "$PORT" ] && [ "$code" != "000" ] && [ -n "$code" ]; then
        break
    fi
    i=$((i+1))
    sleep 0.25
done
if [ -z "$PORT" ]; then
    printf 'daemon 没起来\n' >&2
    docker logs "$CTR" >&2 || true
    exit 2
fi
BASE="http://127.0.0.1:$PORT"

# token 在容器里
TOKEN=$(docker exec "$CTR" cat /home/test/.cc-launcher/web-token)
printf 'daemon 就绪：%s（token 已取）\n' "$BASE"

# api 发一个请求。
#
# **不许把脚本带崩**：curl 失败（连接被重置 / 容器抖了）也返回空串，
# 让后面的断言变成一条**看得见的失败**。
#
# 之前这里没有兜底，`set -e` 下一次网络抖动就会让脚本当场退出 → 断言"少跑
# 几条"，看上去像"通过 41 条、0 失败"，实际是**哑掉了**（2026-11-30 实测）。
api() { curl -s -H 'Content-Type: application/json' "$@" || echo ''; }

# ---- 4. 断言 -------------------------------------------------------------

head1 "列表（GET /api/sessions）"
R=$(api "$BASE/api/sessions?token=$TOKEN")
N=$(printf '%s' "$R" | python3 -c 'import json,sys;print(len(json.load(sys.stdin)["sessions"]))' 2>/dev/null || echo '<解析失败>')
assert_eq "会话数 = 3" "$N" "3"
assert_contains "cwd 脱敏成 ~/..." "$R" '"cwd":"~/workspace/alpha"'
assert_contains "标题已提取" "$R" '"title":"标题甲"'
assert_contains "project 是 8 位十六进制 ID" "$R" '"project":"'
assert_not_contains "会话内容没进响应" "$R" "SECRET-PROMPT-CONTENT"
assert_not_contains "项目目录名没进响应" "$R" "-home-test-workspace"
assert_not_contains "绝对路径没进响应" "$R" "/home/test"
assert_not_contains "用户名没进响应" "$R" "test@"

ID=$(printf '%s' "$R" | python3 -c '
import json,sys,hashlib
d=json.load(sys.stdin)
for p in d["projects"]:
    if p["cwd"]=="~/workspace/alpha":
        print(p["id"]); break
' 2>/dev/null || echo '<解析失败>')
BETA_ID=$(printf '%s' "$R" | python3 -c '
import json,sys
d=json.load(sys.stdin)
for p in d["projects"]:
    if p["cwd"]=="~/workspace/beta":
        print(p["id"]); break
' 2>/dev/null || echo '<解析失败>')
assert_eq "项目 ID = 目录名的 sha256 前 8 位" \
    "$ID" "$(printf '%s' '-home-test-workspace-alpha' | sha256sum | cut -c1-8)"

head1 "刷新与排序"
N2=$(api "$BASE/api/sessions?token=$TOKEN&refresh=1" | python3 -c 'import json,sys;print(len(json.load(sys.stdin)["sessions"]))' 2>/dev/null || echo '<解析失败>')
assert_eq "refresh=1 后会话数不变" "$N2" "3"
ORDER=$(api "$BASE/api/sessions?token=$TOKEN&sort=size" | python3 -c '
import json,sys
d=json.load(sys.stdin)
print(",".join(str(s["size"]) for s in d["sessions"]))' 2>/dev/null || echo '<解析失败>')
SORTED=$(printf '%s' "$ORDER" | tr ',' '\n' | sort -rn | tr '\n' ',' | sed 's/,$//')
assert_eq "sort=size 按体积倒序" "$ORDER" "$SORTED"

head1 "删单个会话（DELETE /api/sessions/p/{projectID}/{id}）"
A1_ID=$(printf '%s' "$R" | python3 -c '
import json,sys
d=json.load(sys.stdin)
for s in d["sessions"]:
    if s["id"]=="a1": print(s["id"]); break
' 2>/dev/null || echo '<解析失败>')
CODE=$(api -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/sessions/p/$ID/a1?token=$TOKEN")
assert_eq "删除返回 200" "$CODE" "200"
GONE=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects/-home-test-workspace-alpha/' 2>/dev/null || true)
assert_not_contains "记录文件已搬走" "$GONE" "a1.jsonl"
assert_not_contains "附属目录已搬走" "$GONE" "a1"
assert_contains "同项目的 memory 还在（没被连带删）" "$GONE" "memory"

head1 "回收站（GET /api/sessions/trash）"
T=$(api "$BASE/api/sessions/trash?token=$TOKEN")
assert_contains "回收站有 1 个条目" "$T" '"count":1'
assert_contains "条目报脱敏后的工作目录" "$T" '"cwd":"~/workspace/alpha"'
assert_not_contains "回收站响应里没有绝对路径" "$T" "/home/test"
assert_not_contains "回收站响应里没有项目目录名" "$T" "-home-test-workspace"
assert_not_contains "回收站响应里没有用户名" "$T" "test@"

head1 "路径白名单"
for BAD in '..%2F..%2Fetc%2Fpasswd' 'a%2Fb' '..' 'C%3Afoo'; do
    CODE=$(api -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/sessions/p/$ID/$BAD?token=$TOKEN")
    assert_eq "非法 session id [$BAD] → 404" "$CODE" "404"
done
for BADID in 'nothex!!' 'ABCDEF12' 'abc' 'abcdef123'; do
    CODE=$(api -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/sessions/p/$BADID/a1?token=$TOKEN")
    assert_eq "非法项目 ID [$BADID] → 404" "$CODE" "404"
done
ALIVE=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects/-home-test-workspace-alpha/' 2>/dev/null || true)
assert_contains "被拒的请求没碰文件系统" "$ALIVE" "a2.jsonl"

head1 "阈值删（POST /api/sessions/prune）"
CODE=$(api -o /dev/null -w '%{http_code}' -X POST -d '{"days":0}' "$BASE/api/sessions/prune?token=$TOKEN")
assert_eq "days=0 → 400" "$CODE" "400"

# **护栏：days 越界必须 400**。旧实现没有上限，而 cutoff 的换算
# `time.Duration(days) * 24 * time.Hour` 在 days 极大时**运行期静默溢出**
# （body.Days 是变量 → 编译期不拦）—— 实测 days=100000 时 cutoff 落到 1753 年，
# 于是**一个 POST 删光全部历史会话**。
for BADDAYS in 3651 100000 2147483647; do
    CODE=$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"days\":$BADDAYS}" "$BASE/api/sessions/prune?token=$TOKEN")
    assert_eq "days=$BADDAYS → 400（护栏：防一个请求删光全部）" "$CODE" "400"
done
ALIVE=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects/-home-test-workspace-alpha/' 2>/dev/null || true)
assert_contains "被拒的阈值删没碰文件系统" "$ALIVE" "a2.jsonl"

# **预演**：什么都不删 —— 但报出「会删哪些」
DRY=$(api -X POST -d '{"days":7,"dry_run":true}' "$BASE/api/sessions/prune?token=$TOKEN")
DRYN=$(printf '%s' "$DRY" | python3 -c 'import json,sys;print(json.load(sys.stdin)["would_delete"])' 2>/dev/null || echo '<解析失败>')
assert_eq "预演说会删 1 个" "$DRYN" "1"
DRYLEFT=$(api "$BASE/api/sessions?token=$TOKEN" | python3 -c 'import json,sys;print(len(json.load(sys.stdin)["sessions"]))' 2>/dev/null || echo '<解析失败>')
assert_eq "预演没删任何东西（还是 2 个）" "$DRYLEFT" "2"
DRYTRASH=$(api "$BASE/api/sessions/trash?token=$TOKEN" | python3 -c 'import json,sys;print(json.load(sys.stdin)["count"])' 2>/dev/null || echo '<解析失败>')
assert_eq "预演没往回收站放东西" "$DRYTRASH" "1"

PR=$(api -X POST -d '{"days":7}' "$BASE/api/sessions/prune?token=$TOKEN")
DELETED=$(printf '%s' "$PR" | python3 -c 'import json,sys;print(json.load(sys.stdin)["deleted"])' 2>/dev/null || echo '<解析失败>')
assert_eq "days=7 删掉 1 个老会话" "$DELETED" "1"
LEFT=$(api "$BASE/api/sessions?token=$TOKEN" | python3 -c 'import json,sys;print(len(json.load(sys.stdin)["sessions"]))' 2>/dev/null || echo '<解析失败>')
assert_eq "新会话还在（a1 已删 + a2 被阈值删 → 剩 b1）" "$LEFT" "1"

head1 "整项目删除（含 memory/）"
CODE=$(api -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/sessions/p/$BETA_ID?token=$TOKEN")
assert_eq "删除返回 200" "$CODE" "200"
GONE=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects/' 2>/dev/null || true)
assert_not_contains "项目目录已被搬走" "$GONE" "-home-test-workspace-beta"
INTRASH=$(docker exec "$CTR" sh -c 'find /home/test/.cc-launcher/trash -name beta-note.md 2>/dev/null' 2>/dev/null || true)
assert_contains "memory 进了回收站" "$INTRASH" "beta-note.md"

head1 "恢复"
T=$(api "$BASE/api/sessions/trash?token=$TOKEN")
# 恢复的是 entries[0]（按时间倒序的第一个）—— 出问题时必须知道恢复的是哪个条目
printf '%s' "$T" | python3 -c 'import json,sys;[print("   回收站条目:", e["id"], e["kind"]) for e in json.load(sys.stdin)["entries"]]' 2>/dev/null || true
# 恢复**整项目那个条目** —— 不按位置取（列表顺序会变，见 trash.Entry.sortKey）。
EID=$(printf '%s' "$T" | python3 -c '
import json,sys
e=[x for x in json.load(sys.stdin)["entries"] if x["kind"]=="project"]
print(e[0]["id"] if e else "")
' 2>/dev/null || echo '<解析失败>')
CODE=$(api -o /dev/null -w '%{http_code}' -X POST "$BASE/api/sessions/trash/$EID/restore?token=$TOKEN")
assert_eq "恢复返回 200" "$CODE" "200"
BACK=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects/-home-test-workspace-beta/' 2>/dev/null || true)
assert_contains "项目目录回来了" "$BACK" "b1.jsonl"

head1 "权限"
MODE=$(docker exec "$CTR" stat -c '%a' /home/test/.cc-launcher/trash 2>/dev/null || echo "?")
assert_eq "回收站目录权限 0700" "$MODE" "700"
MODE2=$(docker exec "$CTR" sh -c 'find /home/test/.cc-launcher/trash -name meta.json | head -1 | xargs stat -c "%a"' 2>/dev/null || echo "?")
assert_eq "meta.json 权限 0600" "$MODE2" "600"

head1 "立即清空回收站"
CODE=$(api -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/sessions/trash?token=$TOKEN")
assert_eq "清空返回 200" "$CODE" "200"
T=$(api "$BASE/api/sessions/trash?token=$TOKEN")
assert_contains "回收站空了" "$T" '"count":0'

head1 "serve 日志不吐绝对路径"
LOG=$(docker logs "$CTR" 2>&1 || true)
assert_not_contains "日志里没有会话路径" "$LOG" ".claude/projects"

# ---- 5. 汇总 -------------------------------------------------------------

printf '\n\033[1m通过 %d，失败 %d\033[0m\n' "$pass" "$fail"
done=1
[ "$fail" -eq 0 ] || exit 1
exit 0
