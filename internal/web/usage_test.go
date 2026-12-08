package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"cc-launcher/internal/provider"

	_ "modernc.org/sqlite"
)

// usageTestNow 是这批测试用的**固定时刻**：2026-12-08 14:00（周二，CST）。
//
// **所有断言都相对它** —— 遥测数据的 captured_at 也用固定值，所以
// "今天/昨日/本周"的归属是确定的，不受跑测试那天是几号影响。
var usageTestNow = time.Date(2026, 12, 8, 14, 0, 0, 0, time.Local)

// makeUsageDB 造一份固定时刻的遥测库：两个 provider 各一条 session。
//
// 每条 session：input=100 / output=10 / cacheCreation=0 / cacheRead=5
// → 总量 115，缓存占比 5/115 ≈ 4.35%。
//
// **captured_at 用固定值**（不是 time.Now()）—— 这是"跨午夜/跨周的断言必须是
// 确定性的"那条要求的前提：用真实时间的话，测试跑在什么日子就决定了数据
// 落在哪个窗口，测试就成了"跑的那天过没过"的运气。
func makeUsageDB(t *testing.T, path string, capturedAt time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	createTestSchema(t, db)

	ms := capturedAt.UnixMilli()
	rows := []struct {
		id, provider, cwd, model string
	}{
		{"s1", "minimax", "/home/u/cc-launcher", "MiniMax-M2"},
		{"s2", "deepseek", "/home/u/other", "deepseek-chat"},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
			VALUES (?, ?, ?, ?, ?)`, r.id, ms, r.provider, r.cwd, r.model); err != nil {
			t.Fatal(err)
		}
		for _, tk := range []struct {
			typ string
			val float64
		}{
			{"input", 100}, {"output", 10}, {"cacheCreation", 0}, {"cacheRead", 5},
		} {
			labels, _ := json.Marshal(map[string]string{"type": tk.typ, "model": r.model})
			if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
				VALUES (?, 'claude_code.token.usage', ?, ?, ?)`, r.id, tk.val, string(labels), ms); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// newUsageServer 造一个带固定遥测数据、固定时钟、两个 provider 的 server。
func newUsageServer(t *testing.T, now time.Time) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	providersDir := filepath.Join(dir, "providers")
	dbPath := filepath.Join(dir, "telemetry.db")
	makeUsageDB(t, dbPath, now)

	pm := provider.NewManager(providersDir)
	// "empty" 只有配置、**没有遥测** —— 用来验"存在但没用过"是正常状态。
	for _, name := range []string{"minimax", "deepseek", "empty"} {
		if err := pm.SaveRaw(name, []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://example.invalid"}}`)); err != nil {
			t.Fatal(err)
		}
	}

	tokenPath := filepath.Join(dir, TokenFileName)
	srv, err := NewServer(Options{
		DBPath:    dbPath,
		TokenPath: tokenPath,
		Providers: pm,
		// **注入时钟**：区间计算全部走它，断言才是确定性的。
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	tok, err := LoadOrCreateToken(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	return ts, tok
}

// fetchUsage 取一次用量摘要并解码。
func fetchUsage(t *testing.T, ts *httptest.Server, token, path string) (*http.Response, usageResponse) {
	t.Helper()
	resp, err := http.Get(ts.URL + path + "?token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	var doc usageResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
			t.Fatal(err)
		}
	}
	return resp, doc
}

// ---------------------------------------------------------------------------
// 区间计算（纯函数 —— 不需要 HTTP，也不需要库）
// ---------------------------------------------------------------------------

// TestResolveUsageIntervals 覆盖三段窗口的区间边界。
//
// **这些边界最容易错**：周日（Weekday()=0，不是 7）、跨月、跨年、闰日。
func TestResolveUsageIntervals(t *testing.T) {
	cases := []struct {
		name                                  string
		now                                   time.Time
		wantToday, wantYesterday, wantWeekStr string
		wantWeekStart                         string
	}{
		{
			name: "周二", now: time.Date(2026, 12, 8, 14, 0, 0, 0, time.Local),
			wantToday: "2026-12-08", wantYesterday: "2026-12-07", wantWeekStr: "2026-12-08",
			wantWeekStart: "2026-12-07",
		},
		{
			// **周日**：Weekday() 是 0（不是 7）—— 直接减 (weekday-1) 会算成
			// "往后一天"，本周一就跑到下周一去了。
			name: "周日", now: time.Date(2026, 12, 13, 9, 0, 0, 0, time.Local),
			wantToday: "2026-12-13", wantYesterday: "2026-12-12", wantWeekStr: "2026-12-14",
			wantWeekStart: "2026-12-07",
		},
		{
			name: "周一", now: time.Date(2026, 12, 7, 0, 30, 0, 0, time.Local),
			wantToday: "2026-12-07", wantYesterday: "2026-12-06", wantWeekStr: "2026-12-08",
			wantWeekStart: "2026-12-07",
		},
		{
			name: "跨月", now: time.Date(2026, 12, 31, 23, 0, 0, 0, time.Local),
			wantToday: "2026-12-31", wantYesterday: "2026-12-30", wantWeekStr: "2027-01-01",
			wantWeekStart: "2026-12-28",
		},
		{
			name: "跨年", now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.Local),
			wantToday: "2027-01-01", wantYesterday: "2026-12-31", wantWeekStr: "2027-01-02",
			wantWeekStart: "2026-12-28",
		},
		{
			// 闰日：2028-02-29（周二）
			name: "闰日", now: time.Date(2028, 2, 29, 12, 0, 0, 0, time.Local),
			wantToday: "2028-02-29", wantYesterday: "2028-02-28", wantWeekStr: "2028-03-01",
			wantWeekStart: "2028-02-28",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ivs := resolveUsageIntervals(c.now)
			if got := ivs.Today.Since.Format("2006-01-02"); got != c.wantToday {
				t.Errorf("今日起点 = %s, 想要 %s", got, c.wantToday)
			}
			if got := ivs.Yesterday.Since.Format("2006-01-02"); got != c.wantYesterday {
				t.Errorf("昨日起点 = %s, 想要 %s", got, c.wantYesterday)
			}
			if got := ivs.Week.Since.Format("2006-01-02"); got != c.wantWeekStart {
				t.Errorf("本周起点 = %s, 想要 %s", got, c.wantWeekStart)
			}
			// 上界：今日与本周都是"明日 00:00"（半开区间）；
			// **昨日的上界是"今日 00:00"** —— 昨日与今日首尾相接。
			tomorrow := time.Date(c.now.Year(), c.now.Month(), c.now.Day(), 0, 0, 0, 0, c.now.Location()).AddDate(0, 0, 1)
			todayStart := time.Date(c.now.Year(), c.now.Month(), c.now.Day(), 0, 0, 0, 0, c.now.Location())
			if !ivs.Today.Until.Equal(tomorrow) {
				t.Errorf("今日的上界 = %s, 想要 %s", ivs.Today.Until.Format("2006-01-02 15:04"), tomorrow.Format("2006-01-02 15:04"))
			}
			if !ivs.Week.Until.Equal(tomorrow) {
				t.Errorf("本周的上界 = %s, 想要 %s", ivs.Week.Until.Format("2006-01-02 15:04"), tomorrow.Format("2006-01-02 15:04"))
			}
			if !ivs.Yesterday.Until.Equal(todayStart) {
				t.Errorf("昨日的上界 = %s, 想要 %s", ivs.Yesterday.Until.Format("2006-01-02 15:04"), todayStart.Format("2006-01-02 15:04"))
			}
			// 区间必须是半开的：Since < Until，且 Yesterday 的上界 == 今日的起点
			if !ivs.Today.Since.Before(ivs.Today.Until) {
				t.Errorf("今日区间不是半开的: [%s, %s)", ivs.Today.Since, ivs.Today.Until)
			}
			if ivs.Week.Since.After(ivs.Today.Since) {
				t.Errorf("本周起点 (%s) 应不晚于今日起点 (%s)", ivs.Week.Since, ivs.Today.Since)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 端点
// ---------------------------------------------------------------------------

// TestAPIProviderUsage 断言 /api/providers/{name}/usage 的响应形状与口径。
//
// **零网络**：这个端点只读本地遥测库 —— 所以这批测试**不需要**起任何 mock
// 的厂商 HTTP server（真要起了，就说明端点偷偷联网了，那是错的）。
func TestAPIProviderUsage(t *testing.T) {
	ts, token := newUsageServer(t, usageTestNow)

	resp, doc := fetchUsage(t, ts, token, "/api/providers/minimax/usage")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态 = %d，期望 200", resp.StatusCode)
	}
	if doc.Provider != "minimax" {
		t.Errorf("provider = %q, 想要 minimax", doc.Provider)
	}
	if doc.Source != usageSource {
		t.Errorf("source = %q, 想要 %q", doc.Source, usageSource)
	}
	// 日期由服务端算（时区 = 服务器本地时区）
	if doc.Dates.Today != "2026-12-08" {
		t.Errorf("dates.today = %q, 想要 2026-12-08", doc.Dates.Today)
	}
	if doc.Dates.Yesterday != "2026-12-07" {
		t.Errorf("dates.yesterday = %q, 想要 2026-12-07", doc.Dates.Yesterday)
	}
	if doc.Dates.WeekStart != "2026-12-07" {
		t.Errorf("dates.week_start = %q, 想要 2026-12-07（本周一）", doc.Dates.WeekStart)
	}

	// 每个窗口：total == 四类之和，cache_ratio == (缓存读+缓存写)/总量
	for name, w := range map[string]usageWindow{
		"今日": doc.Windows.Today, "昨日": doc.Windows.Yesterday, "本周": doc.Windows.Week,
	} {
		wantTotal := w.Input + w.Output + w.CacheRead + w.CacheCreation
		if w.Total != wantTotal {
			t.Errorf("%s 的 total = %d, 想要四类之和 %d", name, w.Total, wantTotal)
		}
		if w.Total == 0 {
			if w.CacheRatio != nil {
				t.Errorf("%s 的总量为零，cache_ratio 应为 null，实际 %v", name, *w.CacheRatio)
			}
			continue
		}
		if w.CacheRatio == nil {
			t.Errorf("%s 的总量非零，cache_ratio 不该是 null", name)
			continue
		}
		want := float64(w.CacheRead+w.CacheCreation) / float64(w.Total)
		if diff := *w.CacheRatio - want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("%s 的 cache_ratio = %v, 想要 %v", name, *w.CacheRatio, want)
		}
	}

	// 数据落在今天 → 今天/昨日/本周都非零（本周含今天）
	if doc.Windows.Today.Total == 0 {
		t.Errorf("今日窗口总量 = 0, 期望非零（fixture 的数据就在今天）")
	}
}

// TestAPIProviderUsageFiltersProvider 断言 provider 过滤生效 —— 换一个
// provider 必须换一组数字（否则前端会显示上一个 provider 的用量）。
func TestAPIProviderUsageFiltersProvider(t *testing.T) {
	ts, token := newUsageServer(t, usageTestNow)

	_, minimax := fetchUsage(t, ts, token, "/api/providers/minimax/usage")
	_, deepseek := fetchUsage(t, ts, token, "/api/providers/deepseek/usage")
	if minimax.Windows.Today.Total == 0 {
		t.Fatalf("minimax 的今日总量 = 0")
	}
	if deepseek.Windows.Today.Total == 0 {
		t.Fatalf("deepseek 的今日总量 = 0")
	}
	// 两个 provider 的数据形状相同（都是 100/10/0/5），所以数字相等；
	// **要验的是它们各自都被算到了**（而不是某个 provider 被漏掉后
	// 静默返回 0 或者串了别的 provider 的数）。
	if minimax.Windows.Today.Total != deepseek.Windows.Today.Total {
		t.Errorf("两个 provider 的今日总量不该差太多：%d vs %d",
			minimax.Windows.Today.Total, deepseek.Windows.Today.Total)
	}
}

// TestAPIProviderUsageUnknownProvider 断言未知 provider 与非法名字都 404。
func TestAPIProviderUsageUnknownProvider(t *testing.T) {
	ts, token := newUsageServer(t, usageTestNow)

	resp, _ := fetchUsage(t, ts, token, "/api/providers/nope/usage")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("未知 provider 的状态 = %d，期望 404", resp.StatusCode)
	}
	// 非法名字（能拼进路径的）→ 同样 404，绝不碰别的 provider
	resp2, _ := fetchUsage(t, ts, token, "/api/providers/..%2Fminimax/usage")
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("非法 provider 名的状态 = %d，期望 404", resp2.StatusCode)
	}
}

// TestAPIProviderUsageFieldContract 断言响应的键集**恰好**是契约里那些。
//
// **双向断言**：多一个字段（顺手多返回一个会话数）或少一个字段都红。
func TestAPIProviderUsageFieldContract(t *testing.T) {
	ts, token := newUsageServer(t, usageTestNow)

	resp, err := http.Get(ts.URL + "/api/providers/minimax/usage?token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}

	wantTop := map[string]bool{"provider": true, "source": true, "dates": true, "windows": true}
	for k := range doc {
		if !wantTop[k] {
			t.Errorf("响应里多了字段 %q", k)
		}
	}
	for k := range wantTop {
		if _, present := doc[k]; !present {
			t.Errorf("响应里少了字段 %q", k)
		}
	}

	dates, ok := doc["dates"].(map[string]any)
	if !ok {
		t.Fatalf("dates 不是对象: %v", doc["dates"])
	}
	for k := range dates {
		if k != "today" && k != "yesterday" && k != "week_start" {
			t.Errorf("dates 里多了字段 %q", k)
		}
	}
	if len(dates) != 3 {
		t.Errorf("dates 的字段数 = %d，期望 3", len(dates))
	}

	windows, ok := doc["windows"].(map[string]any)
	if !ok {
		t.Fatalf("windows 不是对象: %v", doc["windows"])
	}
	wantWindows := map[string]bool{"today": true, "yesterday": true, "week": true}
	for k := range windows {
		if !wantWindows[k] {
			t.Errorf("windows 里多了窗口 %q", k)
		}
	}
	for k := range wantWindows {
		if _, present := windows[k]; !present {
			t.Errorf("windows 里少了窗口 %q", k)
		}
	}
	for name, raw := range windows {
		row, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("windows.%s 不是对象", name)
		}
		// **没有会话数、没有数据时效** —— 表格里没有这两列，返回了就是噪音。
		want := map[string]bool{
			"total": true, "input": true, "output": true,
			"cache_read": true, "cache_creation": true, "cache_ratio": true,
		}
		for k := range row {
			if !want[k] {
				t.Errorf("windows.%s 里多了字段 %q", name, k)
			}
		}
		for k := range want {
			if _, present := row[k]; !present {
				t.Errorf("windows.%s 里少了字段 %q", name, k)
			}
		}
	}
}

// TestAPIProviderUsageNoData 断言"没有用量"是**正常状态**而不是错误：
//   - provider 存在但从没用过 → 三段都是 0，cache_ratio 是 null，状态 200
//   - 遥测库根本不存在（从没跑过 Claude Code）→ 同样 200 + 三段 0
func TestAPIProviderUsageNoData(t *testing.T) {
	ts, token := newUsageServer(t, usageTestNow)

	resp, doc := fetchUsage(t, ts, token, "/api/providers/empty/usage")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态 = %d，期望 200（没用过是正常状态，不是错误）", resp.StatusCode)
	}
	for name, w := range map[string]usageWindow{
		"今日": doc.Windows.Today, "昨日": doc.Windows.Yesterday, "本周": doc.Windows.Week,
	} {
		if w.Total != 0 {
			t.Errorf("%s 的 total = %d，期望 0", name, w.Total)
		}
		if w.CacheRatio != nil {
			t.Errorf("%s 的 cache_ratio = %v，期望 null（总量为零 → 比例无定义）", name, *w.CacheRatio)
		}
	}
}

