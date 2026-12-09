// Package stats 提供 ccl stats 的查询逻辑：直接读 SQLite 文件，不走 daemon HTTP。
//
// 决策（见 design.md §7）：
//   - 单写者（daemon）+ 多读者（ccl stats）：WAL 保证并发安全
//   - 聚合在 SQL 层完成：按 metric name SUM(value) GROUP BY session / provider / project
//   - 不解析 protobuf：metrics 表已经是宽表
package stats

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNoDatabase 表示 db 文件不存在（user 没跑过 ccl 或没启用 OTel）。
var ErrNoDatabase = errors.New("telemetry db 不存在")

// Query 是 ccl stats 的查询参数。
//
// 决策（stats-time-buckets §D4 + §D10 + usage-custom-range-tooltip §D1）：
//   - 砍掉 Since time.Time（由 `--day` 派生 detail 起点,避免 detail/summary 窗口割裂）
//   - Buckets *int：nil = 不启用桶聚合（向后兼容,旧 ccl stats 字节级一致 JSON）;
//     非 nil → 启用,*Buckets 即 N;kind 推导规则:N==1 → "hour",else → "day"
//   - Clock func() time.Time：nil = fallback time.Now（向后兼容,旧 caller 字节级一致）;
//     非 nil → 内部所有 time.Now() 走该函数,实现 deterministic 测试
//     （与 collector.Store.WithClock 模式对齐,见 spec/stats-query "stats query
//     accepts an optional clock"）。Query 不进 JSON 输出（Result 只用 Sessions /
//     Totals / BucketRows / BucketTotals 等具体字段,无 Query 反序列化需求）,
//     所以不加 json tag。
//   - Since / Until / BucketKind（usage-custom-range-tooltip）：显式区间三元组,
//     给 web 层的「今日 / 昨日 / 自定义区间」用。**零值语义各自明确**，既有调用方
//     零改动、CLI 路径逐字不变：
//     Since 零值 = 按 Buckets 推导；Until 零值 = **无上界**（不是 now —— 现路径的
//     SQL 只有 >=，把零值解释成 now 等于给 CLI 悄悄加上界）；BucketKind 空 = 按旧
//     规则推导。任一非零即启用桶聚合（web 不再走 Buckets 路径）。
type Query struct {
	Buckets    *int             // nil = 不启用桶聚合;非 nil = 启用,N ∈ [1,90]
	Since      time.Time        // 窗口下界（含）;零值 = 按 Buckets 推导
	Until      time.Time        // 窗口上界（不含）;零值 = 无上界
	BucketKind string           // "hour" / "day";空 = 按旧规则推导（Buckets==1 → hour）
	ByProvider bool             // 按 provider 聚合
	ByProject  bool             // 按 project 聚合
	ByModel    bool             // 按 model 聚合（web-usage-stats-ui §D8）
	Project    string           // 精确匹配 session.cwd 的项目名（路径最后一段）
	Model      string           // 精确匹配 session.model（SQL 层过滤）
	Provider   string           // 精确匹配 session.provider（SQL 层过滤）
	Clock      func() time.Time // nil = time.Now;非 nil = 注入 clock(测试 / 跨包 deterministic)

	// SkipBuckets = true 时**不跑桶聚合**（桶结果留空）。
	//
	// 为什么需要它：web 层的占比查询只需要明细行，桶聚合的结果会被直接丢弃
	// —— 而桶聚合是这个包里最贵的一段（桶 tokens 查询要按 metric 的
	// captured_at 归集；改用预计算区间前，逐行时区换算是它的大头）。
	// "要不要桶"必须由调用方显式声明，不能靠"跑完再扔"。
	//
	// 零值 = false = 现有行为（CLI 路径不受影响）。
	SkipBuckets bool
}

// Filter 是统计查询的筛选条件（精确匹配）。
//
// **明细与桶视图共用同一份 Filter**：两条 SQL 的过滤语义必须逐字一致，否则
// 会出现"表格按 provider 筛了、趋势图没筛"这种错位（真的发生过 —— 桶的
// SQL 原本只按时间过滤）。
type Filter struct {
	Project  string // 精确匹配 session.cwd 的项目名（路径最后一段）
	Model    string // 精确匹配 session.model
	Provider string // 精确匹配 session.provider
}

