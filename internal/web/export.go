package web

// 用量数据的 CSV 导出（GET /api/stats/export）。
//
// **为什么导出在后端、而不是前端拿现成的 JSON 自己拼**：
// 口径只有一份。前端拼 CSV 用的是它手上那份响应，后端拼 CSV 用的是重新查
// 一遍库 —— 两处只要有一处口径不同（桶的补零规则、缓存占比的无定义、
// model 的空值处理），导出的文件就会和屏幕对不上，而这种不一致在界面上
// 看不出来（design D1）。
//
// 窗口与筛选的解析**与 /api/stats 共用**（parseStatsWindow）—— 见 design D2。

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cc-launcher/internal/stats"
)

// 导出粒度（`by` 参数的值）。
const (
	exportByBucket  = "bucket"
	exportBySession = "session"
)

// exportBucketKind 是**按桶导出**的桶粒度：一律小时。
//
// 与屏幕的趋势图不同（屏幕按窗口给日桶：7 天 = 7 根柱）—— 导出要的是
// **原料**：日粒度把"一天里什么时候在用"压平了（design D1）。
const exportBucketKind = "hour"

// csvBOM 是 UTF-8 字节序标记（Byte Order Mark）。
//
// **Excel 需要它**：Windows 版 Excel 遇到不带 BOM 的 UTF-8 会按本地编码猜
// → 中文表头变乱码。BOM 是让 Excel 正确认出 UTF-8 的最小代价。
const csvBOM = "\xEF\xBB\xBF"

// handleAPIStatsExport 处理 GET /api/stats/export。
//
// 两个粒度：
//   - by=bucket  —— 趋势图的那批时间桶（小时桶 / 日桶）
//   - by=session —— 会话明细，每行一个会话
func (s *Server) handleAPIStatsExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()

	by := q.Get("by")
	if by != exportByBucket && by != exportBySession {
		writeJSONError(w, http.StatusBadRequest,
			"by 必须是 "+exportByBucket+"（时间桶）或 "+exportBySession+"（会话）")
		return
	}

	// 窗口与筛选**与 /api/stats 走同一份解析** —— 导出必须与屏幕同口径。
	sw, err := s.parseStatsWindow(q)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	header, rows, err := s.exportRows(by, sw)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	name := csvFileName(by, sw.since, sw.until)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+"\"")
	_, _ = io.WriteString(w, csvBOM)
	_, _ = io.WriteString(w, csvRow(header))
	for _, row := range rows {
		_, _ = io.WriteString(w, csvRow(row))
	}
}

// exportRows 产出导出的表头与数据行。
func (s *Server) exportRows(by string, sw *statsWindow) ([]string, [][]string, error) {
	switch by {
	case exportByBucket:
		return s.exportBucketRows(sw)
	case exportBySession:
		return s.exportSessionRows(sw)
	}
	return nil, nil, fmt.Errorf("未知导出粒度: %q", by)
}

// exportBucketRows 导**小时桶** —— 有用量的那些小时，**最新的在前**。
//
// **按天分片**（design D2）：小时桶在 stats 包里是「单天」概念（桶的 key 是
// 钟点，一天一个 key 空间 → 不同天的同一钟点会互相覆盖，所以 stats 对
// 「kind=hour + 跨天区间」是直接报错的）—— 逐日取再拼接。
//
// 为什么不用「一次跨天查询」（即改 stats 包让它原生支持跨天）：
//   - 桶归集走 **CASE 表达式**（`WHEN ts>=? AND ts<? THEN key` 逐条比对），
//     复杂度 O(N×M)（N=行数，M=桶数）—— 桶数翻 24 倍，耗时也翻 ~24 倍
//   - 实测（本机真实库，30 天 17669 行 / 90 天 34448 行 metric）：
//     一次 720 桶 = 826ms、一次 2160 桶 = **5.2s**；
//     按天分片（每次 24 桶、只扫当天的行）= **330ms / 908ms**
//   - 而改 stats 包还要连带改桶 key 语义、parity 参考实现与两条断言
//     「跨天小时区间报错」的测试 —— 收益是负的
//
// 分片**不改变任何一行的归属**：每个 metric 行按 captured_at 落到哪个
// (天, 小时) 区间，分不分片都一样（见 export_test.go 里的等价性断言）。
//
// **空桶跳过**（四类词元全为 0 的那个小时不导出）：这是一张**用量**表，
// 一行全是 0 没有任何信息量（缓存占比那一列还是空的）；而「会话开始了但
// 没消耗词元」这件事在**按会话导出**里看得到（具名 model 的零词元会话
// 是保留的）。
//
// **时间倒排**（最新的在前）：与**按会话导出**的排序约定一致（那边是
// started_at 倒序）—— 两个导出文件放在一起看，顺序约定是同一个。
func (s *Server) exportBucketRows(sw *statsWindow) ([]string, [][]string, error) {
	q := sw.query
	header := []string{"时间", "会话数", "输入", "输出", "缓存写入", "缓存读取", "总词元", "缓存占比"}
	out := [][]string{}
	// 「天」按**本地日历日**推进（AddDate）→ 夏令时切换日自然是 23 / 25 小时。
	for day := sw.since; day.Before(sw.until); day = day.AddDate(0, 0, 1) {
		next := day.AddDate(0, 0, 1)
		rows, err := stats.QueryBucketSummaryRange(s.opts.DBPath, exportBucketKind,
			day.UnixMilli(), next.UnixMilli(), q.Clock, q.Filter())
		if err != nil {
			return nil, nil, err
		}
		for _, b := range toAPIBuckets(rows, exportBucketKind) {
			if b.Input == 0 && b.Output == 0 && b.CacheCreation == 0 && b.CacheRead == 0 {
				continue // 空桶：这个小时什么用量都没有 → 不导出
			}
			out = append(out, []string{
				// 行的标识用 bucket_iso（跨天唯一）；label 只是钟点，跨天会重复。
				b.BucketISO,
				strconv.FormatInt(b.Sessions, 10),
				strconv.FormatInt(b.Input, 10),
				strconv.FormatInt(b.Output, 10),
				strconv.FormatInt(b.CacheCreation, 10),
				strconv.FormatInt(b.CacheRead, 10),
				strconv.FormatInt(b.Input+b.Output+b.CacheCreation+b.CacheRead, 10),
				csvRatio(b.CacheRatio),
			})
		}
	}
	// 倒排：最新的在前（分片出来是升序的）。
	// 逐日分片各自是升序，拼接后整体也是升序 → 反转一次即可。
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return header, out, nil
}