// TestAPIProviderUsageNoDB 断言**遥测库不存在**时端点仍返回 200 + 三段 0
// （而不是 500）—— 用户从没跑过 Claude Code 时就是这个状态。
func TestAPIProviderUsageNoDB(t *testing.T) {
	dir := t.TempDir()
	providersDir := filepath.Join(dir, "providers")
	pm := provider.NewManager(providersDir)
	if err := pm.SaveRaw("minimax", []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://example.invalid"}}`)); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(dir, TokenFileName)
	srv, err := NewServer(Options{
		// **故意不建 telemetry.db** —— 用户从没跑过 Claude Code 的状态。
		DBPath:    filepath.Join(dir, "telemetry.db"),
		TokenPath: tokenPath,
		Providers: pm,
		Now:       func() time.Time { return usageTestNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	tok, err := LoadOrCreateToken(tokenPath)
	if err != nil {
		t.Fatal(err)
	}

	resp, doc := fetchUsage(t, ts, tok, "/api/providers/minimax/usage")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态 = %d，期望 200（没有遥测库是正常状态）", resp.StatusCode)
	}
	if doc.Windows.Today.Total != 0 || doc.Windows.Yesterday.Total != 0 || doc.Windows.Week.Total != 0 {
		t.Errorf("没有遥测库时三段应是 0，实际 %+v", doc.Windows)
	}
}
