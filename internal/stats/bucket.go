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

	// 两条独立 SQL(D1);map merge 阶段保证 bucket key 一致
	sessionsCount, err := queryBucketSessionsCount(db, kind, sinceMs, untilMs, filter)
	if err != nil {
		return nil, fmt.Errorf("桶 sessions count 失败: %w", err)
	}
	tokensSum, err := queryBucketTokensSum(db, kind, sinceMs, untilMs, filter)
	if err != nil {
		return nil, fmt.Errorf("桶 tokens sum 失败: %w", err)
	}

	// 骨架 + 填充(skeleton 已按时间升序)
	todayStartMs := startOfDayMillis(now)
	skeleton := bucketSkeleton(kind, now, todayStartMs, sinceMs, untilMs)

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

// queryBucketSessionsCount 只走 sessions 表,按桶 key COUNT(*)。
//
// 决策：D1 拒绝"LEFT JOIN + COUNT(DISTINCT)",NULL 行会让计数失真。
// sessions 一旦写入即持久,collector 重启丢 metric 行不影响 sessions 计数。
func queryBucketSessionsCount(db *sql.DB, kind string, sinceMs, untilMs int64, filter Filter) (sessionsCountMap, error) {
	bucketExpr := bucketStrftimeExpr(kind, "s.started_at")
	// **筛选条件与明细路径共用 filterClause**：桶与明细的过滤语义必须一致，
	// 否则"表格筛了、趋势图没筛"（桶原本只按时间过滤就是这个毛病）。
	args := []any{sinceMs}
	where := "WHERE s.started_at >= ?" + filterClause(filter, &args)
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
`, bucketExpr, where)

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

// queryBucketTokensSum 走 sessions LEFT JOIN metrics,按桶 key SUM 6 字段。
//
// 决策（design Decision 4 + 5）：归桶键与窗口过滤**统一**用 m.captured_at
// （按消费时刻归集），hourly / daily 语义一致：
//   - 跨天 session 的 token 按实际消费日分布到各天，不再全堆在 session 起始那天
//   - 窗口过滤 m.captured_at >= ?：窗口外没有活动的 session 不参与
//     （LEFT JOIN 退化为 INNER JOIN 语义）
//
// 注意与 queryBucketSessionsCount 的区别：sessions 计数仍按 s.started_at 归桶
// （"该时段开始了多少个 session"），与词元桶（"该时段消耗了多少词元"）
// 是两个独立的量，各自语义正确，不可混为一谈。
func queryBucketTokensSum(db *sql.DB, kind string, sinceMs, untilMs int64, filter Filter) (tokensSumMap, error) {
	const tsCol = "m.captured_at"
	bucketExpr := bucketStrftimeExpr(kind, tsCol)
	// **筛选条件与明细路径共用 filterClause**（见 queryBucketSessionsCount 的注释）。
	args := []any{sinceMs}
	where := "WHERE m.captured_at >= ?" + filterClause(filter, &args)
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
LEFT JOIN metrics m ON m.session_id = s.id
%s
GROUP BY bucket
`, bucketExpr, where)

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
			})
		}
		return out
	}
	return nil
}

// bucketSkeletonRange 按**半开区间** `[sinceMs, untilMs)` 生成桶骨架（按时间升序）。
//
// 末桶由 `until-1ms` 定位（区间是半开的，但最后一刻仍属于某个桶）：
//   - 日桶：首桶 = since 所在日，末桶 = until-1ms 所在日
//   - 小时桶：首桶 = since 所在小时的整点，末桶 = until-1ms 所在小时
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
		first := time.Date(since.Year(), since.Month(), since.Day(), since.Hour(), 0, 0, 0, loc)
		lastHour := time.Date(last.Year(), last.Month(), last.Day(), last.Hour(), 0, 0, 0, loc)
		var out []bucketSlot
		for h := first; !h.After(lastHour); h = h.Add(time.Hour) {
			key := h.Format("15:00")
			isCurrent := !now.Before(h) && now.Before(h.Add(time.Hour))
			label := key
			if isCurrent {
				label = key + "*"
			}
			out = append(out, bucketSlot{
				key:       key,
				label:     label,
				iso:       h.Format("2006-01-02T15:04"), // "YYYY-MM-DDTHH:00" 与旧规则同格式
				unixMs:    h.UnixMilli(),
				isCurrent: isCurrent,
			})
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
			})
		}
		return out
	}
	return nil
}
