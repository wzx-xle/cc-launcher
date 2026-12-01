#!/bin/sh
# demo-sessions-docker.sh — 起一个**演示用**的会话控制台（容器内，合成数据）
#
# 用途: 想在页面上体验会话视图（列 / 勾选删 / 阈值删 / 整项目删 / 回收站恢复），
#       又**不想拿真实数据试刀**时用这个。
#
# 与 verify-sessions-docker.sh 的区别:
#   - verify-* : 一次性验收，跑完就退出（断言 PASS/FAIL）
#   - demo-*   : **常驻**，给你一个能一直点的页面（Ctrl-C 不影响容器）
#
# 数据全是**合成**的: 项目目录名模仿 Claude Code 的编码规则（路径分隔符→'-'），
# 会话记录模仿真实结构（attachment / user / ai-title 三种记录 + 附属目录 +
# memory/），体积与时间分布也照着本机实测数据造（最大 44.9 MB 的巨型会话、
# 跨 90 天的 mtime 分布）。
#
# 用法:
#   bin/demo-sessions-docker.sh              # 起容器并打印访问 URL
#   PORT=14319 bin/demo-sessions-docker.sh  # 换端口
#   bin/demo-sessions-docker.sh --stop       # 停掉并删除容器
#
# 停止:
#   docker rm -f ccl-sessions-demo
set -eu

PROG=$(basename "$0")
REPO=$(cd "$(dirname "$0")/.." && pwd)
IMG=ccl-sessions-demo:latest
CTR=ccl-sessions-demo
PORT=${PORT:-14318}
# 绑到所有网卡 → **局域网可访问**（只绑 127.0.0.1 的话别的设备连不上）。
# 安全性：容器里的 daemon 同样有 token 保护；容器内只有合成数据
# （~/.claude 是容器自己的，provider / Claude 视图碰不到你机器上的真配置）。
BIND=${BIND:-0.0.0.0}
CTX=$(mktemp -d)
# 合成数据放宿主 /tmp，再 bind mount 进容器。
# **不能用 docker build 的 COPY** —— COPY 不保留 mtime，所有文件的时间会变成
# 构建时间 → 表格里的「最后修改」全是「刚刚」，时间分布这个维度就废了。
DEMO_DIR=${DEMO_DIR:-/tmp/ccl-sessions-demo}

if [ "${1:-}" = "--stop" ]; then
    docker rm -f "$CTR" >/dev/null 2>&1 || true
    rm -rf "${DEMO_DIR:-/tmp/ccl-sessions-demo}"
    printf '容器 %s 与合成数据已删除\n' "$CTR"
    exit 0
fi

# --generate-only：只生成合成数据，不起容器。
# （bin/verify-console-e2e.sh 复用同一套数据形态 —— 测的就是真会部署的形态）
GENERATE_ONLY=0
if [ "${1:-}" = "--generate-only" ]; then
    GENERATE_ONLY=1
fi

need() {
    command -v "$1" >/dev/null 2>&1 || { printf '缺少依赖：%s\n' "$1" >&2; exit 2; }
}
need docker
need python3
need curl

# ---- 1. binary -----------------------------------------------------------

printf '构建静态 binary...\n'
( cd "$REPO" && CGO_ENABLED=0 go build -trimpath -o "$CTX/ccl" ./cmd/cc-launcher )

# ---- 2. 合成会话数据 -----------------------------------------------------

printf '生成合成会话数据（%s）...\n' "$DEMO_DIR"
rm -rf "$DEMO_DIR"
mkdir -p "$DEMO_DIR"
python3 - "$DEMO_DIR" <<'PYEOF'
import json, os, random, shutil, sys, time

ROOT = sys.argv[1]
PROJ = os.path.join(ROOT, '.claude', 'projects')
NOW = time.time()
random.seed(20261130)

def enc(path):
    """模仿 Claude Code 的项目目录名编码：路径分隔符 → '-'。"""
    return path.replace('/', '-')

def rec(**kw):
    return json.dumps(kw, ensure_ascii=False)

SESSION_FIELDS = dict(parentUuid=None, version='2.0.30', gitBranch='main',
                      isSidechain=False, userType='external')

def iso(ts):
    return time.strftime('%Y-%m-%dT%H:%M:%S.000Z', time.gmtime(ts))

def attachment(cwd, sid, n, ts):
    """attachment 记录 —— **带 timestamp**（真机实测：会话的第一条带时间戳的
    记录就是它，索引的"开始时间"取的就是它）。"""
    return rec(type='attachment',
               attachment={'type': 'selected_lines',
                           'filePath': cwd + '/internal/handler.go',
                           'startLine': 10 * n, 'endLine': 10 * n + 40,
                           'content': 'func handle() {}' * 40},
               uuid='u-' + sid, sessionId=sid, cwd=cwd,
               cwdSlashEscaped=cwd, timestamp=iso(ts), **SESSION_FIELDS)

