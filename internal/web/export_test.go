package web

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// 导出的抓取与解析
// ---------------------------------------------------------------------------

// exportResult 是一次导出的结果。
type exportResult struct {
	header []string   // 表头行
	rows   [][]string // 数据行
	hdr    http.Header
}

// exportCSV 取一次导出接口并解析成表头 + 数据行。
//
// 顺带断言 **BOM 在**（Excel 认 UTF-8 靠它）与 **Content-Type 是 CSV**。
func exportCSV(t *testing.T, client *http.Client, url string) exportResult {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: want 200, got %d: %s", url, resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("Content-Type 应为 text/csv; charset=utf-8, got %q", ct)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 3 || string(raw[:3]) != "\xEF\xBB\xBF" {
		t.Fatalf("CSV 应以 UTF-8 BOM 开头, got %q", raw)
	}
	r := csv.NewReader(strings.NewReader(string(raw[3:])))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("CSV 解析失败: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("CSV 连表头都没有")
	}
	return exportResult{header: records[0], rows: records[1:], hdr: resp.Header}
}

// ---------------------------------------------------------------------------
// 表头与基本形态
// ---------------------------------------------------------------------------

// TestExport_SessionHeader 断言按会话导出的表头是中文、列数固定。
func TestExport_SessionHeader(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	want := []string{"开始时间", "会话ID", "项目", "提供商", "模型",
		"输入", "输出", "缓存写入", "缓存读取", "总词元", "缓存占比"}
	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	if len(got.header) != len(want) {
		t.Fatalf("表头列数应 %d, got %d (%v)", len(want), len(got.header), got.header)
	}
	for i := range want {
		if got.header[i] != want[i] {
			t.Fatalf("表头第 %d 列应为 %q, got %q", i, want[i], got.header[i])
		}
	}
	for i, row := range got.rows {
		if len(row) != len(want) {
			t.Fatalf("第 %d 行列数应 %d, got %d (%v)", i, len(want), len(row), row)
		}
	}
}

// TestExport_BucketHeader 断言按桶导出的表头是中文、列数固定。
func TestExport_BucketHeader(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	want := []string{"时间", "会话数", "输入", "输出", "缓存写入", "缓存读取", "总词元", "缓存占比"}
	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")
	if len(got.header) != len(want) {
		t.Fatalf("表头列数应 %d, got %d (%v)", len(want), len(got.header), got.header)
	}
	for i := range want {
		if got.header[i] != want[i] {
			t.Fatalf("表头第 %d 列应为 %q, got %q", i, want[i], got.header[i])
		}
	}
}

// TestExport_SessionCarriesSessionID 断言按会话导出的每行都带会话 ID。
func TestExport_SessionCarriesSessionID(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	ids := map[string]bool{}
	for _, row := range got.rows {
		if row[1] == "" {
			t.Fatalf("会话行缺会话 ID: %v", row)
		}
		ids[row[1]] = true
	}
	// makeTestDB 造了 s1..s4 四条会话
	for _, id := range []string{"s1", "s2", "s3", "s4"} {
		if !ids[id] {
			t.Fatalf("导出的会话里少了 %s（实际有 %v）", id, ids)
		}
	}
}

// ---------------------------------------------------------------------------
// 与屏幕一致（口径的地基）
// ---------------------------------------------------------------------------

