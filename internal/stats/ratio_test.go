package stats

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// round4 把比例四舍五入到 4 位小数。
//
// **为什么比较时要舍入**：浮点除法的结果与字面量不会逐位相等
// （0.972063... vs 0.9720630...），直接 `==` 会让测试随机地红。
// 4 位小数远细于任何有意义的精度差异，却足以躲开尾数噪声。
func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// TestTotalTokensIsSumOfFourCounts 覆盖：总量 = 输入 + 输出 + 缓存读 + 缓存写。
func TestTotalTokensIsSumOfFourCounts(t *testing.T) {
	s := SessionStats{
		InputTokens:  989239,
		OutputTokens: 56044,
		CacheRead:    36383340,
		CacheCreate:  15080,
	}
	want := int64(989239 + 56044 + 36383340 + 15080)
	if got := s.TotalTokens(); got != want {
		t.Fatalf("SessionStats.TotalTokens() = %d, 想要 %d", got, want)
	}

	b := BucketRow{
		InputTokens:  989239,
		OutputTokens: 56044,
		CacheRead:    36383340,
		CacheCreate:  15080,
	}
	if got := b.TotalTokens(); got != want {
		t.Fatalf("BucketRow.TotalTokens() = %d, 想要 %d", got, want)
	}
}

// TestCacheRatioZeroTotalIsUndefined 覆盖：总量为零时比例**无定义**（ok=false），
// 而不是 0 —— 界面上的占位符由这个 ok 决定。
func TestCacheRatioZeroTotalIsUndefined(t *testing.T) {
	s := SessionStats{}
	r, ok := s.CacheRatio()
	if ok {
		t.Fatalf("总量为零时 CacheRatio 的 ok 应为 false，实际 true（比例 %v）", r)
	}
	if r != 0 {
		t.Fatalf("ok=false 时比例值应为 0，实际 %v", r)
	}

	b := BucketRow{}
	if _, ok := b.CacheRatio(); ok {
		t.Fatalf("总量为零时 BucketRow.CacheRatio 的 ok 应为 false")
	}
}

// TestCacheRatioValue 覆盖：比例 = (缓存读 + 缓存写) / 总量。
func TestCacheRatioValue(t *testing.T) {
	cases := []struct {
		name                            string
		in, out, cacheRead, cacheCreate int64
		want                            float64
	}{
		{
			name: "本机实测的今日窗口",
			in:   989239, out: 56044, cacheRead: 36383340, cacheCreate: 0,
			want: 0.972063,
		},
		{
			name: "缓存写非零时分子含它",
			in:   4768883, out: 742635, cacheRead: 197016807, cacheCreate: 15080,
			want: 0.972788,
		},
		{
			name: "没有缓存命中时占比为零",
			in:   1000, out: 200, cacheRead: 0, cacheCreate: 0,
			want: 0,
		},
		{
			name: "全是缓存时占比为一",
			in:   0, out: 0, cacheRead: 500, cacheCreate: 0,
			want: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := SessionStats{
				InputTokens:  c.in,
				OutputTokens: c.out,
				CacheRead:    c.cacheRead,
				CacheCreate:  c.cacheCreate,
			}
			got, ok := s.CacheRatio()
			if !ok {
				t.Fatalf("总量非零时 ok 应为 true")
			}
			if round4(got) != round4(c.want) {
				t.Fatalf("CacheRatio() = %v (舍入 %v), 想要 %v (舍入 %v)",
					got, round4(got), c.want, round4(c.want))
			}
		})
	}
}