def user_msg(cwd, sid, n, text, ts):
    return rec(type='user',
               message={'role': 'user', 'content': text},
               uuid='u-%s-%d' % (sid, n), sessionId=sid, cwd=cwd,
               timestamp=iso(ts), **SESSION_FIELDS)

def ai_title(cwd, sid, title, ts):
    return rec(type='ai-title', aiTitle=title, uuid='t-' + sid, sessionId=sid,
               cwd=cwd, timestamp=iso(ts), **SESSION_FIELDS)

# 标题池：照着真实会话的样子编（中文短标题）
TITLES = {
    'cc-launcher': ['额度适配器的厂商识别', '回收站保留期的边界', 'serve 日志不吐绝对路径',
                    '把 quota 池键放宽给厂商', 'provider JSONC 注释保留', '状态栏与网页口径对齐',
                    'token 流原语的取舍', '索引缓存的失效条件', '火山签名逐字节比对',
                    '阈值删的预演口径', '项目 ID 为何不用序号', '回收站权限实测'],
    'community-management': ['公示期前的新增材料核对', '小区请愿书', '业主群通知口径'],
    'daily-report-notice': ['日报模板重构', '通知发送失败排查', '公告链接失效',
                            '值班表自动生成', '节假日排班', '推送渠道对比',
                            '日报数据源核对', '异常告警收敛', '文案合规检查',
                            '附件体积优化'],
    'system-manage': ['系统目录扫描与提权指令', '服务账号权限梳理'],
    'arabic-ops': ['值班交接流程', '巡检脚本回归', '告警收敛规则', '服务重启窗口'],
}

PROJECTS = [
    # (工作目录, 项目名, 会话数, 巨型会话 MB, memory 文件数)
    ('/home/test/workspace/golang/cc-launcher', 'cc-launcher', 20, 0, 24),
    ('/home/test/workspace/community-management', 'community-management', 3, 44, 0),
    ('/home/test/workspace/daily-report-notice', 'daily-report-notice', 10, 0, 5),
    ('/home/test/workspace/system-manage', 'system-manage', 2, 0, 0),
    ('/home/test/workspace/ops', 'arabic-ops', 4, 0, 0),
]

def make_project(cwd, key, count, big_mb, mem_files, mtime_spread_days):
    pdir = os.path.join(PROJ, enc(cwd))
    os.makedirs(pdir, exist_ok=True)
    titles = TITLES.get(key, [])
    for i in range(count):
        sid = '%08x-1111-2222-3333-%012x' % (random.getrandbits(32), random.getrandbits(48))
        # mtime 分布：最近的一个刚跑过，老的散布在过去 90 天
        age_days = 0 if i == 0 else random.uniform(0.05, mtime_spread_days)
        mtime = NOW - age_days * 86400
        # **开始时间 / 最后活动 / 文件 mtime 三者必须自洽**：
        # 会话从 start 开始，最后一条记录落在 mtime 附近 —— 否则页面上会出现
        # "开始时间晚于最后修改"这种物理上不可能的组合（2026-11-30 用户指出）。
        duration = random.uniform(0.2, 36) * 3600      # 会话时长：12 分钟 ~ 36 小时
        start = mtime - duration
        lines = [attachment(cwd, sid, i, start)]
        # 几条 user 记录（**内容永远不该出现在响应里**）
        n_msgs = random.randint(1, 4)
        for k in range(n_msgs):
            ts = start + duration * (k + 1) / (n_msgs + 1)
            lines.append(user_msg(cwd, sid, k, '请帮我看看这段代码 SECRET-USER-PROMPT-%d' % k, ts))
        # 撑体量的 tool 结果记录（真实会话的体积主要来自这里）。
        # 刻意**不含** "cwd" / "aiTitle" 字样 → 索引的行级预筛会直接跳过它们
        # （只读字节、不解析）——这正是真机上那 9 MB 读取量的来源。
        pad = 'tool output line: ' + ('y' * 400)
        for k in range(random.randint(20, 120)):
            lines.append(rec(type='user',
                             message={'role': 'user', 'content': pad},
                             uuid='p-%s-%d' % (sid, k), sessionId=sid, cwd=cwd,
                             **SESSION_FIELDS))
        # 标题：有的会话有、有的没有（对应表格里的「—」）。
        # **一半的会话把标题放在 padding 之后** → 标题在文件深处（真机实测
        # ai-title 的字节偏移中位 192 KB、最大 5 MB），逼索引器扫到那儿才停。
        if titles and random.random() < 0.8:
            # 标题记录落在**最后活动**时刻（<= mtime）
            ts = mtime - random.uniform(0, 600)
            if random.random() < 0.5:
                lines.append(ai_title(cwd, sid, random.choice(titles), ts))
            else:
                title = ai_title(cwd, sid, random.choice(titles), ts)
                body_lines = lines
                lines = body_lines + [title]
        body = '\n'.join(lines) + '\n'
        path = os.path.join(pdir, sid + '.jsonl')
        with open(path, 'w') as f:
            f.write(body)
            # 附属目录：子 agent 转录 + 大 tool 输出
            cdir = os.path.join(pdir, sid)
            os.makedirs(os.path.join(cdir, 'subagents'), exist_ok=True)
            os.makedirs(os.path.join(cdir, 'tool-results'), exist_ok=True)
            with open(os.path.join(cdir, 'subagents', 'agent-%d.jsonl' % i), 'w') as f:
                f.write(rec(type='assistant', message={'role': 'assistant', 'content': '子 agent 的转录'},
                           uuid='sa-' + sid, sessionId=sid, cwd=cwd, **SESSION_FIELDS) + '\n')
            with open(os.path.join(cdir, 'tool-results', 'out.txt'), 'w') as f:
                f.write('大 tool 输出\n' * 200)
        # **mtime 必须在 with 块之外设**：文件还开着时缓冲区没落盘，
        # close 的那一刻内核会把 mtime 刷成写入时刻 → 覆盖掉这里设的值
        # （症状：所有会话的"最后修改"都变成「刚刚」）。
        os.utime(path, (mtime, mtime))
        os.utime(cdir, (mtime, mtime))
    # memory/：项目级长期记忆（**不属于会话**）
    if mem_files:
        mdir = os.path.join(pdir, 'memory')
        os.makedirs(mdir, exist_ok=True)
        for i in range(mem_files):
            with open(os.path.join(mdir, 'note-%02d.md' % i), 'w') as f:
                f.write('# 记忆 %d\n\n- 项目约定\n- 历史决策\n' % i)
    os.utime(pdir, (NOW, NOW))