// TestExport_BucketParityWithStats 断言**导出的小时桶按天聚合后 == /api/stats 的日桶**。
//
// 导出的粒度比屏幕细（小时 vs 日），所以「逐行相等」不可能成立 —— 真正要保证
// 的是「同一段区间、同一批数据」：把导出的 168 个小时桶按本地日分组求和，
// 必须与屏幕趋势图上的 7 个日桶**逐项相等**（design D3）。
func TestExport_BucketParityWithStats(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	statsData := fetchStats(t, client, ts.URL+"/api/stats?window=7d")
	bucketCSV := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")

	// 行数：跳过空桶后 ≤ 24 × 天数
	maxRows := 24 * len(statsData.Buckets)
	if len(bucketCSV.rows) > maxRows {
		t.Fatalf("导出的桶数 %d 不该超过 24 × %d 天 = %d",
			len(bucketCSV.rows), len(statsData.Buckets), maxRows)
	}

	// 按本地日聚合
	type agg struct {
		sessions, input, output, cacheCreation, cacheRead int64
	}
	byDay := map[string]*agg{}
	for _, row := range bucketCSV.rows {
		day := bucketDay(row[0])
		a := byDay[day]
		if a == nil {
			a = &agg{}
			byDay[day] = a
		}
		a.sessions += mustInt(t, row[1])
		a.input += mustInt(t, row[2])
		a.output += mustInt(t, row[3])
		a.cacheCreation += mustInt(t, row[4])
		a.cacheRead += mustInt(t, row[5])
	}
	// 导出的天数可以比 /api/stats 的日桶少 —— 整天没有用量的日子，
	// 它的桶全是空的 → 跳过（下面逐条核对时会对上）。
	if len(byDay) > len(statsData.Buckets) {
		t.Fatalf("导出的小时桶聚成 %d 天, 比 /api/stats 的 %d 个日桶还多", len(byDay), len(statsData.Buckets))
	}
	for _, b := range statsData.Buckets {
		a, ok := byDay[b.BucketISO]
		if !ok {
			// 这一天整个没有用量 → 导出里没有它是对的（空桶跳过）
			if b.Input != 0 || b.Output != 0 || b.CacheCreation != 0 || b.CacheRead != 0 {
				t.Fatalf("%s 这一天有用量，却没出现在导出里", b.BucketISO)
			}
			continue
		}
		if a.sessions != b.Sessions {
			t.Fatalf("%s 的会话数: 导出聚合 %d ≠ /api/stats %d", b.BucketISO, a.sessions, b.Sessions)
		}
		if a.input != b.Input || a.output != b.Output ||
			a.cacheCreation != b.CacheCreation || a.cacheRead != b.CacheRead {
			t.Fatalf("%s 的词元: 导出聚合 %+v ≠ /api/stats (输入 %d / 输出 %d / 缓存写 %d / 缓存读 %d)",
				b.BucketISO, a, b.Input, b.Output, b.CacheCreation, b.CacheRead)
		}
	}
}

// TestExport_SessionParityWithStats 断言**导出的会话与 /api/stats 的会话逐行相等**。
//
// 会话导出与屏幕是同一批数据、同一份查询 → 这里就是逐行相等。
func TestExport_SessionParityWithStats(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	statsData := fetchStats(t, client, ts.URL+"/api/stats?window=7d")
	sessionCSV := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")

	fromCSV := map[string]int{}
	for _, row := range sessionCSV.rows {
		fromCSV[sessionKey(row[0], row[2], row[3], row[4], row[5], row[6], row[7], row[8], row[10])]++
	}
	fromAPI := map[string]int{}
	for _, s := range statsData.Sessions {
		fromAPI[sessionKey(
			s.StartedAt.Format(time.RFC3339), s.Project, s.Provider, s.Model,
			strconv.FormatInt(s.Input, 10), strconv.FormatInt(s.Output, 10),
			strconv.FormatInt(s.CacheCreation, 10), strconv.FormatInt(s.CacheRead, 10),
			ratioText(s.CacheRatio),
		)]++
	}
	if len(fromCSV) != len(fromAPI) {
		t.Fatalf("导出的会话 %d 条 ≠ /api/stats 的 %d 条", len(fromCSV), len(fromAPI))
	}
	for k, n := range fromAPI {
		if fromCSV[k] != n {
			t.Fatalf("会话行对不上（key=%q）: 导出 %d 条, /api/stats %d 条", k, fromCSV[k], n)
		}
	}
}

