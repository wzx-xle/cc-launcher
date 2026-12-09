package stats

// Package stats 的时间桶聚合查询。
//
// 决策（stats-time-buckets design.md §D1-D6 + stats-session-start-time-fix
// design Decision 4/5）：
//   - 两条独立 SQL：sessions 计数 / 词元求和（避免 LEFT JOIN + NULL 行失真）
//   - **归桶键分工**（不是双 key 策略）：sessionsCount 用 s.started_at（"该时段
//     开始了多少个 session"）；tokensSum 用 m.captured_at（"该时段消耗了多少
//     token"，hourly 与 daily 统一）。两者字符串 key 形式都是 "HH:00" /
//     "YYYY-MM-DD"，merge 阶段按 string key 匹配 —— 每行同时拿到"sessions 计数"
//     和"按消费时刻归集的 tokens"，两个量语义独立、不可混为一谈。
//   - 窗口过滤：sessions 计数用 s.started_at >= sinceMs；tokens 用
//     m.captured_at >= sinceMs（按消费时刻划窗）
//   - "hour" kind = currentHour+1 行（0..currentHour，含当前 partial）
//   - "day" kind = N 行 daily（todayStart → sinceMs 推算）
//   - 缺失桶补 0（不返回稀疏切片）

import (
	"database/sql"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// BucketRow 是时间桶聚合表的一行（demo 给 fmt 用）。
//
// 字段语义：
//   - Label：JSON `bucket,omitempty`（空时省略,符合 spec bucket_totals 不含 bucket 的约定）；
//     text 与 JSON 都用同一字段（"17:00" / "09-24"），partial 小时末尾加 `*`
//   - BucketISO：JSON `bucket_iso`；"YYYY-MM-DD" 或 "YYYY-MM-DDTHH:00:05"(本地)
//   - BucketUnixMs：JSON `bucket_unix_ms`；该桶起点（本地时区）的 UTC 毫秒
//   - IsCurrent：JSON `is_current,omitempty`；当前小时桶置 true，daily 全 false
//   - Sessions/InputTokens/...：桶聚合值；空 db / 缺失桶 = 0
type BucketRow struct {
	Label        string `json:"bucket,omitempty"`
	BucketISO    string `json:"bucket_iso"`
	BucketUnixMs int64  `json:"bucket_unix_ms"`
	IsCurrent    bool   `json:"is_current,omitempty"`
	Sessions     int64  `json:"sessions"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CacheCreate  int64  `json:"cache_creation_tokens"`
	CacheRead    int64  `json:"cache_read_tokens"`
}

// TotalTokens 返回四类词元之和：输入 + 输出 + 缓存读 + 缓存写。
//
// 语义与 SessionStats.TotalTokens **逐字一致** —— 桶表与明细表报的是同一个量。
func (r BucketRow) TotalTokens() int64 {
	return r.InputTokens + r.OutputTokens + r.CacheRead + r.CacheCreate
}

// CacheRatio 返回缓存词元占总词元的比例；ok 为 false 表示总量为零（比例无定义）。
//
// 与 SessionStats.CacheRatio **共用同一个实现**（query.go 的 cacheRatio）——
// 两套实现一旦分叉，CLI 的桶表与明细表就会报出不同的缓存占比。
func (r BucketRow) CacheRatio() (float64, bool) {
	return cacheRatio(r.InputTokens, r.OutputTokens, r.CacheRead, r.CacheCreate)
}

// QueryBucketSummary 返回时间桶聚合结果（per hour / per local calendar day）。
//
// **签名不变**（stats-query spec 有以本函数为名的场景）：等价于
// QueryBucketSummaryRange 传 untilMs = 0，即**无上界** —— CLI 的 `ccl stats --day N`
// 逐字保持原语义（窗口一路长到今天）。
//
// 参数：
//   - dbPath：SQLite 文件路径；不存在 → ErrNoDatabase 包裹
//   - kind ∈ {"hour", "day"}；其它值 → 报错
//   - sinceMs：窗口下界（UnixMilli,本地时区零点）。sessions 计数按
//     s.started_at >= sinceMs 过滤；词元按 m.captured_at >= sinceMs 过滤
//   - nowFn func() time.Time：nil = fallback time.Now；非 nil = 注入 clock
//     （测试 / 跨包 deterministic,与 collector.Store.WithClock / stats.Query.Clock
//     模式对齐,见 spec/stats-query "stats query accepts an optional clock"）
//
// 返回：
//   - hourly：currentHour+1 行（0..currentHour,partial 当前小时标记）
//   - daily：(todayStart - sinceMs)/86400000 + 1 行（最旧 → 今天,包含今天）
//   - 空 db 仍返回完整骨架（零值桶）
func QueryBucketSummary(dbPath string, kind string, sinceMs int64, nowFn func() time.Time, filter Filter) ([]BucketRow, error) {
	return QueryBucketSummaryRange(dbPath, kind, sinceMs, 0, nowFn, filter)
}

// QueryBucketSummaryRange 同 QueryBucketSummary，但带**显式上界**（半开区间
// `[sinceMs, untilMs)`）—— web 层的「昨日」「自定义区间」需要表达"结束日在过去"
// 的窗口，而 QueryBucketSummary 只能一路长到今天。
//
// untilMs == 0 表示**无上界**：SQL 不拼上界条件（不是拼 `captured_at < 0` 这种
// 恒假死条件），桶骨架也退回"长到今天"的旧规则。
func QueryBucketSummaryRange(dbPath string, kind string, sinceMs, untilMs int64, nowFn func() time.Time, filter Filter) ([]BucketRow, error) {
	now := time.Now()
	if nowFn != nil {
		now = nowFn()
	}
	return queryBucketSummaryAt(dbPath, kind, sinceMs, untilMs, now, filter)
}

// queryBucketSummaryAt 同 QueryBucketSummaryRange,但显式接受 now（测试用 mock 当前小时）。
//
// public-private 拆分:same package 的 _test.go 可访问本函数;非测试代码走 QueryBucketSummary。
func queryBucketSummaryAt(dbPath string, kind string, sinceMs, untilMs int64, now time.Time, filter Filter) ([]BucketRow, error) {
	if kind != "hour" && kind != "day" {
		return nil, fmt.Errorf("桶 kind 非法: %q（仅支持 hour/day）", kind)
	}
	// hour 的桶 key 只有钟点（SQL 侧 `strftime('%H:00')` 同理），跨天区间会让
	// 不同天的同一钟点互相覆盖 —— 明确报错，别静默产出错桶。
	// 只对显式区间（untilMs != 0）生效：legacy 路径的 hour 骨架按索引生成 key，
	// 天然唯一，CLI 的 `--day 1` 不受影响。
	if kind == "hour" && untilMs != 0 {
		loc := now.Location()
		first := time.UnixMilli(sinceMs).In(loc)
		last := time.UnixMilli(untilMs - 1).In(loc)
		fy, fm, fd := first.Date()
		ly, lm, ld := last.Date()
		if fy != ly || fm != lm || fd != ld {
			return nil, fmt.Errorf(
				"桶 kind=hour 不支持跨天区间（hour 的桶 key 只有钟点，跨天会互相覆盖）：since=%s until=%s",
				first.Format("2006-01-02"), last.Format("2006-01-02"))
		}
	}
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNoDatabase, dbPath)
		}
		return nil, fmt.Errorf("stat db 失败: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	// 骨架 + 填充(skeleton 已按时间升序)
	todayStartMs := startOfDayMillis(now)
	skeleton := bucketSkeleton(kind, now, todayStartMs, sinceMs, untilMs)

	// 两条独立 SQL(D1);map merge 阶段保证 bucket key 一致。
	//
	// 两条查询共用**同一份归属区间表**（从骨架派生）—— 区间一致才不会
	// 出现"词元进了 A 桶、会话数进了 B 桶"的错位。
	ivals := bucketIntervalsFromSlots(skeleton)

	sessionsCount, err := queryBucketSessionsCount(db, sinceMs, untilMs, filter, ivals)
	if err != nil {
		return nil, fmt.Errorf("桶 sessions count 失败: %w", err)
	}
	tokensSum, err := queryBucketTokensSum(db, sinceMs, untilMs, filter, ivals)
	if err != nil {
		return nil, fmt.Errorf("桶 tokens sum 失败: %w", err)
	}

	rows := make([]BucketRow, 0, len(skeleton))
	for _, sk := range skeleton {
		r := BucketRow{
			Label:        sk.label,
			BucketISO:    sk.iso,
			BucketUnixMs: sk.unixMs,
			IsCurrent:    sk.isCurrent,
		}
		if c, ok := sessionsCount[sk.key]; ok {
			r.Sessions = c
		}
		if t, ok := tokensSum[sk.key]; ok {
			r.InputTokens = t.in
			r.OutputTokens = t.out
			r.CacheCreate = t.cre
			r.CacheRead = t.read
		}
		rows = append(rows, r)
	}

	return rows, nil
}

// startOfDayMillis 返回指定时间所在天 00:00 的 UnixMilli（TodayStartMillis 的可注入等价）。
//
// 本函数不调 time.Now(),保证测试可注入 now。
func startOfDayMillis(now time.Time) int64 {
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return start.UnixMilli()
}

// 内部 map key 类型（SQL bucket 表达式产物）
type bucketKey = string

type sessionsCountMap map[bucketKey]int64

type tokensSum struct {
	in, out, cre, read int64
}
type tokensSumMap map[bucketKey]tokensSum

// bucketCaseExpr 生成"按预计算区间归桶"的 CASE 表达式，并按出现顺序追加绑定参数。
//
// 返回形如：
//
//	CASE
//	  WHEN <tsCol> >= ? AND <tsCol> < ? THEN ?
//	  WHEN ...
//	  ELSE NULL
//	END
//
// **为什么是 CASE 而不是 range join**：实测（本机 31 个桶、12k 行窗口内 metric）
//
//	每桶一条 SQL（31 次查询）      240ms
//	JOIN 常量表做 range join        116ms
//	CASE 表达式                       71ms   ← 采用
//	旧的 strftime(...,'localtime')    78ms
//
// range join 与每桶一条 SQL 都要让**每一行**跟**每个桶**比一遍（行数 × 桶数
// 次比较），CASE 是同样量级的比较但没有 join 的开销。
//
// **为什么必须换掉 strftime(...,'localtime')**：'localtime' 的成本在**每行**
// 上，而且**强平台相关** —— Linux 上本地时区换算便宜（78ms 里约 49ms 是它），
// Windows 上同一台机器的同一份代码实测 454ms 里约 400ms 是它。换成预计算
// 区间后，归桶不再逐行做时区换算，**两个平台的耗时口径一致**。
//
// **参数顺序**：CASE 表达式在 SELECT 里，文本上**先于** WHERE 的占位符 →
// 绑定参数要放在 args 的最前面。
func bucketCaseExpr(tsCol string, ivals []bucketInterval) (string, []any) {
	var sb strings.Builder
	sb.WriteString("CASE")
	args := make([]any, 0, len(ivals)*3)
	for _, iv := range ivals {
		sb.WriteString(" WHEN ")
		sb.WriteString(tsCol)
		sb.WriteString(" >= ? AND ")
		sb.WriteString(tsCol)
		sb.WriteString(" < ? THEN ?")
		args = append(args, iv.startMs, iv.endMs, iv.key)
	}
	sb.WriteString(" ELSE NULL END")
	return sb.String(), args
}

// queryBucketSessionsCount 只走 sessions 表,按桶 key COUNT(*)。
//
// 决策：D1 拒绝"LEFT JOIN + COUNT(DISTINCT)",NULL 行会让计数失真。
// sessions 一旦写入即持久,collector 重启丢 metric 行不影响 sessions 计数。
//
// 桶归属用**预计算的区间**（CASE 表达式），不再逐行 strftime(..., 'localtime')
// 做时区换算 —— 后者是桶查询的大头，且**强平台相关**（见 bucketCaseExpr）。
func queryBucketSessionsCount(db *sql.DB, sinceMs, untilMs int64, filter Filter, ivals []bucketInterval) (sessionsCountMap, error) {
	if len(ivals) == 0 {
		return sessionsCountMap{}, nil
	}
	caseExpr, args := bucketCaseExpr("s.started_at", ivals)
	// **筛选条件与明细路径共用 filterClause**：桶与明细的过滤语义必须一致，
	// 否则"表格筛了、趋势图没筛"（桶原本只按时间过滤就是这个毛病）。
	//
	// 参数顺序 = SQL 文本里的占位符顺序：CASE（SELECT 里）→ since → filter → until。
	where := "WHERE s.started_at >= ?"
	args = append(args, sinceMs)
	where += filterClause(filter, &args)
	// untilMs == 0 = 无上界（CLI 路径 SQL 一个字不变）；非 0 才拼上界条件。
	if untilMs != 0 {
		where += " AND s.started_at < ?"
		args = append(args, untilMs)
	}
	sqlStr := fmt.Sprintf(`
SELECT %s AS bucket, COUNT(*) AS sessions
FROM sessions s
%s
GROUP BY bucket
HAVING bucket IS NOT NULL
`, caseExpr, where)

	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := sessionsCountMap{}
	for rows.Next() {
		var b string
		var n int64
		if err := rows.Scan(&b, &n); err != nil {
			return nil, err
		}
		out[b] = n
	}
	return out, rows.Err()
}

// queryBucketTokensSum 走 sessions JOIN metrics,按桶 key SUM 4 字段。
//
// 决策（design Decision 4 + 5）：归桶键与窗口过滤**统一**用 m.captured_at
// （按消费时刻归集），hourly / daily 语义一致：
//   - 跨天 session 的 token 按实际消费日分布到各天，不再全堆在 session 起始那天
//   - 窗口过滤 m.captured_at >= ?：窗口外没有活动的 session 不参与
//
// 注意与 queryBucketSessionsCount 的区别：sessions 计数仍按 s.started_at 归桶
// （"该时段开始了多少个 session"），与词元桶（"该时段消耗了多少词元"）
// 是两个独立的量，各自语义正确，不可混为一谈。
//
// 桶归属用**预计算的区间**（CASE 表达式），不再逐行 strftime(..., 'localtime')
// 做时区换算 —— 后者是桶查询的大头，且**强平台相关**（见 bucketCaseExpr）。
func queryBucketTokensSum(db *sql.DB, sinceMs, untilMs int64, filter Filter, ivals []bucketInterval) (tokensSumMap, error) {
	if len(ivals) == 0 {
		return tokensSumMap{}, nil
	}
	caseExpr, args := bucketCaseExpr("m.captured_at", ivals)
	// **筛选条件与明细路径共用 filterClause**（见 queryBucketSessionsCount 的注释）。
	//
	// 参数顺序 = SQL 文本里的占位符顺序：CASE（SELECT 里）→ since → filter → until。
	where := "WHERE m.captured_at >= ?"
	args = append(args, sinceMs)
	where += filterClause(filter, &args)
	// untilMs == 0 = 无上界（CLI 路径 SQL 一个字不变）；非 0 才拼上界条件。
	if untilMs != 0 {
		where += " AND m.captured_at < ?"
		args = append(args, untilMs)
	}
	sqlStr := fmt.Sprintf(`
SELECT %s AS bucket,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'input'          THEN m.value END), 0) AS INTEGER) AS in_tok,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'output'         THEN m.value END), 0) AS INTEGER) AS out_tok,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'cacheCreation' THEN m.value END), 0) AS INTEGER) AS cre_tok,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'cacheRead'     THEN m.value END), 0) AS INTEGER) AS read_tok
FROM sessions s
JOIN metrics m ON m.session_id = s.id
%s
GROUP BY bucket
HAVING bucket IS NOT NULL
`, caseExpr, where)

	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := tokensSumMap{}
	for rows.Next() {
		var b string
		var t tokensSum
		if err := rows.Scan(&b, &t.in, &t.out, &t.cre, &t.read); err != nil {
			return nil, err
		}
		out[b] = t
	}
	return out, rows.Err()
}

// bucketStrftimeExpr 返回 SQLite strftime 表达式（SQL 注入安全:kind 与 tsCol 都被上游限定）。
//
//   - "hour" → "strftime('%H:00', tsCol/1000, 'unixepoch', 'localtime')"
//   - "day"  → "strftime('%Y-%m-%d', tsCol/1000, 'unixepoch', 'localtime')"
//
// 复用 'localtime' modifier 保证与 TodayStartMillis 本地时区语义一致。
//
// **只用于测试**：生产路径不再用它 —— 逐行的 'localtime' 时区换算是桶查询的
// 大头（实测 454ms 里约 400ms 是它），现在改用预计算的归属区间做 range join。
// 它保留下来当**参考实现**：parity 测试拿它跟新的区间表逐桶对比，确保
// "换成区间"没有改变任何一个 metric 的归属。
func bucketStrftimeExpr(kind, tsCol string) string {
	switch kind {
	case "hour":
		return fmt.Sprintf("strftime('%%H:00', %s/1000, 'unixepoch', 'localtime')", tsCol)
	case "day":
		return fmt.Sprintf("strftime('%%Y-%%m-%%d', %s/1000, 'unixepoch', 'localtime')", tsCol)
	}
	return "''" // unreachable,QueryBucketSummary 已校验
}

type bucketSlot struct {
	key       bucketKey // SQL bucket key（"17:00" 或 "2026-09-24"）
	label     string    // text 用（"17:00*" / "09-24"）
	iso       string    // JSON bucket_iso
	unixMs    int64     // JSON bucket_unix_ms
	isCurrent bool
	// startMs / endMs 是该桶的**归属区间**（UTC 毫秒，半开区间 `[startMs, endMs)`），
	// 供 range join 用：桶里的 metric 就是 captured_at 落在该区间内的那些。
	//
	// 区间边界按"真实存在的本地日历边界"算 —— 不是 unixMs + 3600000
	// （夏令时日会差 1 小时），也**不是** unixMs 本身（重复小时时 unixMs 是
	// 较晚的那一个，而真实起点是较早的那个）。
	//
	// **不存在的本地小时**（前拨日被跳过的那一个）：区间为空
	// （endMs == startMs），该桶不接收任何行 —— 与旧的逐行 localtime 换算
	// 一致（本地时间轴上那一刻根本不存在，没有任何 metric 能落到它身上）。
	startMs int64
	endMs   int64
}

// localHourStart 返回"本地日历小时 (y,m,d,h) 的真实起点"（UTC 毫秒）与该小时是否存在。
//
// **不能用 time.Date 直接拿**：Go 对**不存在**的本地时刻（前拨日被跳过的那一小时）
// 会归一化成相邻时刻，对**重复**的本地时刻（回拨日出现两次的那一小时）只给其中一个。
// 直接用会让桶的边界与旧的逐行 localtime 换算产生偏差（前拨日的 02:00 桶会
// 抢走 01:00 那一小时的行）。
//
// 本函数的判定规则：
//   - time.Date 归一化后**日历字段全变了** → 该本地小时不存在（时区跳过它）
//   - 往前一小时看，若那一小时在本地也是同一个钟点 → 此刻是**重复**时刻里
//     较晚的那个 → 真实起点是前一小时（较早的那个）
//
// 回拨日（本地 01:00 出现两次）：真实起点 = 较早的那个 01:00 → 该桶的区间
// 覆盖两个小时，与旧实现（两个 01:00 都映射到同一个 "01:00" 桶）一致。
//
// 前拨日（本地 02:00 不存在）：返回 exists=false → 该桶区间为空。
func localHourStart(y, m, d, h int, loc *time.Location) (int64, bool) {
	t := time.Date(y, time.Month(m), d, h, 0, 0, 0, loc)
	if t.Hour() != h || t.Day() != d || t.Year() != y || t.Month() != time.Month(m) {
		return 0, false // 本地时间轴上不存在这一小时
	}
	// 重复时刻：往前一小时看，若本地钟点仍是 h，说明此刻是较晚的那个
	if prev := t.Add(-time.Hour); prev.In(loc).Hour() == h {
		t = prev
	}
	return t.UnixMilli(), true
}

// nextExistingHourStart 返回 (y,m,d,h) 之后**第一个真实存在**的本地小时的起点。
//
// 用于给桶算区间上界：前拨日里 h+1 不存在，区间要一直跨到 h+2（跳过空桶）。
// 找不到（理论上 24 小时内必有存在的小时）时返回 0。
func nextExistingHourStart(y, m, d, h int, loc *time.Location) int64 {
	for i := 1; i <= 24; i++ {
		hh := h + i
		yy, mm, dd := y, m, d
		for hh >= 24 {
			hh -= 24
			ny, nm, nd := time.Date(yy, time.Month(mm), dd, 0, 0, 0, 0, loc).AddDate(0, 0, 1).Date()
			yy, mm, dd = ny, int(nm), nd
		}
		if ms, ok := localHourStart(yy, mm, dd, hh, loc); ok {
			return ms
		}
	}
	return 0
}

// localDayStart 返回本地日历日 (y,m,d) 的起点（UTC 毫秒）。
//
// 日界总是存在的（没有哪个时区会跳过一整天），但**长度不一定是 24 小时**
// —— 夏令时切换日是 23 或 25 小时。用 AddDate 推进日界（而不是加 24h），
// 区间长度自然正确。
func localDayStart(y, m, d int, loc *time.Location) int64 {
	return time.Date(y, time.Month(m), d, 0, 0, 0, 0, loc).UnixMilli()
}

// bucketIntervalsFromSlots 把桶骨架转成"归属区间表"。
//
// 每项是一个桶的 (key, [startMs, endMs))。这张表随后作为 SQL 常量表传进去做
// range join —— 替掉旧的逐行 strftime(...,'localtime') 时区换算（那一步占了
// 桶查询的大头：实测 454ms 里有约 400ms 是它）。
//
// **key 必须与桶骨架的 key 逐字一致**（"2026-09-24" / "17:00"）—— 归集结果
// 按 key 与骨架合并。
func bucketIntervalsFromSlots(slots []bucketSlot) []bucketInterval {
	out := make([]bucketInterval, 0, len(slots))
	for _, s := range slots {
		out = append(out, bucketInterval{key: s.key, startMs: s.startMs, endMs: s.endMs})
	}
	return out
}

// bucketInterval 是一个桶的归属区间：半开区间 `[startMs, endMs)`。
type bucketInterval struct {
	key     bucketKey // 桶 key（与骨架一致）
	startMs int64     // 含
	endMs   int64     // 不含
}

// bucketSkeleton 生成桶骨架（按时间升序）。
//
// untilMs == 0（**无上界**，CLI 路径）走旧规则：
//   - kind="hour":rows = currentHour+1（0..currentHour,partial 当前小时末尾加 "*"）
//   - kind="day": rows = (todayStart - sinceMs)/86400000 + 1
//
// sinceMs 必须对齐到本地时区午夜(由 QueryStats 在调 QueryBucketSummary 前保证,
// 见 design Decision 6);否则 day count 可能偏 1。本函数不做容错——caller 责任。
//
// untilMs != 0（web 的「昨日」/ 自定义区间）走 bucketSkeletonRange：区间是真正的
// 半开区间 `[sinceMs, untilMs)`，**不再一路长到今天**。
func bucketSkeleton(kind string, now time.Time, todayStartMs int64, sinceMs int64, untilMs int64) []bucketSlot {
	if untilMs != 0 {
		return bucketSkeletonRange(kind, now, sinceMs, untilMs)
	}
	switch kind {
	case "hour":
		currentHour := now.Hour()
		out := make([]bucketSlot, 0, currentHour+1)
		for h := 0; h <= currentHour; h++ {
			hourStart := time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, now.Location())
			key := fmt.Sprintf("%02d:00", h)
			label := key
			if h == currentHour {
				label = key + "*"
			}
			out = append(out, bucketSlot{
				key:       key,
				label:     label,
				iso:       hourStart.Format("2006-01-02T15:04"), // "YYYY-MM-DDTHH:00" 严格匹配 spec 措辞
				unixMs:    hourStart.UnixMilli(),
				isCurrent: h == currentHour,
				startMs:   hourIntervalStart(now, h),
				endMs:     hourIntervalEnd(now, h),
			})
		}
		return out
	case "day":
		todayStart := time.UnixMilli(todayStartMs)
		// sinceMs → todayStart 整 0 点的天数(含 today)。
		// 用四舍五入而非向下取整：本地时区若有夏令时，"跨 N 个日历日"的两端
		// 午夜相差 (N-1)*24h ± 1h，向下取整会少算一天（春季调时后少一桶）。
		// Decision 6 让 since 对齐午夜后，days 恰好 = --day N 的 N。
		days := max(int(math.Round(float64(todayStartMs-sinceMs)/float64(24*time.Hour/time.Millisecond)))+1, 1)
		out := make([]bucketSlot, 0, days)
		for i := days - 1; i >= 0; i-- {
			dayStart := todayStart.AddDate(0, 0, -i)
			key := dayStart.Format("2006-01-02")
			out = append(out, bucketSlot{
				key:       key,
				label:     dayStart.Format("01-02"),
				iso:       dayStart.Format("2006-01-02"),
				unixMs:    dayStart.UnixMilli(),
				isCurrent: false,
				// 归属区间：该本地日的 [00:00, 次日 00:00) —— 用 AddDate 推进，
				// 夏令时切换日自然是 23 / 25 小时（不是固定 24h）。
				startMs: dayStart.UnixMilli(),
				endMs:   dayStart.AddDate(0, 0, 1).UnixMilli(),
			})
		}
		return out
	}
	return nil
}

// hourIntervalStart 返回 now 当天第 h 个本地小时的归属区间起点（UTC 毫秒）。
//
// 该本地小时不存在（时区前拨跳过）时返回 0 —— 调用方据此把区间置空。
func hourIntervalStart(now time.Time, h int) int64 {
	ms, ok := localHourStart(now.Year(), int(now.Month()), now.Day(), h, now.Location())
	if !ok {
		return 0
	}
	return ms
}

// hourIntervalEnd 返回 now 当天第 h 个本地小时的归属区间上界（UTC 毫秒，不含）。
//
// 上界 = 下一个**存在**的本地小时的起点（前拨日跳过不存在的那一小时，
// 区间直接跨到再下一个小时）—— 与旧的逐行 localtime 换算一致。
//
// 该本地小时本身不存在（时区前拨跳过）时返回 0 —— 与 hourIntervalStart 配套，
// 让该桶的区间为空（`[0, 0)`），不接收任何行。
func hourIntervalEnd(now time.Time, h int) int64 {
	if _, ok := localHourStart(now.Year(), int(now.Month()), now.Day(), h, now.Location()); !ok {
		return 0
	}
	return nextExistingHourStart(now.Year(), int(now.Month()), now.Day(), h, now.Location())
}

// bucketSkeletonRange 按**半开区间** `[sinceMs, untilMs)` 生成桶骨架（按时间升序）。
//
// 末桶由 `until-1ms` 定位（区间是半开的，但最后一刻仍属于某个桶）：
//   - 日桶：首桶 = since 所在日，末桶 = until-1ms 所在日
//   - 小时桶：首桶 = since 所在小时的整点，末桶 = until-1ms 所在小时
//
// **小时桶按日历小时推进**（不是 `Add(time.Hour)` 绝对时长）：回拨日 01:00 出现
// 两次、前拨日 02:00 不存在 —— 绝对时长会分别产出重复桶 / 少一个桶。key 由日历
// 字段拼（不能用 `time.Date` 归一化后的值，否则不存在的钟点会撞上相邻钟点）。
// **小时桶只支持单日区间**：key 只有钟点，跨天会互相覆盖 —— 跨天返回 nil，
// 由 queryBucketSummaryAt 提前给出明确报错。
//
// **日桶逐日用 AddDate 推进**，不用 24h 除法 —— 本地时区跨夏令时会让"跨 N 个
// 日历日"的首末午夜相差 N×24h ± 1h，除法会偏一天（旧实现靠 math.Round 兜这个
// 偏差，新路径从根上没有偏差）。
//
// isCurrent 只给**含 now 的那个小时桶**（今日窗口的最后一个桶）；已经过去的
// 区间（昨日 / 自定义）没有"当前小时"，全部 false —— "*" 后缀因此也只出现在
// 今日。日桶与旧规则一致：恒 false。
func bucketSkeletonRange(kind string, now time.Time, sinceMs, untilMs int64) []bucketSlot {
	loc := now.Location()
	since := time.UnixMilli(sinceMs).In(loc)
	last := time.UnixMilli(untilMs - 1).In(loc)

	switch kind {
	case "hour":
		y, m, d := since.Date()
		h := since.Hour()
		lastY, lastM, lastD := last.Date()
		lastH := last.Hour()
		// hour 的桶 key 只有钟点（SQL 侧 `strftime('%H:00')` 也一样），跨天区间
		// 会让不同天的同一钟点互相覆盖 —— 这里直接不生成，由 queryBucketSummaryAt
		// 提前给出明确的报错（比静默产出错桶好）。
		if y != lastY || m != lastM || d != lastD {
			return nil
		}
		var out []bucketSlot
		for {
			slot := time.Date(y, m, d, h, 0, 0, 0, loc)
			// **key / label / iso 由日历字段拼**，不能用 slot（归一化后的值）：
			// Go 对不存在的本地时刻会归一化成相邻时刻 —— 2026-03-08 02:00 在
			// America/New_York 会被归一化成 01:00，用它拼 key 就又撞出重复桶。
			key := fmt.Sprintf("%02d:00", h)
			iso := fmt.Sprintf("%04d-%02d-%02dT%02d:00", y, int(m), d, h)
			isCurrent := !now.Before(slot) && now.Before(slot.Add(time.Hour))
			label := key
			if isCurrent {
				label = key + "*"
			}
			out = append(out, bucketSlot{
				key:   key,
				label: label,
				iso:   iso, // "YYYY-MM-DDTHH:00" 与旧规则同格式
				// 前拨日那个不存在的钟点（幽灵槽）归一化后与前一桶同一时刻 →
				// bucket_unix_ms 会与前一桶相同；key / label / iso 才是权威的。
				unixMs:    slot.UnixMilli(),
				isCurrent: isCurrent,
				// 归属区间：起点 = 该本地小时的**真实**起点（重复小时取较早的那个；
				// 不存在则为空区间），上界 = 下一个**存在**的本地小时的起点。
				startMs: hourIntervalStart(time.Date(y, m, d, 0, 0, 0, 0, loc), h),
				endMs:   hourIntervalEnd(time.Date(y, m, d, 0, 0, 0, 0, loc), h),
			})
			if y == lastY && m == lastM && d == lastD && h == lastH {
				break
			}
			// **按日历小时推进**（墙上时钟 +1），不是 Add(time.Hour)（绝对时长）：
			//   - 回拨日 01:00 出现两次 → 绝对时长会产出两个 "01:00" 桶（key 撞车、
			//     数值重复一遍）；按日历推进只出一个，与 SQL 合并两个 1 点的语义一致
			//   - 前拨日 02:00 不存在 → 绝对时长会跳过它（少一个桶），而 web 的补齐
			//     逻辑又会补出重复的末桶；按日历推进照样出满 24 个槽（02:00 恒为 0）
			if h == 23 {
				h = 0
				ny, nm, nd := time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1).Date()
				y, m, d = ny, nm, nd
			} else {
				h++
			}
		}
		return out
	case "day":
		first := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, loc)
		lastDay := time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc)
		var out []bucketSlot
		for d := first; !d.After(lastDay); d = d.AddDate(0, 0, 1) {
			key := d.Format("2006-01-02")
			out = append(out, bucketSlot{
				key:       key,
				label:     d.Format("01-02"),
				iso:       key,
				unixMs:    d.UnixMilli(),
				isCurrent: false,
				// 归属区间：该本地日的 [00:00, 次日 00:00) —— 用 AddDate 推进，
				// 夏令时切换日自然是 23 / 25 小时（不是固定 24h）。
				startMs: d.UnixMilli(),
				endMs:   d.AddDate(0, 0, 1).UnixMilli(),
			})
		}
		return out
	}
	return nil
}
