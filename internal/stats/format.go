package stats

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
)

// FormatTable 把 Result 渲染成文本表格（人类可读）。
//
// 列选择根据 GroupBy 调整（**CACHE_PCT 一律在末尾**）：
//   - "session"     → STARTED | PROJECT | PROVIDER | MODEL | IN | OUT | CACHE_CRE | CACHE_READ | CACHE_PCT
//   - "project"     → PROJECT | IN | OUT | CACHE_CRE | CACHE_READ | CACHE_PCT
//   - "provider"    → PROVIDER | IN | OUT | CACHE_CRE | CACHE_READ | CACHE_PCT
//   - "model"       → MODEL | IN | OUT | CACHE_CRE | CACHE_READ | CACHE_PCT
//   - "project+provider" → PROJECT | PROVIDER | IN | OUT | CACHE_CRE | CACHE_READ | CACHE_PCT
//
// **没有 COST 列**：用的都是第三方模型，报的 cost 折算不准（drop-cost-rename-token §D1）。
//
// 末尾追加总计行（TOTAL）。
func FormatTable(w io.Writer, r *Result) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	defer tw.Flush()

	switch r.GroupBy {
	case "model":
		writeTable(tw, []string{"MODEL", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"},
			func(s SessionStats) []string {
				return []string{
					s.Model,
					fmt.Sprintf("%d", s.InputTokens),
					fmt.Sprintf("%d", s.OutputTokens),
					fmt.Sprintf("%d", s.CacheCreate),
					fmt.Sprintf("%d", s.CacheRead),
					humanizeRatio(s.CacheRatio()),
				}
			}, r.Sessions, r.Totals)
	case "project":
		writeTable(tw, []string{"PROJECT", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"},
			func(s SessionStats) []string {
				return []string{
					s.Project,
					fmt.Sprintf("%d", s.InputTokens),
					fmt.Sprintf("%d", s.OutputTokens),
					fmt.Sprintf("%d", s.CacheCreate),
					fmt.Sprintf("%d", s.CacheRead),
					humanizeRatio(s.CacheRatio()),
				}
			}, r.Sessions, r.Totals)
	case "provider":
		writeTable(tw, []string{"PROVIDER", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"},
			func(s SessionStats) []string {
				return []string{
					s.Provider,
					fmt.Sprintf("%d", s.InputTokens),
					fmt.Sprintf("%d", s.OutputTokens),
					fmt.Sprintf("%d", s.CacheCreate),
					fmt.Sprintf("%d", s.CacheRead),
					humanizeRatio(s.CacheRatio()),
				}
			}, r.Sessions, r.Totals)
	case "project+provider":
		writeTable(tw, []string{"PROJECT", "PROVIDER", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"},
			func(s SessionStats) []string {
				return []string{
					s.Project,
					s.Provider,
					fmt.Sprintf("%d", s.InputTokens),
					fmt.Sprintf("%d", s.OutputTokens),
					fmt.Sprintf("%d", s.CacheCreate),
					fmt.Sprintf("%d", s.CacheRead),
					humanizeRatio(s.CacheRatio()),
				}
			}, r.Sessions, r.Totals)
	default: // "session"
		writeTable(tw, []string{"STARTED", "PROJECT", "PROVIDER", "MODEL", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"},
			func(s SessionStats) []string {
				// TOTAL 行的 StartedAt 是 nil（sumSessions 不设），首列留空；
				// 真实 session 行 nil 也按空处理（防御性）。
				started := ""
				if s.StartedAt != nil {
					started = s.StartedAt.Format("2006-01-02 15:04")
				}
				return []string{
					started,
					s.Project,
					s.Provider,
					s.Model,
					fmt.Sprintf("%d", s.InputTokens),
					fmt.Sprintf("%d", s.OutputTokens),
					fmt.Sprintf("%d", s.CacheCreate),
					fmt.Sprintf("%d", s.CacheRead),
					humanizeRatio(s.CacheRatio()),
				}
			}, r.Sessions, r.Totals)
	}
}

func writeTable(w *tabwriter.Writer, headers []string,
	row func(SessionStats) []string,
	sessions []SessionStats, totals SessionStats,
) {
	for i, h := range headers {
		if i > 0 {
			fmt.Fprint(w, "\t")
		}
		fmt.Fprint(w, h)
	}
	fmt.Fprintln(w)

	for _, s := range sessions {
		cells := row(s)
		for i, c := range cells {
			if i > 0 {
				fmt.Fprint(w, "\t")
			}
			fmt.Fprint(w, c)
		}
		fmt.Fprintln(w)
	}

	// 总计行
	if len(sessions) > 0 {
		cells := row(totals)
		for i, c := range cells {
			if i > 0 {
				fmt.Fprint(w, "\t")
			}
			fmt.Fprint(w, c)
		}
		fmt.Fprintln(w)
	}
}

// jsonSession 是 --json 输出里 session 行的形状：在 SessionStats 的字段之外
// 多带一个缓存占比。
//
// **为什么用嵌入包装、而不是给 SessionStats 加字段**：SessionStats 上已经有
// CacheRatio() 方法（同名不能共存），而给内部模型加一个只在输出边界才用的
// 派生列，会让"这个结构到底是查询结果还是输出文档"变得含糊。
// 嵌入包装只在**输出**这一层加这一项：SessionStats 的字段由嵌入自动平铺
// （以后 SessionStats 加字段，这里自动跟上，不会漏）。
type jsonSession struct {
	SessionStats
	// CacheRatio 是缓存占比（0~1）；**nil 表示总量为零、比例无定义** ——
	// 区别于 0（测到了，比例正好是 0）。JSON 里就是 null。
	CacheRatio *float64 `json:"cache_ratio"`
}

// jsonBucketRow 是 --json 输出里桶行的形状：与 jsonSession 同理。
type jsonBucketRow struct {
	BucketRow
	CacheRatio *float64 `json:"cache_ratio"`
}

// RatioPtr 把 (比例, 是否无定义) 转成 *float64：nil = 无定义。
//
// **为什么是指针而不是 0**：0 说的是"测到了，比例正好是 0"，nil 说的是"这一格
// 没有数据"。两者在界面上要显示成不同的东西（「0.0%」与「—」），所以数据层
// 也得能区分 —— 而**字段仍然在**（不是省略），前端照样直接读。
//
// web 层也用它（internal/web 的 /api/stats 响应），保证两个出口对"无定义"的
// 表示**完全一致**。
func RatioPtr(ratio float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return &ratio
}

// FormatJSON 把 Result 渲染成 JSON 字符串（含缩进）。
//
// jq 友好：sessions 数组每个元素包含完整字段；totals 是聚合行。
//
// **每行多带一个 cache_ratio**（0~1；总量为零时是 null）—— JSON 的消费者
// 不必自己拿四个计数字段做除法。桶行同理。
func FormatJSON(r *Result) (string, error) {
	sessions := make([]jsonSession, 0, len(r.Sessions))
	for _, s := range r.Sessions {
		ratio, ok := s.CacheRatio()
		sessions = append(sessions, jsonSession{SessionStats: s, CacheRatio: RatioPtr(ratio, ok)})
	}
	totalsRatio, totalsOK := r.Totals.CacheRatio()
	totals := jsonSession{SessionStats: r.Totals, CacheRatio: RatioPtr(totalsRatio, totalsOK)}

	var bucketRows []jsonBucketRow
	if r.BucketRows != nil {
		bucketRows = make([]jsonBucketRow, 0, len(r.BucketRows))
		for _, b := range r.BucketRows {
			ratio, ok := b.CacheRatio()
			bucketRows = append(bucketRows, jsonBucketRow{BucketRow: b, CacheRatio: RatioPtr(ratio, ok)})
		}
	}
	var bucketTotals *jsonBucketRow
	if r.BucketTotals != nil {
		ratio, ok := r.BucketTotals.CacheRatio()
		bucketTotals = &jsonBucketRow{BucketRow: *r.BucketTotals, CacheRatio: RatioPtr(ratio, ok)}
	}

	// **嵌入 *Result**：Result 的字段（since / group_by / …）自动平铺；
	// 外层显式声明的 sessions / totals / bucket_rows 遮蔽掉嵌入的同名项。
	// 这样以后 Result 加字段，JSON 自动跟上 —— 不用在这里复制一份字段清单
	// （复制清单是"漏一个字段"的经典来源）。
	out := struct {
		*Result
		Sessions     []jsonSession   `json:"sessions"`
		Totals       jsonSession     `json:"totals"`
		BucketRows   []jsonBucketRow `json:"bucket_rows,omitempty"`
		BucketTotals *jsonBucketRow  `json:"bucket_totals,omitempty"`
	}{
		Result:       r,
		Sessions:     sessions,
		Totals:       totals,
		BucketRows:   bucketRows,
		BucketTotals: bucketTotals,
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// humanizeTokens 决策（stats-time-buckets design §D7）：
//   - 0 → "0"
//   - 1..999 → 原样整数
//   - 1K..999_499 → trimK(n/1000) + "K"（999_499 以下,trimK round 后不会进位到 "1000"）
//   - 999_500..999_999 → 切到 M,用 %.2f
//   - 1M..999_499_999 → trimK(n/1M) + "M"
//   - 999_500_000..999_999_999 → 切到 B,用 %.2f
//   - ≥ 1B → trimK(n/1B) + "B"
//
// trimK 是"3 位总位数"格式化器:
//
//	0<v<10   → %.2f(整数 1 位 + 小数 2 位,如 "1.23")
//	10≤v<100 → %.1f(整数 2 位 + 小数 1 位,如 "12.3")
//	100≤v<1k → %.0f(整数 3 位,如 "123")
//
// 边界保护：避免 trimK 的 %.0f 把 999.5 round 到 "1000K" 这种不合理单位。
// 提前在 abs 层判断 ≥ 999_500,切档并用 %.2f 显式两位小数。
func humanizeTokens(n int64) string {
	if n == 0 {
		return "0"
	}
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	abs := float64(n)
	switch {
	case abs < 999_500:
		return trimK(abs/1000) + "K"
	case abs < 1_000_000:
		return fmt.Sprintf("%.2fM", abs/1_000_000)
	case abs < 999_500_000:
		return trimK(abs/1_000_000) + "M"
	case abs < 1_000_000_000:
		return fmt.Sprintf("%.2fB", abs/1_000_000_000)
	default:
		return trimK(abs/1_000_000_000) + "B"
	}
}

// humanizeRatio 把缓存占比渲染成一位小数的百分比（"97.2%"）。
//
// **ok 为 false（总量为零）时返回 "-"**：ASCII 占位符 —— 终端表格要对齐，
// 而且终端输出整体是 ASCII 的（表头是 CACHE_CRE / TOKENS）。
// 语义是"这一格没有数据"，不是"占比是 0"：后者会让人以为测到了、值正好是 0。
//
// **精度必须与网页侧一致**（那边用 fmtPct，也是一位小数）：一个 "97%" 一个
// "97.2%" 会被当成两个不同的数。
func humanizeRatio(ratio float64, ok bool) string {
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", ratio*100)
}

func trimK(v float64) string {
	switch {
	case v < 10:
		return fmt.Sprintf("%.2f", v)
	case v < 100:
		return fmt.Sprintf("%.1f", v)
	default: // v < 1000
		return fmt.Sprintf("%.0f", v)
	}
}

// FormatBucketTable 渲染桶聚合表(决策 stats-time-buckets §1.4):
//
//   - 表头:BUCKET | SESSIONS | IN | OUT | CACHE_CRE | CACHE_READ | TOKENS | CACHE_PCT
//   - hourly 模式(任一行 IsCurrent=true)→ 表头下追加注 "(* = 当前小时,数据仍在累计)"
//   - 数据行:Label / 数值字段(IN/OUT/CACHE/CRE/READ humanize) /
//     TOKENS 列 = humanize(IN+OUT+CACHE_CRE+CACHE_READ)
//   - CACHE_PCT 列 = 该行缓存词元占总词元的比例(一位小数;总量为零时是 "-")
//   - TOTAL 行:Label="TOTAL",数值字段 humanize,TOKENS 列同样 humanize 总和
//     （列名 TOKENS 与汇总行的标签 TOTAL 是两回事：前者是这一行的合计，
//     后者是所有行的合计 —— 同名会让人分不清）
//
// **没有 COST_USD 列**：用的都是第三方模型，报的 cost 折算不准（drop-cost-rename-token §D1）。
//   - 零值桶天然 humanize 成 "0",不再需要 · / ─ / 柱占位
//
// rows 为 nil/空时只打表头(便于调用方处理空数据情形)。
func FormatBucketTable(w io.Writer, rows []BucketRow, totals *BucketRow) {
	// padding=1:与 base spec 列宽紧的目标一致;无柱后列宽由 humanizeTokens 自然限定(最长 "12.3K" 5 字符)
	tw := tabwriter.NewWriter(w, 0, 0, 1, ' ', 0)
	// defer 先 Flush tabwriter,再输出 hourly note —— note 走 tabwriter 之外
	// 是 footnote 风格(更符合 spec 措辞 "header note")。hourly partial 标记得以保留:
	// spec 把 * 与柱的 ⏳ 分成两层抽象,* 负责标识"当前小时、还在累计",与柱无关。
	defer func() {
		tw.Flush()
		for _, r := range rows {
			if r.IsCurrent {
				fmt.Fprintln(w, "(* = 当前小时,数据仍在累计)")
				return
			}
		}
	}()

	fmt.Fprintln(tw, "BUCKET\tSESSIONS\tIN\tOUT\tCACHE_CRE\tCACHE_READ\tTOKENS\tCACHE_PCT")

	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Label,
			r.Sessions,
			humanizeTokens(r.InputTokens),
			humanizeTokens(r.OutputTokens),
			humanizeTokens(r.CacheCreate),
			humanizeTokens(r.CacheRead),
			humanizeTokens(r.TotalTokens()),
			humanizeRatio(r.CacheRatio()),
		)
	}

	if totals != nil {
		fmt.Fprintf(tw, "TOTAL\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			totals.Sessions,
			humanizeTokens(totals.InputTokens),
			humanizeTokens(totals.OutputTokens),
			humanizeTokens(totals.CacheCreate),
			humanizeTokens(totals.CacheRead),
			humanizeTokens(totals.TotalTokens()),
			humanizeRatio(totals.CacheRatio()),
		)
	}
}