// TestExport_ShardedEqualsPerDay 断言**按天分片拼接的结果 == 逐日单独查询的结果**。
//
// 分片是实现手段（一次跨天查询太慢，见 design D2），但它**不能改变任何一行
// 的归属** —— 这条断言就是钉住这一点的。
func TestExport_ShardedEqualsPerDay(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	sharded := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")

	// 逐日单独查（同一条路径）。导出是**倒排**的，所以逐日结果也要按
	// 「天从新到旧」拼，才会与分片后的整体顺序一致。
	var perDay [][]string
	today := time.Now()
	for d := 0; d <= 6; d++ {
		day := today.AddDate(0, 0, -d).Format("2006-01-02")
		got := exportCSV(t, client,
			ts.URL+"/api/stats/export?by=bucket&window=custom&from="+day+"&to="+day)
		perDay = append(perDay, got.rows...)
	}

	if len(sharded.rows) != len(perDay) {
		t.Fatalf("分片 %d 行, 逐日 %d 行", len(sharded.rows), len(perDay))
	}
	for i := range perDay {
		if len(sharded.rows[i]) != len(perDay[i]) {
			t.Fatalf("第 %d 行列数不同: %v vs %v", i, sharded.rows[i], perDay[i])
		}
		for j := range perDay[i] {
			if sharded.rows[i][j] != perDay[i][j] {
				t.Fatalf("第 %d 行第 %d 列: 分片 %q ≠ 逐日 %q", i, j, sharded.rows[i][j], perDay[i][j])
			}
		}
	}
}

// TestExport_SkipsEmptyBuckets 断言**空桶（四类词元全为 0）被跳过**。
//
// 这是一张**用量**表：一行全是 0 没有任何信息量（缓存占比那一列还是空的）。
// 而「会话开始了但没消耗词元」这件事在**按会话导出**里看得到。
func TestExport_SkipsEmptyBuckets(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")
	if len(got.rows) == 0 {
		t.Fatal("7 天窗口一行都没导出 —— 测试数据不对")
	}
	if len(got.rows) > 24*7 {
		t.Fatalf("导出 %d 行，不该超过 24 × 7", len(got.rows))
	}
	for _, row := range got.rows {
		if row[2] == "0" && row[3] == "0" && row[4] == "0" && row[5] == "0" {
			t.Fatalf("空桶不该出现在导出里: %v", row)
		}
	}
}

// TestExport_BucketsAreNewestFirst 断言**时间倒排**（最新的在前）。
//
// 与**按会话导出**的排序约定一致（那边是 started_at 倒序）—— 两个导出
// 文件放在一起看，顺序约定是同一个。
func TestExport_BucketsAreNewestFirst(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")
	if len(got.rows) < 2 {
		t.Skipf("导出的行数太少（%d），排不出顺序", len(got.rows))
	}
	for i := 1; i < len(got.rows); i++ {
		prev, cur := got.rows[i-1][0], got.rows[i][0]
		if prev < cur {
			t.Fatalf("第 %d 行的时间 %q 比下一行 %q 新 —— 应为倒排", i, prev, cur)
		}
	}
}

// TestExport_CustomRangeEqualsPreset 断言**同一段具体日期的两种写法导出同一份文件**。
//
// 前端的导出链接发的是 window=custom + 具体日期（钉死，跨午夜不漂移），
// 而 curl 用户常发 window=7d —— 两者必须等价。
func TestExport_CustomRangeEqualsPreset(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	today := time.Now()
	from := today.AddDate(0, 0, -6).Format("2006-01-02")
	to := today.Format("2006-01-02")

	preset := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=7d")
	custom := exportCSV(t, client, ts.URL+"/api/stats/export?by=bucket&window=custom&from="+from+"&to="+to)
	if len(preset.rows) != len(custom.rows) {
		t.Fatalf("window=7d 出 %d 行, 同区间的 custom 出 %d 行", len(preset.rows), len(custom.rows))
	}
	for i := range preset.rows {
		for j := range preset.rows[i] {
			if preset.rows[i][j] != custom.rows[i][j] {
				t.Fatalf("第 %d 行第 %d 列: window=7d 是 %q, custom 是 %q",
					i, j, preset.rows[i][j], custom.rows[i][j])
			}
		}
	}
}

// ---------------------------------------------------------------------------
// 忽略规则
// ---------------------------------------------------------------------------

// TestExport_IgnoresUnknownZeroSession 断言「模型为空且用量为 0」的会话不导出。
func TestExport_IgnoresUnknownZeroSession(t *testing.T) {
	ts, srv, _ := newTestServerWithDB(t, makeTestDBUnknownZero)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	ids := map[string]bool{}
	for _, row := range got.rows {
		ids[row[1]] = true
	}
	if ids["s5"] {
		t.Fatal("s5（模型为空 + 0 词元）不该被导出")
	}
	if !ids["s1"] {
		t.Fatal("s1（具名 + 有词元）必须被导出")
	}
	if !ids["s6"] {
		t.Fatal("s6（具名 + 0 词元）必须被导出 —— 具名的零词元是真信息")
	}
}