for cwd, key, count, big_mb, mem in PROJECTS:
    make_project(cwd, key, count, big_mb, mem, 90)

# 巨型会话：44.9 MB（照着本机实测的最大会话造）—— 标题在文件末尾
big_cwd = '/home/test/workspace/community-management'
big_dir = os.path.join(PROJ, enc(big_cwd))
big_sid = 'ffffffff-0000-1111-2222-333333333333'
big_path = os.path.join(big_dir, big_sid + '.jsonl')
big_mtime = NOW - 3 * 86400
big_start = big_mtime - 30 * 3600          # 30 小时前开始
with open(big_path, 'w') as f:
    f.write(attachment(big_cwd, big_sid, 0, big_start) + '\n')
    f.write(user_msg(big_cwd, big_sid, 1, '把整个仓库扫一遍 SECRET-USER-PROMPT-BIG',
                      big_start + 3600) + '\n')
    # 撑体积：一条巨大的 message（**行级预筛会跳过它**，不物化）
    pad = 'x' * (1024 * 1024)
    for _ in range(44):
        f.write(rec(type='user', message={'role': 'user', 'content': pad},
                    uuid='u-big-%d' % _, sessionId=big_sid, cwd=big_cwd, **SESSION_FIELDS) + '\n')
    f.write(ai_title(big_cwd, big_sid, '公示期前的新增材料核对', big_mtime) + '\n')
os.utime(big_path, (big_mtime, big_mtime))

# 多 cwd 项目：同一个目录里，一半会话记着另一个 cwd（→ 列表标注「2 个路径」）
multi_dir = os.path.join(PROJ, enc('/home/test/workspace/ops'))
os.makedirs(multi_dir, exist_ok=True)
for i in range(2):
    sid = 'aaaa%04d-0000-1111-2222-333333333333' % i
    other = '/home/test/workspace/ops-sibling' if i == 1 else '/home/test/workspace/ops'
    p = os.path.join(multi_dir, sid + '.jsonl')
    mt = NOW - i * 86400
    with open(p, 'w') as f:
        f.write(attachment(other, sid, i, mt - 2 * 3600) + '\n')
        f.write(ai_title(other, sid, '多 cwd 项目的会话 %d' % i, mt) + '\n')
    os.utime(p, (mt, mt))

# 空项目：只有 memory/，没有会话（→ 列表显示「（无会话记录）」）
empty_dir = os.path.join(PROJ, enc('/home/test/workspace/empty-project'))
os.makedirs(os.path.join(empty_dir, 'memory'), exist_ok=True)
with open(os.path.join(empty_dir, 'memory', 'todo.md'), 'w') as f:
    f.write('# 还没开过会话\n')