// TestCacheRatioSameAcrossStructs 覆盖：SessionStats 与 BucketRow 对**同样的
// 四类数值**给出**同样的比例** —— 两套实现一旦分叉，这条会红。
//
// 为什么这条重要：桶表与明细表是两张不同的表、各自一套格式化代码。它们报出
// 的缓存占比必须一致，否则用户会以为"两个口径不一样"。
func TestCacheRatioSameAcrossStructs(t *testing.T) {
	cases := []struct{ in, out, cacheRead, cacheCreate int64 }{
		{989239, 56044, 36383340, 0},
		{4768883, 742635, 197016807, 15080},
		{0, 0, 0, 0},
		{1, 2, 3, 4},
	}
	for _, c := range cases {
		s := SessionStats{
			InputTokens:  c.in,
			OutputTokens: c.out,
			CacheRead:    c.cacheRead,
			CacheCreate:  c.cacheCreate,
		}
		b := BucketRow{
			InputTokens:  c.in,
			OutputTokens: c.out,
			CacheRead:    c.cacheRead,
			CacheCreate:  c.cacheCreate,
		}
		rs, oks := s.CacheRatio()
		rb, okb := b.CacheRatio()
		if oks != okb {
			t.Fatalf("输入 %+v: SessionStats ok=%v 而 BucketRow ok=%v", c, oks, okb)
		}
		if round4(rs) != round4(rb) {
			t.Fatalf("输入 %+v: SessionStats 比例 %v 而 BucketRow 比例 %v", c, rs, rb)
		}
	}
}

// TestFormatTableCachePctColumn 覆盖：
//   - 明细表加 CACHE_PCT 列，且**在末尾**（既有列顺序一个字不动）
//   - 已知四类数值 → 97.2%
//   - 全零行 → "-"（**不是** 0%）
func TestFormatTableCachePctColumn(t *testing.T) {
	started := time.Date(2026, 12, 8, 14, 11, 0, 0, time.Local)
	res := &Result{
		GroupBy: "provider",
		Sessions: []SessionStats{
			{Provider: "minimax-m3", StartedAt: &started, InputTokens: 989239, OutputTokens: 56044, CacheRead: 36383340},
			{Provider: "empty", StartedAt: &started},
		},
	}
	res.Totals = sumSessions(res.Sessions)

	var sb strings.Builder
	FormatTable(&sb, res)
	out := sb.String()

	// 表头：既有列顺序不动，CACHE_PCT 在末尾
	header := strings.Fields(strings.Split(out, "\n")[0])
	wantHeader := []string{"PROVIDER", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "CACHE_PCT"}
	if len(header) != len(wantHeader) {
		t.Fatalf("表头列数 = %d (%v), 想要 %d (%v)", len(header), header, len(wantHeader), wantHeader)
	}
	for i, want := range wantHeader {
		if header[i] != want {
			t.Fatalf("表头第 %d 列 = %q, 想要 %q（整行 %v）", i, header[i], want, header)
		}
	}

	// 已知数值 → 97.2%
	if got := tableColumn(t, out, "PROVIDER", "CACHE_PCT", "minimax-m3"); got != "97.2%" {
		t.Errorf("有值的行 CACHE_PCT = %q, 想要 %q", got, "97.2%")
	}
	// 全零行 → "-"（占位符，不是 0%）
	if got := tableColumn(t, out, "PROVIDER", "CACHE_PCT", "empty"); got != "-" {
		t.Errorf("全零行 CACHE_PCT = %q, 想要 %q", got, "-")
	}
}

// TestFormatBucketTableCachePctColumn 覆盖：桶表加 CACHE_PCT 列且在末尾。
func TestFormatBucketTableCachePctColumn(t *testing.T) {
	rows := []BucketRow{
		{Label: "09-24", Sessions: 1, InputTokens: 989239, OutputTokens: 56044, CacheRead: 36383340},
		{Label: "09-25", Sessions: 0},
	}
	totals := &BucketRow{Sessions: 1, InputTokens: 989239, OutputTokens: 56044, CacheRead: 36383340}
	var sb strings.Builder
	FormatBucketTable(&sb, rows, totals)
	out := sb.String()

	header := strings.Fields(strings.Split(out, "\n")[0])
	wantHeader := []string{"BUCKET", "SESSIONS", "IN", "OUT", "CACHE_CRE", "CACHE_READ", "TOKENS", "CACHE_PCT"}
	if len(header) != len(wantHeader) {
		t.Fatalf("表头列数 = %d (%v), 想要 %d (%v)", len(header), header, len(wantHeader), wantHeader)
	}
	for i, want := range wantHeader {
		if header[i] != want {
			t.Fatalf("表头第 %d 列 = %q, 想要 %q（整行 %v）", i, header[i], want, header)
		}
	}

	if got := tableColumn(t, out, "BUCKET", "CACHE_PCT", "09-24"); got != "97.2%" {
		t.Errorf("有值的桶 CACHE_PCT = %q, 想要 %q", got, "97.2%")
	}
	if got := tableColumn(t, out, "BUCKET", "CACHE_PCT", "09-25"); got != "-" {
		t.Errorf("全零桶 CACHE_PCT = %q, 想要 %q", got, "-")
	}
}