// TestExport_KeepsSessionNamedUnknown 断言**模型真叫「未知」的会话不被误丢**。
//
// 忽略规则判的是**原始 model 值**（空串），不是展示用的「未知」字样 ——
// 按字样杀会误伤一条有名字的记录。
func TestExport_KeepsSessionNamedUnknown(t *testing.T) {
	ts, srv, _ := newTestServerWithDB(t, func(t *testing.T, path string) {
		makeTestDBNamedUnknown(t, path)
	})
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	found := false
	for _, row := range got.rows {
		if row[1] == "named-unknown" {
			found = true
			if row[4] != "未知" {
				t.Fatalf("模型列应显示「未知」, got %q", row[4])
			}
		}
	}
	if !found {
		t.Fatal("模型叫「未知」的会话被误丢了 —— 规则应判原始空值，不是展示字样")
	}
}

// ---------------------------------------------------------------------------
// CSV 细节
// ---------------------------------------------------------------------------

// TestExport_QuotesFieldWithComma 断言含逗号 / 引号的字段被正确转义、且不串行。
func TestExport_QuotesFieldWithComma(t *testing.T) {
	ts, srv, _ := newTestServerWithDB(t, func(t *testing.T, path string) {
		makeTestDBWeirdProject(t, path)
	})
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	if len(got.rows) != 1 {
		t.Fatalf("应只有 1 行, got %d (%v)", len(got.rows), got.rows)
	}
	if got.rows[0][2] != `we,ird"proj` {
		t.Fatalf("项目名应原样还原为 %q, got %q", `we,ird"proj`, got.rows[0][2])
	}
}