// Filter 返回 Query 里的筛选条件。
//
// 项目值在这里**归一**成项目名（路径的最后一段）—— 用户在框里粘一整条路径
// 也能命中界面上显示的那个项目名。归一只在这一处做。
func (q Query) Filter() Filter {
	return Filter{
		Project:  projectKey(q.Project),
		Model:    q.Model,
		Provider: q.Provider,
	}
}

// projectKey 把项目过滤值归一成"项目名"（路径的最后一段）。
//
// 空串表示不过滤 —— 归一前后都必须是空串（filepath.Base("") = "."，会把
// "不过滤"变成"匹配名为 . 的项目"）。
func projectKey(s string) string {
	if s == "" {
		return ""
	}
	return filepath.Base(s)
}

// filterClause 返回筛选条件对应的 SQL 片段，并把参数按**固定顺序**追加到 args。
//
// **顺序固定：project → model → provider**（明细与桶共用，改一处要改两处 ——
// 所以只有这一个函数）。
//
// **精确匹配，不是子串匹配**：三个筛选器都是"等于"。本机实测过子串匹配的
// 后果：provider 有 minimax / minimax-m3 / minimax-m3.1-flash / minimax-me
// 五个，输入 "minimax" 会一次命中五个 —— 用户以为自己选了一个，实际拿到
// 的是一堆，"用量"数字对不上占比分解里的任何一条。
//
//   - provider / model：库里的列就是那个值，直接等值。
//   - project：库里存的是**完整路径**，界面上显示的是**项目名**
//     （PROJECT 列 = filepath.Base(cwd)）。所以项目过滤匹配的是"路径的最后
//     一段精确等于输入值"。
//
// **为什么 project 用 substr 而不是 LIKE '%/名字'**：
//   - SQLite 的 `_` 匹配任意**单个**字符 → `my_project` 会命中 `myXproject`；
//     且 `LIKE` 对 ASCII **默认不区分大小写** → `CC-Launcher` 会命中
//     `cc-launcher`。老实现（likeArg）只转义了 `%`，这两个坑都在。
//   - `substr(X, -N)` 取 X 的最后 N 个字符，与 "/"||名字 做**字符串等值**比较
//     —— 没有通配符、没有大小写问题、不用 ESCAPE 子句、不用转义函数。
//
// REPLACE 把 Windows 的 '\' 换成 '/' —— 一条表达式覆盖两个平台（Windows 上
// 的 cwd 是 C:\Users\x\project，末段比较要按 '/' 归一）。
func filterClause(f Filter, args *[]any) string {
	var clause string
	if f.Project != "" {
		clause += " AND (s.cwd = ? OR substr(REPLACE(s.cwd, '\\', '/'), -(length(?) + 1)) = ?)"
		*args = append(*args, f.Project, f.Project, "/"+f.Project)
	}
	if f.Model != "" {
		clause += " AND s.model = ?"
		*args = append(*args, f.Model)
	}
	if f.Provider != "" {
		clause += " AND s.provider = ?"
		*args = append(*args, f.Provider)
	}
	return clause
}

// now 返回 Query 注入的 clock 或 fallback time.Now。
//
// unexported helper:QueryStats 内部统一调用入口,避免每个 time.Now 点都重复
// "q.Clock != nil ? q.Clock() : time.Now" 三元式。
func (q Query) now() time.Time {
	if q.Clock != nil {
		return q.Clock()
	}
	return time.Now()
}

// SessionStats 是单个 session（或聚合行）的指标。
//
// StartedAt 改为指针类型：totals 行没有真实时间（time.Time 零值会让 JSON 输出
// "0001-01-01T00:00:00Z"，误导成数据错误），nil 时 omitempty 跳过。
type SessionStats struct {
	SessionID    string            `json:"session_id"`
	Project      string            `json:"project"`
	Provider     string            `json:"provider,omitempty"`
	Model        string            `json:"model,omitempty"`
	StartedAt    *time.Time        `json:"started_at,omitempty"`
	InputTokens  int64             `json:"input_tokens"`
	OutputTokens int64             `json:"output_tokens"`
	CacheCreate  int64             `json:"cache_creation_tokens"`
	CacheRead    int64             `json:"cache_read_tokens"`
	ExtraLabels  map[string]string `json:"extra_labels,omitempty"`
}