// TestFormatJSONCarriesCacheRatio 覆盖：--json 的每个 session / totals /
// bucket 行都多带一个 cache_ratio 字段。
//
// **键集做双向断言**：既有字段一个不少、一个不多，只多 cache_ratio ——
// "多报一个字段"与"漏报一个字段"同样要红（单向包含断言抓不住前者）。
func TestFormatJSONCarriesCacheRatio(t *testing.T) {
	started := time.Date(2026, 12, 8, 14, 11, 0, 0, time.Local)
	res := &Result{
		GroupBy: "provider",
		Sessions: []SessionStats{
			{Provider: "minimax-m3", Model: "MiniMax-M3", StartedAt: &started,
				InputTokens: 989239, OutputTokens: 56044, CacheRead: 36383340},
			{Provider: "empty", Model: "MiniMax-M3", StartedAt: &started},
		},
		BucketRows: []BucketRow{
			{Label: "12-08", InputTokens: 989239, OutputTokens: 56044, CacheRead: 36383340},
		},
	}
	res.Totals = sumSessions(res.Sessions)

	s, err := FormatJSON(res)
	if err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, s)
	}

	wantSessionKeys := map[string]bool{
		"session_id": true, "project": true, "provider": true, "model": true,
		"started_at": true, "input_tokens": true, "output_tokens": true,
		"cache_creation_tokens": true, "cache_read_tokens": true, "cache_ratio": true,
	}
	sessions, ok := doc["sessions"].([]any)
	if !ok || len(sessions) != 2 {
		t.Fatalf("sessions 形状不对: %v", doc["sessions"])
	}
	for i, raw := range sessions {
		row, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("sessions[%d] 不是对象", i)
		}
		for k := range wantSessionKeys {
			if _, present := row[k]; !present {
				t.Errorf("sessions[%d] 缺少字段 %q", i, k)
			}
		}
		if len(row) != len(wantSessionKeys) {
			t.Errorf("sessions[%d] 的键数 = %d, 想要 %d（多出来的键: %v）",
				i, len(row), len(wantSessionKeys), extraKeys(row, wantSessionKeys))
		}
	}
	// 有值的行 → 数字；全零行 → null（"无定义"与 0 必须可区分）
	first := sessions[0].(map[string]any)["cache_ratio"]
	if _, isNum := first.(float64); !isNum {
		t.Errorf("有值行的 cache_ratio = %v (%T), 想要数字", first, first)
	}
	second := sessions[1].(map[string]any)["cache_ratio"]
	if second != nil {
		t.Errorf("全零行的 cache_ratio = %v, 想要 null", second)
	}

	// totals 也带
	totals, ok := doc["totals"].(map[string]any)
	if !ok {
		t.Fatalf("totals 形状不对: %v", doc["totals"])
	}
	if _, present := totals["cache_ratio"]; !present {
		t.Errorf("totals 缺少 cache_ratio")
	}

	// bucket 行也带
	bucketRows, ok := doc["bucket_rows"].([]any)
	if !ok || len(bucketRows) != 1 {
		t.Fatalf("bucket_rows 形状不对: %v", doc["bucket_rows"])
	}
	br := bucketRows[0].(map[string]any)
	if _, present := br["cache_ratio"]; !present {
		t.Errorf("bucket_rows[0] 缺少 cache_ratio")
	}
}

// extraKeys 返回 row 里不在 want 里的键 —— 键集断言失败时用它说明多出来什么。
func extraKeys(row map[string]any, want map[string]bool) []string {
	var out []string
	for k := range row {
		if !want[k] {
			out = append(out, k)
		}
	}
	return out
}