// exportSessionRows 导会话明细 —— 每行一个会话。
//
// **忽略"模型未知且用量为 0"的会话**（design D4/D5）：这些会话启动了却没
// 消耗任何词元（model 属性是跟着 token.usage 上报的 —— 没有 token 就永远
// 没有 model），导出去是纯噪音行。
//
// 注意这条规则与占比那套（sharesFrom）**刻意不同**：那边是聚合之后判断的
// （多个空 model 的 session 聚成一个「未知」桶，桶里有量就整体留着），这边
// 是逐行的 —— 一行就是一个 session，丢一行只丢那一行。
func (s *Server) exportSessionRows(sw *statsWindow) ([]string, [][]string, error) {
	q := sw.query
	// 只要明细行：桶聚合是这个包里最贵的一段，跑完扔掉是纯浪费。
	q.SkipBuckets = true
	res, err := stats.QueryStats(s.opts.DBPath, q)
	if err != nil {
		return nil, nil, err
	}

	header := []string{"开始时间", "会话ID", "项目", "提供商", "模型",
		"输入", "输出", "缓存写入", "缓存读取", "总词元", "缓存占比"}
	out := make([][]string, 0, len(res.Sessions))
	for _, r := range res.Sessions {
		if isUnattributedSession(r) {
			continue
		}
		started := ""
		if r.StartedAt != nil {
			started = r.StartedAt.Format(time.RFC3339)
		}
		out = append(out, []string{
			started,
			r.SessionID,
			orUnknown(r.Project),
			orUnknown(r.Provider),
			orUnknown(r.Model),
			strconv.FormatInt(r.InputTokens, 10),
			strconv.FormatInt(r.OutputTokens, 10),
			strconv.FormatInt(r.CacheCreate, 10),
			strconv.FormatInt(r.CacheRead, 10),
			strconv.FormatInt(r.TotalTokens(), 10),
			csvRatio(stats.RatioPtr(r.CacheRatio())),
		})
	}
	return header, out, nil
}

// isUnattributedSession 判断这个会话是不是"归因不出来"的噪音行：
// **模型为空**（原始值）**且四类词元全为 0**。
//
// 判原始值而不是展示用的「未知」：那个字样是 web 层给空值起的名字 ——
// 万一有个模型真叫「未知」，按字样杀会误伤一条有名字的记录（design D4）。
func isUnattributedSession(r stats.SessionStats) bool {
	return strings.TrimSpace(r.Model) == "" && r.TotalTokens() == 0
}

// csvFileName 造导出文件名：ccl-usage-sessions-20261204-20261210.csv
//
// **文件名带区间**：过几天再看这个文件，光看名字就知道是哪段区间 ——
// CSV 里没有窗口信息（不放注释行是为了让 pandas.read_csv 直接读，
// design D8）。
func csvFileName(by string, since, until time.Time) string {
	// 区间是半开的 [since, until) → 最后一天 = until 减 1 纳秒。
	last := until.Add(-time.Nanosecond)
	return fmt.Sprintf("ccl-usage-%ss-%s-%s.csv", by,
		since.Format("20060102"), last.Format("20060102"))
}

// csvRow 把一行字段写成一行 CSV（RFC 4180：字段用逗号分隔、行尾 CRLF）。
func csvRow(fields []string) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = csvField(f)
	}
	return strings.Join(parts, ",") + "\r\n"
}

// csvField 按 RFC 4180 转义一个字段：含逗号 / 双引号 / CR / LF 就加引号，
// 里面的双引号翻倍。
//
// **项目名是路径末段**，"my,project" 这种真实存在 → 不转义就会串列。
func csvField(s string) string {
	if !strings.ContainsAny(s, ",\"\r\n") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// csvRatio 把缓存占比写成数值；**无定义（总量为 0）时留空**。
//
// 写数值不写 "28.9%" —— 占比列要能直接参与计算；留空不写 0 —— 比例无定义
// ≠ 0（与 stats.CacheRatio 的 ok=false、与 /api/stats 的 cache_ratio: null
// 一致，design D6）。
func csvRatio(ratio *float64) string {
	if ratio == nil {
		return ""
	}
	return strconv.FormatFloat(*ratio, 'f', 6, 64)
}