// TotalTokens 返回四类词元之和：输入 + 输出 + 缓存读 + 缓存写。
//
// **四类都算**：缓存写虽然几乎恒为 0，但它确实有值（本机实测 90 天里有 2 天
// 非零，来自讯飞链路）—— 少算一类，总量就跟真实消耗对不上。
func (s SessionStats) TotalTokens() int64 {
	return s.InputTokens + s.OutputTokens + s.CacheRead + s.CacheCreate
}

// CacheRatio 返回缓存词元占总词元的比例。
//
// 第二个返回值 ok 为 false 表示**总量为零** —— 此时比例**无定义**，不是 0。
// 区分这两者很重要：0 说的是「测到了，缓存占比是 0」，无定义说的是「这一格
// 没有数据」。界面上的占位符由调用方据此决定（CLI 用 `-`，网页用 `—`）。
func (s SessionStats) CacheRatio() (float64, bool) {
	return cacheRatio(s.InputTokens, s.OutputTokens, s.CacheRead, s.CacheCreate)
}

// cacheRatio 是 CacheRatio 的共用实现。
//
// **为什么两个结构各挂方法、底下共用这一个函数**：SessionStats 与 BucketRow
// 的字段名恰好相同，但各挂各的方法 —— 调用方写的是 `row.CacheRatio()` 而不是
// `cacheRatio(a, b, c, d)`，**传错参数顺序的机会从根上没了**。
//
// 而底下共用一个函数，是为了**两套实现不会分叉**（改一边忘了另一边 →
// CLI 和网页报出不同的缓存占比）。
func cacheRatio(input, output, cacheRead, cacheCreate int64) (float64, bool) {
	total := input + output + cacheRead + cacheCreate
	if total == 0 {
		return 0, false
	}
	return float64(cacheRead+cacheCreate) / float64(total), true
}

// Result 是 ccl stats 的整体输出。
//
// 决策（stats-time-buckets §D4）：
//   - BucketRows / BucketTotals 用 omitempty;Query.Buckets == nil 时这两个字段
//     JSON 输出完全缺失,保证旧消费者字节级兼容
//   - BucketTotals 是 *BucketRow(nil=无桶聚合);非 nil 时 Label/BucketISO/BucketUnixMs/
//     IsCurrent 留零值(总和行无单一 bucket 标识)
type Result struct {
	Since        time.Time      `json:"since"`
	GroupBy      string         `json:"group_by,omitempty"` // "provider" / "project" / "session"
	Sessions     []SessionStats `json:"sessions"`
	Totals       SessionStats   `json:"totals"`
	BucketRows   []BucketRow    `json:"bucket_rows,omitempty"`
	BucketTotals *BucketRow     `json:"bucket_totals,omitempty"`

	// Timings 是本次查询的分段耗时（毫秒）。
	//
	// **不进 JSON 输出**（`json:"-"`）—— CLI 的 `--json` 输出必须逐字节不变，
	// 而耗时是每次都不同的值，混进去会让"两次输出应当相同"的断言失效。
	// web 层用它把"慢在哪一段"写进日志。
	Timings Timings `json:"-"`
}

// Timings 是一次查询里各段的耗时（毫秒）。
type Timings struct {
	DetailMs  int64 // 明细聚合（sessions 查询）
	BucketsMs int64 // 桶聚合（桶查询 + 骨架）
}

// DefaultSince 默认窗口为 7 天前。
func DefaultSince() time.Time { return time.Now().AddDate(0, 0, -7) }