// TestCSVField 转义函数的单元测试。
func TestCSVField(t *testing.T) {
	cases := []struct{ in, want string }{
		{"普通", "普通"},
		{"", ""},
		{"a,b", `"a,b"`},
		{`say "hi"`, `"say ""hi"""`},
		{"line1\nline2", "\"line1\nline2\""},
		{"a\rb", "\"a\rb\""},
	}
	for _, c := range cases {
		if got := csvField(c.in); got != c.want {
			t.Fatalf("csvField(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestExport_CacheRatioIsNumber 断言缓存占比写的是**数值**，总量为 0 时**留空**。
func TestExport_CacheRatioIsNumber(t *testing.T) {
	ts, srv, _ := newTestServerWithDB(t, makeTestDBUnknownZero)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	for _, row := range got.rows {
		ratio := row[10]
		total, _ := strconv.ParseInt(row[9], 10, 64)
		if total == 0 {
			if ratio != "" {
				t.Fatalf("总量为 0 的行，缓存占比应留空（比例无定义 ≠ 0）, got %q", ratio)
			}
			continue
		}
		v, err := strconv.ParseFloat(ratio, 64)
		if err != nil {
			t.Fatalf("缓存占比应是数值, got %q (%v)", ratio, err)
		}
		if v < 0 || v > 1 {
			t.Fatalf("缓存占比应在 0~1 之间, got %v", v)
		}
	}
}

// TestExport_NoCostColumn 断言导出里**没有任何金额列**。
func TestExport_NoCostColumn(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	for _, by := range []string{"bucket", "session"} {
		got := exportCSV(t, client, ts.URL+"/api/stats/export?by="+by+"&window=7d")
		for _, h := range got.header {
			if strings.Contains(h, "cost") || strings.Contains(h, "金额") ||
				strings.Contains(h, "费用") || strings.Contains(h, "成本") {
				t.Fatalf("导出里不该有金额列: %q", h)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// 请求契约
// ---------------------------------------------------------------------------

// TestExport_UnknownBy 断言非法 / 缺失的 by → 400。
func TestExport_UnknownBy(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	for _, q := range []string{"?by=hour&window=7d", "?window=7d", "?by=&window=7d"} {
		resp, err := client.Get(ts.URL + "/api/stats/export" + q)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("GET %s: want 400, got %d", q, resp.StatusCode)
		}
		var j map[string]any
		if err := json.Unmarshal(body, &j); err != nil {
			t.Fatalf("400 应返 JSON: %v (%s)", err, body)
		}
		msg, _ := j["error"].(string)
		if !strings.Contains(msg, "bucket") || !strings.Contains(msg, "session") {
			t.Fatalf("400 的报错要说清接受哪两个粒度, got %q", msg)
		}
	}
}

// TestExport_UnknownWindow 断言非法窗口 → 400（与 /api/stats 同规则）。
func TestExport_UnknownWindow(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	resp, err := client.Get(ts.URL + "/api/stats/export?by=session&window=7days")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", resp.StatusCode)
	}
}

// TestExport_Unauthorized 断言未鉴权 → 401。
func TestExport_Unauthorized(t *testing.T) {
	ts, _, _ := newTestServer(t)

	resp, err := http.Get(ts.URL + "/api/stats/export?by=session&window=7d")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}
}

// TestExport_FileNameCarriesRange 断言文件名带着窗口的日历日。
func TestExport_FileNameCarriesRange(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := authedClient(t, ts, srv)

	got := exportCSV(t, client, ts.URL+"/api/stats/export?by=session&window=7d")
	cd := got.hdr.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("Content-Disposition 应是 attachment, got %q", cd)
	}
	if !strings.Contains(cd, "ccl-usage-sessions-") {
		t.Fatalf("文件名应含 ccl-usage-sessions-, got %q", cd)
	}
	// ccl-usage-sessions-YYYYMMDD-YYYYMMDD.csv
	base := cd[strings.Index(cd, "ccl-usage-sessions-"):]
	base = strings.TrimSuffix(strings.Trim(base, `"`), ".csv")
	dates := strings.TrimPrefix(base, "ccl-usage-sessions-")
	parts := strings.Split(dates, "-")
	if len(parts) != 2 || len(parts[0]) != 8 || len(parts[1]) != 8 {
		t.Fatalf("文件名应带两段日期, got %q", cd)
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			t.Fatalf("文件名里的日期应是数字, got %q", p)
		}
	}
}

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

// ratioText 把 /api/stats 的 cache_ratio（*float64）渲染成与 CSV 同样的写法。
func ratioText(r *float64) string {
	if r == nil {
		return ""
	}
	return strconv.FormatFloat(*r, 'f', 6, 64)
}

// bucketDay 把一行小时桶归到它的本地日（"2026-12-04T15:00" → "2026-12-04"）。
func bucketDay(iso string) string {
	if len(iso) >= 10 {
		return iso[:10]
	}
	return iso
}

// mustInt 解析一个 CSV 里的整数列。
func mustInt(t *testing.T, s string) int64 {
	t.Helper()
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatalf("该列应是整数, got %q (%v)", s, err)
	}
	return v
}

// sessionKey 拼一个会话行的比较键（CSV 行与 DTO 行通用）。
func sessionKey(started, project, provider, model string,
	input, output, cacheCreation, cacheRead, ratio string) string {
	return strings.Join([]string{started, project, provider, model,
		input, output, cacheCreation, cacheRead, ratio}, "\x00")
}

// makeTestDBNamedUnknown 造一条**模型就叫「未知」**的会话（0 词元）。
func makeTestDBNamedUnknown(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSchema(t, db)

	now := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
		VALUES ('named-unknown', ?, 'p', '/home/u/proj', '未知')`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
		VALUES ('named-unknown', 'claude_code.session.count', 1, '{}', ?)`, now); err != nil {
		t.Fatal(err)
	}
}

// makeTestDBWeirdProject 造一条**项目名里带逗号和引号**的会话。
func makeTestDBWeirdProject(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSchema(t, db)

	now := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
		VALUES ('weird', ?, 'p', ?, 'M')`, now, `/home/u/we,ird"proj`); err != nil {
		t.Fatal(err)
	}
	labels, _ := json.Marshal(map[string]string{"type": "input", "model": "M"})
	if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
		VALUES ('weird', 'claude_code.token.usage', 10, ?, ?)`, string(labels), now); err != nil {
		t.Fatal(err)
	}
}
