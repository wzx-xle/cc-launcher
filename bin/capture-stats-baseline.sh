#!/usr/bin/env bash
# 采集 /api/stats 的响应基线，并逐文件比对两个基线目录。
#
# 用途：web 控制台的查询路径改造（桶边界预计算 / 占比合并）**不得改变响应**
# —— 数值、行数、顺序都必须一致。改造前后各采一次，用 --compare 比对。
#
# 用法：
#   bin/capture-stats-baseline.sh capture <base-url> <token> <out-dir>
#   bin/capture-stats-baseline.sh compare <dir-a> <dir-b>
#
# 例：
#   bin/capture-stats-baseline.sh capture http://127.0.0.1:4318 "$(cat ~/.cc-launcher/web-token)" /tmp/base-before
#   bin/capture-stats-baseline.sh compare /tmp/base-before /tmp/base-after
#
# 依赖：curl、jq。custom 窗口的 from/to 由 date 计算（GNU date），
#      在 Windows 上请用 WSL 跑本脚本。
set -euo pipefail

# 窗口 × 分组的笛卡尔积。custom 的 from/to 单独算（见 custom_from / custom_to）。
#
# **数组名不能叫 GROUPS** —— 那是 bash 的只读特殊变量（当前用户的 GID 列表），
# 赋值会被静默忽略，`${GROUPS[@]}` 展开成一串组 ID（实测踩过：文件名变成
# "30d-1000.json"）。同理避开 UID / EUID / PPID / SECONDS / RANDOM / LINENO。
WINDOWS=(today yesterday 7d 30d 90d custom)
GROUP_BY_VALUES=(session project provider model)

# custom 区间：取「60 天前那天」到「50 天前那天」—— 落在遥测保留期内，
# 且不与其它窗口重叠到无法区分（比对的是**同一个** URL 的响应）。
custom_from() { date -d '60 days ago' +%Y-%m-%d; }
custom_to()   { date -d '50 days ago' +%Y-%m-%d; }

# 规范化：删掉 generated_at（每次请求都变），其余原样保留。
normalize() {
  jq -S 'del(.generated_at)'
}

capture() {
  local base_url=$1 token=$2 out_dir=$3
  mkdir -p "$out_dir"
  # cookie_jar 放全局：EXIT trap 在函数返回后才跑，那时局部变量已经没了
  # （set -u 下会报 "未绑定的变量"）。
  cookie_jar=$(mktemp)
  trap 'rm -f "${cookie_jar:-}"' EXIT

  # token 换 session cookie（daemon 的鉴权流程：?token= → 302 → 种 cookie）
  curl -sS --noproxy '*' -c "$cookie_jar" -o /dev/null "${base_url}/ui?token=${token}"

  local win group url file
  for win in "${WINDOWS[@]}"; do
    for group in "${GROUP_BY_VALUES[@]}"; do
      url="${base_url}/api/stats?window=${win}&group=${group}"
      if [ "$win" = "custom" ]; then
        url="${url}&from=$(custom_from)&to=$(custom_to)"
      fi
      file="${out_dir}/${win}-${group}.json"
      curl -sS --noproxy '*' -b "$cookie_jar" "$url" | normalize > "$file"
      # 抓到的必须是 JSON 而不是错误页（错误时 jq 会解析失败并让 set -e 中断，
      # 这里再补一条显式检查，失败信息更直白）
      if ! jq -e . "$file" >/dev/null 2>&1; then
        echo "基线采集失败：$url" >&2
        cat "$file" >&2
        exit 1
      fi
      echo "已采集 ${win}-${group}.json"
    done
  done
}

compare() {
  local dir_a=$1 dir_b=$2
  local rc=0 file base
  for file in "$dir_a"/*.json; do
    base=$(basename "$file")
    if [ ! -f "$dir_b/$base" ]; then
      echo "缺失：$dir_b/$base" >&2
      rc=1
      continue
    fi
    if ! diff -q "$file" "$dir_b/$base" >/dev/null; then
      echo "不一致：$base" >&2
      diff "$file" "$dir_b/$base" | head -40 >&2
      rc=1
    else
      echo "一致：$base"
    fi
  done
  for file in "$dir_b"/*.json; do
    base=$(basename "$file")
    if [ ! -f "$dir_a/$base" ]; then
      echo "缺失：$dir_a/$base" >&2
      rc=1
    fi
  done
  if [ $rc -ne 0 ]; then
    echo "基线比对失败：响应发生了变化" >&2
    exit 1
  fi
  echo "全部一致：响应未发生变化"
}

case "${1:-}" in
  capture) capture "$2" "$3" "$4" ;;
  compare) compare "$2" "$3" ;;
  *)
    echo "用法：$0 capture <base-url> <token> <out-dir> | $0 compare <dir-a> <dir-b>" >&2
    exit 2
    ;;
esac