// oldestBucketStart 返回 --day N 桶视图的最旧桶那天的本地 00:00。
//
// design Decision 6：detail 视图的窗口起点必须与桶视图的窗口起点重合，
// 否则 detail totals ≠ Σbucket rows（原实现 detail 覆盖 [now-Nd, now]、
// 桶覆盖 [todayStart-(N-1)d, todayStart]，两者错开约一天）。
//
// N=1 → 今天 00:00（hourly 桶覆盖当天 0..currentHour）。
func oldestBucketStart(now time.Time, n int) time.Time {
	if n < 1 {
		n = 1
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return midnight.AddDate(0, 0, -(n - 1))
}

// QueryStats 打开 db，读聚合，返回 Result。
//
// 调用方负责输出（表格 / JSON）。
//
// detail since 推导（stats-time-buckets §D10 + design Decision 6）：
//   - q.Buckets != nil:detail since = 最旧桶那天的本地 00:00（与桶视图完全同窗口）
//   - q.Buckets == nil:detail since = now - 7 days（不午夜对齐）
//
// 桶聚合（q.Buckets != nil 时）：
//   - kind 推导:N==1 → "hour",else → "day"
//   - 调 QueryBucketSummary;结果填到 result.BucketRows + result.BucketTotals
//   - ErrNoDatabase → 整 func return error;其它 SQL 错误 → stderr warning,
//     BucketRows/BucketTotals 留空(明细仍正常返回,不因桶失败而拖累 detail)
func QueryStats(dbPath string, q Query) (*Result, error) {
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s；请先跑 ccl 启动一个 session", ErrNoDatabase, dbPath)
		}
		return nil, fmt.Errorf("读 db 失败: %w", err)
	}

	// mode=ro 防止误写
	db, err := sql.Open("sqlite", dbPath+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	// detail since:有 Buckets 时对齐到**最旧桶那天的本地 00:00**(design Decision 6);
	// 否则默认 7 天前。
	// 时间源走 q.now()(Query.Clock 注入或 fallback time.Now),让 smoke test
	// 能与 collector.Store.WithClock 共享同一 mock today(见 spec/stats-query
	// "stats query accepts an optional clock")。
	//
	// 显式 Since（web 层）优先；零值走原有推导分支 —— CLI 路径逐字不变。
	// Until 零值 = **无上界**（不是 now）—— detail SQL 与桶 SQL 都不拼上界条件。
	since, until := q.window()

	groupBy := "session"
	switch {
	case q.ByProject && q.ByProvider:
		groupBy = "project+provider"
	case q.ByProject:
		groupBy = "project"
	case q.ByProvider:
		groupBy = "provider"
	case q.ByModel:
		groupBy = "model"
	}

	sqlStr, args := buildSessionStatsSQL(groupBy, q, since, until)

	tDetail := time.Now()
	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, fmt.Errorf("查询失败: %w", err)
	}
	defer rows.Close()

	result := &Result{Since: since, GroupBy: groupBy}
	for rows.Next() {
		var ss SessionStats
		var cwd, provRaw, model, labelsJSON string
		var startedAtMs int64
		if err := rows.Scan(
			&ss.SessionID, &startedAtMs, &provRaw, &cwd, &model,
			&ss.InputTokens, &ss.OutputTokens, &ss.CacheCreate, &ss.CacheRead,
			&labelsJSON,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		startedAt := time.UnixMilli(startedAtMs)
		ss.StartedAt = &startedAt
		ss.Project = projectName(cwd)
		ss.Provider = providerName(provRaw, labelsJSON)
		ss.Model = model
		if labelsJSON != "" && labelsJSON != "{}" {
			_ = json.Unmarshal([]byte(labelsJSON), &ss.ExtraLabels)
		}
		result.Sessions = append(result.Sessions, ss)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}

	// sort: StartedAt 倒序。totals 行 nil 排最后（场景里 totals 不在 sessions 数组里，
	// 但保险起见 nil-aware）。
	sort.Slice(result.Sessions, func(i, j int) bool {
		a, b := result.Sessions[i].StartedAt, result.Sessions[j].StartedAt
		if a == nil && b == nil {
			return false
		}
		if a == nil {
			return false
		}
		if b == nil {
			return true
		}
		return a.After(*b)
	})
	result.Totals = sumSessions(result.Sessions)
	result.Timings.DetailMs = time.Since(tDetail).Milliseconds()

	// 桶聚合：q.Buckets != nil 时启用；显式区间（Since/Until/BucketKind 任一非零）也启用
	// —— web 层不再走 Buckets 路径。ErrNoDatabase 整体 return error,其它错误仅 warning。
	//
	// **SkipBuckets 优先于所有启用条件**：调用方明说"不要桶"，就不跑 ——
	// 桶聚合是这个包里最贵的一段，跑了再扔是纯浪费。
	tBuckets := time.Now()
	if !q.SkipBuckets && (q.Buckets != nil || !q.Since.IsZero() || !q.Until.IsZero() || q.BucketKind != "") {
		kind := q.BucketKind
		if kind == "" {
			kind = "day"
			if q.Buckets != nil && *q.Buckets == 1 {
				kind = "hour"
			}
		}
		sinceMs := since.UnixMilli()
		// Until 零值 → untilMs = 0 = 无上界（桶骨架长到今天，SQL 不拼上界条件）。
		var untilMs int64
		if !until.IsZero() {
			untilMs = until.UnixMilli()
		}
		rows2, err := QueryBucketSummaryRange(dbPath, kind, sinceMs, untilMs, q.Clock, q.Filter())
		if err != nil {
			if errors.Is(err, ErrNoDatabase) {
				// 与 detail 一致：db 缺失整 func return error(caller 显示 stderr + exit 1)
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "warning: bucket summary unavailable: %v\n", err)
		} else {
			result.BucketRows = rows2
			if len(rows2) > 0 {
				totals := sumBuckets(rows2)
				result.BucketTotals = &totals
			}
		}
	}
	result.Timings.BucketsMs = time.Since(tBuckets).Milliseconds()

	return result, nil
}