# 临时探测目录（照着本机实测的 -tmp-ccl-probe* 形态）
for i in range(3):
    tdir = os.path.join(PROJ, '-tmp-ccl-probe-%02d' % i)
    os.makedirs(tdir, exist_ok=True)
    for k in range(7):
        sid = 'bbbb%04d-0000-1111-2222-333333333333' % (i * 10 + k)
        p = os.path.join(tdir, sid + '.jsonl')
        mt = NOW - (k + 1) * 3600
        with open(p, 'w') as f:
            f.write(attachment('/tmp/ccl-probe-%02d' % i, sid, k, mt - 600) + '\n')
        os.utime(p, (mt, mt))

print('生成完毕')
PYEOF

if [ "$GENERATE_ONLY" = "1" ]; then
    printf '合成数据已生成：%s\n' "$DEMO_DIR"
    rm -rf "$CTX"
    exit 0
fi

# ---- 3. 起容器 -----------------------------------------------------------

cat > "$CTX/Dockerfile" <<EOF
FROM alpine:3.20
COPY ccl /usr/local/bin/ccl
ENV HOME=/home/test
# 容器以宿主 uid 跑 → /home/test 要可写（daemon 要在里面建 ~/.cc-launcher）。
# 只 bind mount 了 .claude/projects，其余目录归 daemon 自己用。
RUN mkdir -p /home/test/.claude && chmod 777 /home/test /home/test/.claude
EXPOSE 4318
CMD ["/usr/local/bin/ccl", "serve"]
EOF

printf '构建镜像 %s...\n' "$IMG"
docker build -q -t "$IMG" "$CTX" >/dev/null

docker rm -f "$CTR" >/dev/null 2>&1 || true
# **以宿主 uid 跑**：否则容器里的 daemon（root）会在 bind mount 的目录里写出
# root 拥有的文件 → 宿主用户之后 rm 不掉（`rm: 权限不够`）。
# **只 bind mount 会话数据**：daemon 的状态目录（~/.cc-launcher，含回收站）
# 留在容器自己的文件系统里 → 宿主目录里永远只有宿主用户自己的文件，
# 删容器/删目录都不会撞上"root 拥有的文件删不掉"。
docker run -d --name "$CTR" -p "$BIND:$PORT:4318" \
    --user "$(id -u):$(id -g)" \
    -v "$DEMO_DIR/.claude/projects:/home/test/.claude/projects" "$IMG" >/dev/null

i=0
while [ $i -lt 60 ]; do
    code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/ui" 2>/dev/null || true)
    if [ -n "$code" ] && [ "$code" != "000" ]; then break; fi
    i=$((i+1)); sleep 0.25
done
if [ -z "${code:-}" ] || [ "$code" = "000" ]; then
    printf 'daemon 没起来\n' >&2
    docker logs "$CTR" >&2 || true
    exit 2
fi

TOKEN=$(docker exec "$CTR" cat /home/test/.cc-launcher/web-token)
SIZE=$(docker exec "$CTR" sh -c 'du -sh /home/test/.claude/projects | cut -f1')
NS=$(docker exec "$CTR" sh -c 'ls /home/test/.claude/projects | wc -l')

printf '\n\033[1m演示控制台已就绪\033[0m\n\n'
printf '  本机访问   http://127.0.0.1:%s/ui?token=%s\n' "$PORT" "$TOKEN"
printf '  （首次访问会换成 cookie 并重定向到不带 token 的地址）\n'
printf '  局域网访问（同一 WiFi / 路由下的其它设备）：\n'
ip -4 -o addr show scope global 2>/dev/null \
    | awk '{split($4, a, "/"); print a[1], $2}' \
    | while read -r addr nic; do
        # docker 的网桥地址对局域网没意义（且 172.17/16 之类不是给人用的）
        case "$nic" in docker*|br-*) continue ;; esac
        printf '    %-16s (%s)\n' "$addr" "$nic"
        printf '      http://%s:%s/ui?token=%s\n' "$addr" "$PORT" "$TOKEN"
      done
printf '\n'
printf '  项目目录   %s 个\n' "$NS"
printf '  数据体积   %s\n' "$SIZE"
printf '  容器       %s（停止：bin/demo-sessions-docker.sh --stop）\n' "$CTR"
printf '  合成数据   %s（bind mount 进容器，删容器不删它）\n\n' "$DEMO_DIR"
printf '  随便点随便删 —— 数据在容器里，**不影响你机器上的真实会话**\n'
rm -rf "$CTX"