// tokenAggregateColumns 是四类词元的聚合表达式（明细查询与占比查询共用）。
//
// **两处必须逐字一致** —— 抽成常量就是为了杜绝"改了一处忘了另一处"
// （口径分叉的后果：CLI 的明细表与网页的占比分解报出不同的词元）。
const tokenAggregateColumns = `    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'input'          THEN m.value END), 0) AS INTEGER) AS input_tokens,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'output'         THEN m.value END), 0) AS INTEGER) AS output_tokens,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'cacheCreation' THEN m.value END), 0) AS INTEGER) AS cache_create,
    CAST(COALESCE(SUM(CASE WHEN m.name = 'claude_code.token.usage' AND JSON_EXTRACT(m.labels, '$.type') = 'cacheRead'     THEN m.value END), 0) AS INTEGER) AS cache_read`

// 占比维度名（QueryDimensionShares 的返回值 key）。
const (
	DimProject  = "project"
	DimModel    = "model"
	DimProvider = "provider"
)

// QueryDimensionShares 一次查询返回多个维度的占比聚合行。
//
// **与"逐个维度单独查询"逐字等价**：每个维度的 GROUP BY、聚合表达式、筛选
// 条件都取自现有单独查询的构造器 —— 只是拼在一条 UNION ALL 里：扫库一次，
// 聚合 N 次（而不是扫库 N 次）。
//
// 各维度的分组口径（**与现状一字不差**，改这里之前先看 buildSessionStatsSQL）：
//
//   - project：按 `s.cwd`（**完整路径**）分组；展示名是路径末段（projectName）
//   - model：按 `s.model` 分组；展示名 `COALESCE(s.model, 空串)`
//   - provider：按 `s.provider` 分组；展示名 `COALESCE(s.provider, 空串)`
//     —— **不带 labels 兜底**（与现有 byProvider 查询一致：只有 session 粒度
//     的明细才会用 labels 里的 ccl.provider 兜底）
//
// 返回值：map[维度名][]SessionStats（每个维度的行按维度分组键聚合）。
// 维度名在请求里没有的，返回的 map 里就没有那个 key（调用方按需取）。
func QueryDimensionShares(dbPath string, q Query, dims []string) (map[string][]SessionStats, error) {
	if len(dims) == 0 {
		return map[string][]SessionStats{}, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNoDatabase, dbPath)
		}
		return nil, fmt.Errorf("读 db 失败: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	since, until := q.window()
	sqlStr, args := buildDimensionSharesSQL(dims, q, since, until)
	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, fmt.Errorf("查询失败: %w", err)
	}
	defer rows.Close()

	out := map[string][]SessionStats{}
	for rows.Next() {
		var dim, key string
		var ss SessionStats
		if err := rows.Scan(&dim, &key,
			&ss.InputTokens, &ss.OutputTokens, &ss.CacheCreate, &ss.CacheRead); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		switch dim {
		case DimProject:
			ss.Project = projectName(key)
		case DimModel:
			ss.Model = key
		case DimProvider:
			ss.Provider = key
		}
		out[dim] = append(out[dim], ss)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}
	return out, nil
}

// buildDimensionSharesSQL 按维度拼 UNION ALL 查询，返回 (sql, args)。
//
// 每段独立带 where 与自己的参数（过滤必须发生在聚合**之前** —— 放在外层
// 过滤会让 totals ≠ Σ rows）。
func buildDimensionSharesSQL(dims []string, q Query, since, until time.Time) (string, []any) {
	var parts []string
	var args []any
	for _, dim := range dims {
		groupExpr, keyExpr := dimensionGroupExpr(dim)
		if groupExpr == "" {
			continue // 未知维度：跳过（调用方只传三个已知值）
		}
		segArgs := []any{since.UnixMilli()}
		where := "WHERE m.captured_at >= ?" + filterClause(q.Filter(), &segArgs)
		if !until.IsZero() {
			where += " AND m.captured_at < ?"
			segArgs = append(segArgs, until.UnixMilli())
		}
		parts = append(parts, fmt.Sprintf(`
SELECT '%s' AS dim, %s AS k,
%s
FROM sessions s
LEFT JOIN metrics m ON m.session_id = s.id
%s
GROUP BY %s
`, dim, keyExpr, tokenAggregateColumns, where, groupExpr))
		args = append(args, segArgs...)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return strings.Join(parts, "\nUNION ALL\n"), args
}

// dimensionGroupExpr 返回维度的 (分组表达式, 取值表达式)。
//
// **分组表达式与现有单独查询逐字一致**：
//   - project：GROUP BY s.cwd（完整路径），取值也是 s.cwd
//   - model：GROUP BY s.model，取值 COALESCE(s.model, 空串)
//   - provider：GROUP BY s.provider，取值 COALESCE(s.provider, 空串)
//
// 分组用裸列、取值用 COALESCE —— 与 buildSessionStatsSQL 相同（NULL 归到空串
// 那一组，但展示名不是 "NULL"）。
func dimensionGroupExpr(dim string) (groupExpr, keyExpr string) {
	switch dim {
	case DimProject:
		return "s.cwd", "s.cwd"
	case DimModel:
		return "s.model", "COALESCE(s.model, '')"
	case DimProvider:
		return "s.provider", "COALESCE(s.provider, '')"
	}
	return "", ""
}

// window 推导查询窗口：显式 Since / Until 优先，其余沿用 QueryStats 的规则。
func (q Query) window() (since, until time.Time) {
	switch {
	case !q.Since.IsZero():
		since = q.Since
	case q.Buckets != nil:
		since = oldestBucketStart(q.now(), *q.Buckets)
	default:
		since = q.now().AddDate(0, 0, -7)
	}
	return since, q.Until
}

// buildSessionStatsSQL 按 group 维度动态拼 SQL，返回 (sql, args)。
//
// 关键 metric name（Claude Code v2.1.x 实测）：
//
//	claude_code.token.usage       labels.type ∈ {input, output, cacheRead, cacheCreation}
//
// 其它 name 在聚合里被忽略（不算词元）。
//
// **不统计 cost**：用的都是第三方模型，Claude Code 报的 cost 折算不准
// （drop-cost-rename-token §D1）—— 不准的数字比没有数字更误导。
//
// SQLite 用 CAST(... AS INTEGER) 把词元 SUM 转 int64。
//
// 过滤全部在 **SQL 层**（web-usage-stats-ui §D8）：project / model / provider
// 三个子串过滤都进 WHERE，保证 totals == Σ rows（事后过滤聚合行做不到这点）。
//
// provider / cwd 列来自 ccl 启动时写进 OTEL_RESOURCE_ATTRIBUTES 的 launch 上下文
// （internal/launchctx）；没走 ccl 启动的会话这两列为空。
func buildSessionStatsSQL(groupBy string, q Query, since, until time.Time) (string, []any) {
	var groupExpr, groupClause string
	args := []any{since.UnixMilli()}

	switch groupBy {
	case "project":
		groupExpr = "s.cwd"
		groupClause = "GROUP BY s.cwd"
	case "provider":
		groupExpr = "COALESCE(s.provider, '')"
		groupClause = "GROUP BY s.provider"
	case "model":
		groupExpr = "COALESCE(s.model, '')"
		groupClause = "GROUP BY s.model"
	case "project+provider":
		// 单列表达式（不能是逗号分隔的两列——那会让 SELECT 多出一列，
		// 与 Scan 的列数对不上）。
		groupExpr = "COALESCE(s.cwd, '') || ' × ' || COALESCE(s.provider, '')"
		groupClause = "GROUP BY s.cwd, s.provider"
	default: // "session"
		groupExpr = "s.id"
		groupClause = "GROUP BY s.id"
	}

	// 窗口过滤按**消费时刻**（design Decision 4）：session 行只累加 captured_at
	// 落在窗口内的 metric；窗口外没有活动的 session 不会出现
	// （LEFT JOIN 退化为 INNER JOIN 语义）。session 元信息（MIN(s.started_at) /
	// model / cwd）不变——STARTED 列仍显示真实 session 起始（可能早于窗口）。
	where := "WHERE m.captured_at >= ?"
	// **筛选条件走共用的 filterClause** —— 明细与桶视图必须同一套语义
	// （否则表格筛了、趋势图没筛）。
	where += filterClause(q.Filter(), &args)
	// until 零值 = 无上界 → SQL 一个字不变（CLI 路径逐字不变）；非零才拼上界。
	// 参数顺序：since → filter → until，与 ? 出现顺序一致。
	if !until.IsZero() {
		where += " AND m.captured_at < ?"
		args = append(args, until.UnixMilli())
	}

	sql := fmt.Sprintf(`
SELECT
    %s AS session_id,
    MIN(s.started_at) AS started_at,
    COALESCE(s.provider, '') AS provider,
    s.cwd AS cwd,
    COALESCE(s.model, '') AS model,
%s,
    COALESCE(
        (SELECT m2.labels FROM metrics m2
         WHERE m2.session_id = %s
           AND m2.name = 'claude_code.token.usage'
         ORDER BY m2.captured_at DESC LIMIT 1),
        '{}'
    ) AS labels
FROM sessions s
LEFT JOIN metrics m ON m.session_id = s.id
%s
%s
`, groupExpr, tokenAggregateColumns, sessionIDColumnForLabels(groupBy), where, groupClause)

	return sql, args
}

// sessionIDColumnForLabels 返回子查询里 session_id 应等于的列。
// 仅当 group 是 session 时用 s.id，其它用空串（子查询无意义，返回 '{}'）。
func sessionIDColumnForLabels(groupBy string) string {
	if groupBy == "session" {
		return "s.id"
	}
	return "''"
}

// projectName 从 cwd 提取项目名（basename）。空 cwd → ""。
func projectName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return filepath.Base(cwd)
}

// providerName 优先 sessions.provider；为空则从最近一帧 metric labels 推断。
//
// labels 里的兜底 key 是 `ccl.provider`——ccl 启动时写进
// OTEL_RESOURCE_ATTRIBUTES 的 launch 上下文会作为 resource attributes 随
// payload 送回，而 resource attrs 会自动合进 metric 的 labels。
// 注意这是**历史数据的兜底**：新写入的 session 行里 provider 列已有真值，
// sessions.provider 优先。
func providerName(sessProvider, labelsJSON string) string {
	if sessProvider != "" {
		return sessProvider
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(labelsJSON), &labels); err != nil {
		return ""
	}
	if v := labels["ccl.provider"]; v != "" {
		return v
	}
	return labels["provider"]
}

// sumSessions 把所有 SessionStats 按字段求和。
func sumSessions(ss []SessionStats) SessionStats {
	var total SessionStats
	total.SessionID = "TOTAL"
	for _, s := range ss {
		total.InputTokens += s.InputTokens
		total.OutputTokens += s.OutputTokens
		total.CacheCreate += s.CacheCreate
		total.CacheRead += s.CacheRead
	}
	return total
}

// sumBuckets 把所有 BucketRow 按数值字段求和（Label/BucketISO/BucketUnixMs/IsCurrent 留零值）。
//
// 用于 result.BucketTotals(JSON 字段 bucket_totals);TOTAL 行的 label / time 字段无单一
// bucket 标识,序列化时这些字段空,只填数值聚合。
func sumBuckets(rows []BucketRow) BucketRow {
	var total BucketRow
	for _, b := range rows {
		total.Sessions += b.Sessions
		total.InputTokens += b.InputTokens
		total.OutputTokens += b.OutputTokens
		total.CacheCreate += b.CacheCreate
		total.CacheRead += b.CacheRead
	}
	return total
}
