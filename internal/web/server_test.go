package web

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// makeTestDB 造一个带 sessions / metrics 的 telemetry.db。
//
// 三条 session：
//   - s1: provider=minimax, cwd=/home/u/cc-launcher, model=MiniMax-M2
//   - s2: provider=deepseek, cwd=/home/u/other, model=deepseek-chat
//   - s3: 无 provider / 无 cwd（模拟直接 `claude` 启动的会话）
func makeTestDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	createTestSchema(t, db)

	now := time.Now().UnixMilli()
	rows := []struct {
		id, provider, cwd, model string
	}{
		{"s1", "minimax", "/home/u/cc-launcher", "MiniMax-M2"},
		{"s2", "deepseek", "/home/u/other", "deepseek-chat"},
		{"s3", "", "", ""},
		// s4 与 s1 同 project 但**不同 provider** —— 让 project 分组里的
		// provider 不唯一，用来抓"provider 占比复用了分组行的 provider 列"
		// （那会把整个 project 的用量归到其中任意一个 provider 上）。
		{"s4", "deepseek", "/home/u/cc-launcher", "MiniMax-M2"},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
			VALUES (?, ?, ?, ?, ?)`, r.id, now, r.provider, r.cwd, r.model); err != nil {
			t.Fatal(err)
		}
		// 每条 session：input 100 / output 10 / cacheRead 5 + cost
		tokens := []struct {
			typ string
			val float64
		}{
			{"input", 100}, {"output", 10}, {"cacheCreation", 0}, {"cacheRead", 5},
		}
		for _, tk := range tokens {
			labels, _ := json.Marshal(map[string]string{
				"type": tk.typ, "model": r.model,
				"user.id": "fingerprint-secret", "host.arch": "x86_64", "os.version": "6.1.0",
			})
			if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
				VALUES (?, 'claude_code.token.usage', ?, ?, ?)`, r.id, tk.val, string(labels), now); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
			VALUES (?, 'claude_code.cost.usage', 0.5, '{}', ?)`, r.id, now); err != nil {
			t.Fatal(err)
		}
	}
}

// createTestSchema 造 telemetry.db 的表结构（sessions / metrics）。
func createTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		started_at INTEGER NOT NULL,
		ended_at INTEGER,
		provider TEXT NOT NULL DEFAULT '',
		provider_endpoint TEXT NOT NULL DEFAULT '',
		cwd TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS metrics (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		name TEXT NOT NULL,
		value REAL NOT NULL,
		labels TEXT NOT NULL DEFAULT '{}',
		captured_at INTEGER NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
}

// makeTestDBUnknownZero 造一份"零词元的空维度会话"形态的库。
//
// 三条 session：
//   - s1: provider=minimax, cwd=/home/u/proj, model=MiniMax-M2 —— 具名 + 带词元
//     （input 100 / output 10 / cacheRead 5）
//   - s5: 无 provider / 无 cwd / 无 model，只有一条 claude_code.session.count
//     （0 词元）→ 聚成「未知」桶且词元数为 0
//   - s6: provider=test-prov, cwd=/home/u/proj2, model=Test-Model —— **具名**
//     但 0 词元
//
// s5 与 s6 一起覆盖两种该区分开的形态：「未知 + 零词元」要丢，
// 「具名 + 零词元」要留。
func makeTestDBUnknownZero(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	createTestSchema(t, db)

	now := time.Now().UnixMilli()
	insert := func(id, provider, cwd, model string) {
		if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
			VALUES (?, ?, ?, ?, ?)`, id, now, provider, cwd, model); err != nil {
			t.Fatal(err)
		}
	}
	insert("s1", "minimax", "/home/u/proj", "MiniMax-M2")
	for _, tk := range []struct {
		typ string
		val float64
	}{
		{"input", 100}, {"output", 10}, {"cacheRead", 5},
	} {
		labels, _ := json.Marshal(map[string]string{"type": tk.typ, "model": "MiniMax-M2"})
		if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
			VALUES (?, 'claude_code.token.usage', ?, ?, ?)`, "s1", tk.val, string(labels), now); err != nil {
			t.Fatal(err)
		}
	}
	// s5：空维度 + 零词元；s6：具名 + 零词元 —— 两者都只有 session.count
	insert("s5", "", "", "")
	insert("s6", "test-prov", "/home/u/proj2", "Test-Model")
	for _, id := range []string{"s5", "s6"} {
		if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
			VALUES (?, 'claude_code.session.count', 1, '{}', ?)`, id, now); err != nil {
			t.Fatal(err)
		}
	}
}

// newTestServer 造一个 web.Server + mux（临时目录里的 token 文件与 db）。
func newTestServer(t *testing.T) (*httptest.Server, *Server, string) {
	t.Helper()
	return newTestServerWithDB(t, makeTestDB)
}

// newTestServerWithDB 造一个 web.Server + mux，db 由 build 决定（临时目录里）。
func newTestServerWithDB(t *testing.T, build func(*testing.T, string)) (*httptest.Server, *Server, string) {
	t.Helper()
	return newTestServerOpts(t, build, Options{})
}

// newTestServerOpts 造一个 web.Server + mux，额外给 Options 补字段
// （DBPath / TokenPath 由这里填，调用方不用管）。
func newTestServerOpts(t *testing.T, build func(*testing.T, string), extra Options) (*httptest.Server, *Server, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	build(t, dbPath)

	opts := extra
	opts.DBPath = dbPath
	opts.TokenPath = filepath.Join(dir, TokenFileName)

	srv, err := NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, srv, opts.TokenPath
}

// TestTokenFile_Created 断言首次启动生成 64 位 hex token + 0600 权限。
func TestTokenFile_Created(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, TokenFileName)
	tok, err := LoadOrCreateToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 64 {
		t.Fatalf("token 应为 64 个 hex 字符, got %d (%q)", len(tok), tok)
	}
	for _, c := range tok {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Fatalf("token 含非小写 hex 字符: %q", tok)
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token 文件权限应为 0600, got %o", perm)
	}
}

// TestTokenFile_Preserved 断言已存在的 token 原样保留。
func TestTokenFile_Preserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, TokenFileName)
	if err := os.WriteFile(path, []byte("deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err := LoadOrCreateToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if tok != "deadbeef" {
		t.Fatalf("已有 token 应原样保留, got %q", tok)
	}
}

// TestAuth_NoToken 断言无 token / 无 cookie → 401。
func TestAuth_NoToken(t *testing.T) {
	ts, _, _ := newTestServer(t)

	resp, err := http.Get(ts.URL + "/ui")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}

	resp2, err := http.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp2.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["error"]; !ok {
		t.Fatalf("API 401 应带 error 字段: %v", body)
	}
}

// TestAuth_WrongToken 断言错误 token → 401 且不种 cookie。
func TestAuth_WrongToken(t *testing.T) {
	ts, _, _ := newTestServer(t)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(ts.URL + "/ui?token=wrong")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookieName {
			t.Fatal("错误 token 不应种 cookie")
		}
	}
}

// TestAuth_UnauthorizedPageOffersTokenForm 断言 401 页面带 token 输入框与提交
// 按钮：会话过期后用户可以直接在页面上输入 token 恢复访问，不必回终端复制 URL。
func TestAuth_UnauthorizedPageOffersTokenForm(t *testing.T) {
	ts, _, _ := newTestServer(t)

	resp, err := http.Get(ts.URL + "/ui")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}
	page := string(body)
	for _, want := range []string{
		`<form`, `action="/ui"`, `method="get"`,
		`name="token"`, `type="submit"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("401 页面缺少 %q，got:\n%s", want, page)
		}
	}
	// 没有提交过 token 时不该显示错误提示
	if strings.Contains(page, "不正确") {
		t.Errorf("首次打开 401 页面不该带错误提示，got:\n%s", page)
	}
}

// TestAuth_WrongTokenShowsError 断言提交错误 token 的 401 页面有明确错误提示
// （而不是沉默地给同一个页面），且仍不种 cookie。
func TestAuth_WrongTokenShowsError(t *testing.T) {
	ts, _, _ := newTestServer(t)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(ts.URL + "/ui?token=wrong")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "不正确") {
		t.Errorf("错误 token 的 401 页面应提示 token 不正确，got:\n%s", body)
	}
}

// TestAuth_TokenSurroundingWhitespace 断言粘贴带首尾空白/换行的 token 仍能通过：
// 从终端复制"纯 token 行"常带换行或空格。
func TestAuth_TokenSurroundingWhitespace(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(ts.URL + "/ui?token=%20" + srv.Token() + "%0A")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("带首尾空白的正确 token 应 302，got %d", resp.StatusCode)
	}
}

// TestAuth_ValidTokenRedirects 断言正确 token → 302 + Set-Cookie + 地址栏无 token。
func TestAuth_ValidTokenRedirects(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(ts.URL + "/ui?token=" + srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("want 302, got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if strings.Contains(loc, "token=") {
		t.Fatalf("重定向地址不应带 token: %q", loc)
	}
	if loc != "/ui" {
		t.Fatalf("重定向地址应为 /ui, got %q", loc)
	}
	var found *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookieName {
			found = c
		}
	}
	if found == nil {
		t.Fatal("未种 session cookie")
	}
	if !found.HttpOnly {
		t.Error("cookie 应为 HttpOnly")
	}
	if found.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie SameSite 应为 Lax, got %v", found.SameSite)
	}
	if found.Path != "/" {
		t.Errorf("cookie Path 应为 /, got %q", found.Path)
	}
	if found.MaxAge <= 0 {
		t.Error("cookie 应带有效期")
	}
	if strings.Contains(found.Value, srv.Token()) {
		t.Error("cookie 值不应包含 token 明文")
	}
}

// TestAuth_CookieAccessesAPI 断言 cookie 能访问 API。
func TestAuth_CookieAccessesAPI(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, err := newJar()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, err := client.Get(ts.URL + "/ui?token=" + srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	resp2, err := client.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp2.StatusCode)
	}
}

// TestAuth_RotateInvalidatesSession 断言轮换 token 后旧 cookie 失效。
func TestAuth_RotateInvalidatesSession(t *testing.T) {
	ts, srv, tokenPath := newTestServer(t)
	jar, err := newJar()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, err := client.Get(ts.URL + "/ui?token=" + srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// 轮换
	if _, err := RotateToken(tokenPath); err != nil {
		t.Fatal(err)
	}

	resp2, err := client.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("轮换后旧 cookie 应失效, got %d", resp2.StatusCode)
	}
}

// TestAPI_UnknownWindow 断言未知 window → 400。
func TestAPI_UnknownWindow(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	resp2, err := client.Get(ts.URL + "/api/stats?window=7days")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", resp2.StatusCode)
	}
}

// TestAPI_UnknownGroup 断言未知 group → 400。
func TestAPI_UnknownGroup(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	resp2, err := client.Get(ts.URL + "/api/stats?group=whatever")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", resp2.StatusCode)
	}
}

// TestAPI_DefaultWindow 断言默认窗口是 7d，7 个 daily 桶。
func TestAPI_DefaultWindow(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats")
	if data.Window != "7d" {
		t.Fatalf("window 应为 7d, got %q", data.Window)
	}
	if len(data.Buckets) != 7 {
		t.Fatalf("7d 窗口应有 7 个桶, got %d", len(data.Buckets))
	}
}

// TestAPI_24hWindow 断言 24h 窗口给 24 个 hourly 桶。
func TestAPI_24hWindow(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats?window=24h")
	if data.Window != "24h" {
		t.Fatalf("window 应为 24h, got %q", data.Window)
	}
	if len(data.Buckets) != 24 {
		t.Fatalf("24h 窗口应有 24 个桶, got %d", len(data.Buckets))
	}
}

// TestAPI_ProviderFilter 断言 provider 过滤生效，且 totals 与行和一致。
func TestAPI_ProviderFilter(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats?provider=minimax")
	for _, s := range data.Sessions {
		if !strings.Contains(s.Provider, "minimax") {
			t.Fatalf("provider 过滤未生效: %+v", s)
		}
	}
	if len(data.Sessions) != 1 {
		t.Fatalf("应只剩 1 条 session, got %d", len(data.Sessions))
	}
	var sum int64
	for _, s := range data.Sessions {
		sum += s.Input + s.Output + s.CacheCreation + s.CacheRead
	}
	if data.Totals.Input+data.Totals.Output+data.Totals.CacheCreation+data.Totals.CacheRead != sum {
		t.Fatalf("totals != 行和")
	}

	// **桶（趋势图）也必须跟随过滤** —— 这是曾经漏掉的那一条：桶的 SQL 原本
	// 只按时间过滤 → 表格筛了、趋势图没筛（用户报的现象）。
	//
	// 断言方式：**桶的 token 合计 == 明细的 totals**。两者同源同口径，桶若没
	// 跟随过滤，这个等式立刻不成立（未过滤时桶含别的 provider 的数据）。
	var bucketSum int64
	for _, b := range data.Buckets {
		bucketSum += b.Input + b.Output + b.CacheCreation + b.CacheRead
	}
	if bucketSum != sum {
		t.Errorf("桶的 token 合计 = %d, 明细行和 = %d —— 桶没有跟随 provider 过滤", bucketSum, sum)
	}
}

// TestAPI_BucketsFollowEveryFilter 断言：**三个筛选条件都跟随到桶**。
//
// spec web-usage-stats 的过滤场景原本只断言了 sessions 与 totals，漏了 buckets
// —— 于是桶不跟随过滤这件事既没被 spec 覆盖、也没被测试抓住。
func TestAPI_BucketsFollowEveryFilter(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	for _, q := range []string{"provider=minimax", "model=gpt", "project=proj"} {
		data := fetchStats(t, client, ts.URL+"/api/stats?"+q)
		var detail, bucket int64
		for _, s := range data.Sessions {
			detail += s.Input + s.Output + s.CacheCreation + s.CacheRead
		}
		for _, b := range data.Buckets {
			bucket += b.Input + b.Output + b.CacheCreation + b.CacheRead
		}
		if bucket != detail {
			t.Errorf("%s: 桶的 token 合计 = %d, 明细行和 = %d —— 桶没跟随过滤", q, bucket, detail)
		}
	}
}

// TestAPI_GroupByProvider 断言 group=provider 生效。
func TestAPI_GroupByProvider(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats?group=provider")
	if data.GroupBy != "provider" {
		t.Fatalf("group_by 应为 provider, got %q", data.GroupBy)
	}
	if len(data.Sessions) != 3 {
		t.Fatalf("provider 分组应有 3 行（minimax/deepseek/未知）, got %d", len(data.Sessions))
	}
	// 会话数必须是**会话数**（4），不是分组数（3）
	if data.Totals.Sessions != 4 {
		t.Fatalf("totals.sessions 应为 4（窗口内活动会话数）, got %d", data.Totals.Sessions)
	}
}

// TestAPI_ProviderShareUnderProjectGroup 断言 group=project 时 provider 占比
// 仍是**真聚合**（不是"每个 project 分组归给其中一个 provider"）。
func TestAPI_ProviderShareUnderProjectGroup(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats?group=project")
	if len(data.Providers) != 3 {
		t.Fatalf("provider 占比应有 3 项（minimax/deepseek/未知）, got %d: %+v",
			len(data.Providers), data.Providers)
	}
	var sum float64
	for _, p := range data.Providers {
		sum += p.TokenShare
	}
	if sum < 0.999 || sum > 1.001 {
		t.Fatalf("provider 占比之和应为 1, got %v", sum)
	}
}

// TestAPI_ProviderBreakdown 断言 providers 占比数组存在且每个 provider 一项。
func TestAPI_ProviderBreakdown(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats")
	if len(data.Providers) != 3 {
		t.Fatalf("providers 应有 3 项, got %d: %+v", len(data.Providers), data.Providers)
	}
	if len(data.Projects) != 3 {
		t.Fatalf("projects 应有 3 项, got %d", len(data.Projects))
	}
	if len(data.Models) != 3 {
		t.Fatalf("models 应有 3 项, got %d", len(data.Models))
	}
}

// TestAPI_ShareUnknownZeroTokenDropped 断言：**「未知」且词元数为 0 的占比项被丢掉**，
// 而**具名**的零词元项仍然留着。
//
// 背景（share-unknown-zero-row change）：「未知」是"归因不出来"的占位符。
// 实测本机遥测库里所有 model 为空的 session 都只有 claude_code.session.count
// 一条 metric、零词元 → 它们在「按模型占比」里聚成一个 0% 的「未知」行，
// 纯粹占版面。
//
// **丢的是"占位符 + 零词元"两个条件同时成立的那一类**：
//   - 「未知」+ >0 词元 → 保留（那是没归因到 provider 的真实用量，provider
//     维度实测占 25.88%）
//   - 具名 + 0 词元 → 保留（"这个维度出现过、只是没消耗词元"是真信息）
func TestAPI_ShareUnknownZeroTokenDropped(t *testing.T) {
	ts, srv, _ := newTestServerWithDB(t, makeTestDBUnknownZero)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats")

	// 「未知」不该出现在任何一个占比数组里（三个维度都是空维度会话）
	for _, dim := range []struct {
		name string
		rows []apiShare
	}{
		{"projects", data.Projects},
		{"providers", data.Providers},
		{"models", data.Models},
	} {
		for _, r := range dim.rows {
			if r.Name == unknownLabel {
				t.Errorf("%s 的占比里不该有零词元的「未知」: %+v", dim.name, dim.rows)
			}
		}
	}

	// 具名的零词元项要留着（s6：test-prov / proj2 / Test-Model）
	kept := map[string]bool{}
	for _, dim := range []struct {
		name string
		rows []apiShare
	}{
		{"projects", data.Projects},
		{"providers", data.Providers},
		{"models", data.Models},
	} {
		for _, r := range dim.rows {
			if r.Tokens == 0 {
				kept[dim.name+"/"+r.Name] = true
			}
		}
	}
	for _, want := range []string{"providers/test-prov", "projects/proj2", "models/Test-Model"} {
		if !kept[want] {
			t.Errorf("具名的零词元项应保留 %q: projects=%+v providers=%+v models=%+v",
				want, data.Projects, data.Providers, data.Models)
		}
	}

	// 占比之和仍是 1（丢 0 词元项不改变任何数字）
	for _, dim := range []struct {
		name string
		rows []apiShare
	}{
		{"projects", data.Projects},
		{"providers", data.Providers},
		{"models", data.Models},
	} {
		var sum float64
		for _, r := range dim.rows {
			sum += r.TokenShare
		}
		if sum < 0.999 || sum > 1.001 {
			t.Errorf("%s 的占比之和应为 1, got %v", dim.name, sum)
		}
	}

	// 会话明细不受影响：零词元的 session 仍是真实会话，session 数与明细行数
	// 一一对应的契约依赖它们（实测 7 天窗口 17 = 17）
	if data.Totals.Sessions != 3 {
		t.Errorf("totals.sessions 应为 3（窗口内有活动的会话数）, got %d", data.Totals.Sessions)
	}
	if len(data.Sessions) != 3 {
		t.Errorf("明细行数应为 3, got %d", len(data.Sessions))
	}
}

// TestAPI_ShareUnknownWithTokensKept 断言：**带词元的「未知」仍然出现在占比里**。
//
// 这是防"按名字过滤"的那条锁：实测 90 天窗口的 provider 维度里，「未知」带着
// **25.88%（7.4 亿词元）** —— 没走 ccl 启动的会话全落进占位符桶。按名字隐藏的话，
// 可见占比之和会从 100% 掉到 74%，用户以为数据丢了。
//
// 夹具 makeTestDB 的 s3（无 provider / 无 cwd / 无 model）带 115 词元 → 天然的
// 「未知 + 有词元」形态。
func TestAPI_ShareUnknownWithTokensKept(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	data := fetchStats(t, client, ts.URL+"/api/stats")
	for _, dim := range []struct {
		name string
		rows []apiShare
	}{
		{"projects", data.Projects},
		{"providers", data.Providers},
		{"models", data.Models},
	} {
		var found bool
		for _, r := range dim.rows {
			if r.Name == unknownLabel {
				found = true
				if r.Tokens <= 0 {
					t.Errorf("%s 的「未知」应带词元, got tokens=%d", dim.name, r.Tokens)
				}
			}
		}
		if !found {
			t.Errorf("%s 的占比里应有带词元的「未知」: %+v", dim.name, dim.rows)
		}
	}
}

// TestUI_ShowsVersion 断言页头显示 ccl 的版本号。
//
// 版本号由 cmd 层传进来（main.Version = ldflags 注入的 `git describe --tags`）。
// 页面上写的是**服务这个页面的 daemon 二进制**的版本 —— daemon 常常比用户
// 手里那份 ccl 旧（用户升级了但没重启 daemon），排查时不用猜。
//
// 前导 "v" 去掉：本仓的 CHANGELOG 段与 release notes 都是不带 "v" 的写法
// （`## [0.28.3]`），页头跟着走；后面的部分原样保留（领先于 tag 时的
// `-6-gabc1234`、脏工作区的 `-dirty` 正是排障要看的）。
func TestUI_ShowsVersion(t *testing.T) {
	ts, srv, _ := newTestServerOpts(t, makeTestDB, Options{Version: "v9.9.9-3-gabc1234"})
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	raw := fetchRaw(t, client, ts.URL+"/ui")
	if !strings.Contains(raw, "Version: 9.9.9-3-gabc1234") {
		t.Fatalf("页头应显示版本号 9.9.9-3-gabc1234")
	}
	if strings.Contains(raw, "__APP_VERSION__") {
		t.Fatalf("版本号占位符没被替换")
	}
}

// TestUI_VersionDefaultsToDev 断言没注入版本号时显示 dev（而不是空着）。
func TestUI_VersionDefaultsToDev(t *testing.T) {
	ts, srv, _ := newTestServerOpts(t, makeTestDB, Options{})
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	raw := fetchRaw(t, client, ts.URL+"/ui")
	if !strings.Contains(raw, "Version: dev") {
		t.Fatalf("没注入版本号时应显示 dev")
	}
}

// TestAPI_NoLabelLeak 断言响应里不出现 labels 的值（主机指纹 / arch / os 版本）。
func TestAPI_NoLabelLeak(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	raw := fetchRaw(t, client, ts.URL+"/api/stats")
	for _, secret := range []string{"fingerprint-secret", "x86_64", "6.1.0", "extra_labels"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("响应泄露了 label 内容 %q", secret)
		}
	}
}

// TestSessionCookie_Verify 断言签名校验：篡改 / 过期 / 未来签发都无效。
func TestSessionCookie_Verify(t *testing.T) {
	token := "0123456789abcdef"
	now := time.Now()
	value := SignSession(token, now)
	if !VerifySession(token, value, now) {
		t.Fatal("刚签发的 cookie 应有效")
	}
	if VerifySession(token, value, now.Add(SessionTTL+time.Minute)) {
		t.Fatal("过期 cookie 应无效")
	}
	if VerifySession(token, value, now.Add(-2*time.Hour)) {
		t.Fatal("未来签发的 cookie 应无效")
	}
	if VerifySession("other-token", value, now) {
		t.Fatal("换 token 后旧 cookie 应无效")
	}
	if VerifySession(token, value+"x", now) {
		t.Fatal("篡改的 cookie 应无效")
	}
}

// newJar 造一个空的 cookie jar。
func newJar() (http.CookieJar, error) {
	return cookiejar.New(nil)
}

// fetchStats 取一次 /api/stats 并解析。
func fetchStats(t *testing.T, client *http.Client, url string) apiResponse {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: want 200, got %d", url, resp.StatusCode)
	}
	var data apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}

// fetchRaw 取一次 URL 的原始响应体。
func fetchRaw(t *testing.T, client *http.Client, url string) string {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestAssets_Embedded 断言三个前端资源都在二进制里且非空。
func TestAssets_Embedded(t *testing.T) {
	for _, name := range []string{"assets/index.html", "assets/app.js", "assets/style.css"} {
		data, err := assetFS.ReadFile(name)
		if err != nil {
			t.Fatalf("%s 未内嵌: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s 是空文件", name)
		}
	}
}

// TestAssets_JSSyntaxValid 用 node --check 校验**全部**前端 JS 的语法。
//
// 意义：看板完全由 JS 驱动，任何一个资源有语法错误时页面会**静默空白**
// （HTML 正常返回、JS 不执行），没有单元测试能发现这种故障——只能靠解析器。
//
// **校验全部资源**（不是只查 app.js）：新加的 sessions.js 同样会让页面空白。
// 环境里没有 node 时跳过（不引入 node 依赖）。
func TestAssets_JSSyntaxValid(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("环境里没有 node，跳过 JS 语法检查")
	}
	entries, err := assetFS.ReadDir("assets")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".js") {
			continue
		}
		data, err := assetFS.ReadFile("assets/" + ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(t.TempDir(), ent.Name())
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("node", "--check", tmp).CombinedOutput()
		if err != nil {
			t.Fatalf("%s 语法错误: %v\n%s", ent.Name(), err, out)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("一个 JS 资源都没检查到 —— embed 列表可能坏了")
	}
}

// TestAPIStats_NoCostFields 断言 /api/stats 的响应里**没有任何 cost 字段**。
//
// 为什么要有这条：删掉 cost 是有意的产品决策（用的都是第三方模型，Claude Code
// 按官方定价折算出来的 cost 不准 —— 展示一个自己知道不准的数字，比不展示更
// 误导）。但"字段没了"这件事**没有任何测试守着**：将来谁把它加回来、或者
// API 悄悄多报一个 cost_share，都不会有人发现。
//
// 同时做**顶层字段清单的双向契约**（多一个少一个都红）—— 会话接口那次就是
// 单向断言，实现多报了一个字段而没人发现（见 console_test.go 的同名测试）。
func TestAPIStats_NoCostFields(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	// 顶层键集必须恰好是清单（多一个少一个都红）
	wantTop := []string{
		"window", "since", "group_by", "generated_at",
		"totals", "sessions", "buckets", "projects", "providers", "models",
	}
	raw, err := client.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	var top map[string]any
	if err := json.NewDecoder(raw.Body).Decode(&top); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for k := range top {
		got[k] = true
	}
	for _, k := range wantTop {
		if !got[k] {
			t.Errorf("响应缺少字段 %q", k)
		}
		delete(got, k)
	}
	for k := range got {
		t.Errorf("响应多了字段 %q——字段名清单是双向契约，多报也算破坏", k)
	}

	// 嵌套结构里也不许有 cost 字段（totals / sessions[0] / buckets[0] / providers[0]）
	assertNoCostKey(t, top["totals"], "totals")
	assertNoCostKey(t, top["sessions"], "sessions")
	assertNoCostKey(t, top["buckets"], "buckets")
	assertNoCostKey(t, top["projects"], "projects")
	assertNoCostKey(t, top["providers"], "providers")
	assertNoCostKey(t, top["models"], "models")
}

// assertNoCostKey 断言给定值（对象或数组）里**没有**任何名字含 cost 的键。
func assertNoCostKey(t *testing.T, v any, where string) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if strings.Contains(strings.ToLower(k), "cost") {
				t.Errorf("%s 里不该有 cost 字段 %q", where, k)
			}
			assertNoCostKey(t, val, where+"."+k)
		}
	case []any:
		for i, val := range x {
			assertNoCostKey(t, val, fmt.Sprintf("%s[%d]", where, i))
		}
	}
}

/* ---------------------------------------------------------------------- */
/* 窗口：today / yesterday / custom 区间（usage-custom-range-tooltip）      */
/* ---------------------------------------------------------------------- */

// rangeNow 是窗口测试的固定"当前时刻"（本地时区）。
func rangeNow() time.Time { return time.Date(2026, 9, 30, 17, 30, 0, 0, time.Local) }

// makeRangeDB 造一个 db：每个时间戳一条 session + 一条 input=100 的 metric。
//
// 时间戳由调用方给 —— 窗口测试要的是"区间内外都有活动"，固定时刻的数据做不到。
func makeRangeDB(t *testing.T, path string, stamps ...time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		started_at INTEGER NOT NULL,
		ended_at INTEGER,
		provider TEXT NOT NULL DEFAULT '',
		provider_endpoint TEXT NOT NULL DEFAULT '',
		cwd TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS metrics (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		name TEXT NOT NULL,
		value REAL NOT NULL,
		labels TEXT NOT NULL DEFAULT '{}',
		captured_at INTEGER NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}

	for i, ts := range stamps {
		id := fmt.Sprintf("s%d", i)
		ms := ts.UnixMilli()
		if _, err := db.Exec(`INSERT INTO sessions (id, started_at, provider, cwd, model)
			VALUES (?, ?, 'anthropic', '/home/u/cc-launcher', 'claude-opus')`, id, ms); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
			VALUES (?, 'claude_code.token.usage', 100, '{"type":"input"}', ?)`, id, ms); err != nil {
			t.Fatal(err)
		}
	}
}

// newRangeServer 造一个**注入时钟**的 server（窗口边界必须可重现）。
func newRangeServer(t *testing.T, now time.Time, stamps ...time.Time) (*httptest.Server, *Server) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	makeRangeDB(t, dbPath, stamps...)
	tokenPath := filepath.Join(dir, TokenFileName)

	srv, err := NewServer(Options{
		DBPath:    dbPath,
		TokenPath: tokenPath,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, srv
}

// authedClient 先访问 /ui?token= 拿 cookie，之后直接打 API。
func authedClient(t *testing.T, ts *httptest.Server, srv *Server) *http.Client {
	t.Helper()
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, err := client.Get(ts.URL + "/ui?token=" + srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return client
}

// getStatsRaw 返回 (status, body) —— 400 用例要看状态码与错误信息。
func getStatsRaw(t *testing.T, client *http.Client, url string) (int, []byte) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// TestAPI_CustomWindow_DailyBuckets 断言自定义区间出**区间内**的日桶、
// totals 不含区间外数据（老实现没有上界：桶一路长到今天、totals 混进之后的用量）。
func TestAPI_CustomWindow_DailyBuckets(t *testing.T) {
	// now=2026-09-30 → 保留期最早一天是 2026-07-03，区间取 8/1~8/31（区间内）
	inside := time.Date(2026, 8, 15, 12, 0, 0, 0, time.Local)
	outside := time.Date(2026, 9, 20, 12, 0, 0, 0, time.Local)
	ts, srv := newRangeServer(t, rangeNow(), inside, outside)
	client := authedClient(t, ts, srv)

	data := fetchStats(t, client, ts.URL+"/api/stats?window=custom&from=2026-08-01&to=2026-08-31")
	if data.Window != "custom" {
		t.Fatalf("window 应为 custom, got %q", data.Window)
	}
	if len(data.Buckets) != 31 {
		t.Fatalf("8/1~8/31 应有 31 个日桶, got %d", len(data.Buckets))
	}
	if data.Buckets[0].BucketISO != "2026-08-01" {
		t.Errorf("首桶 iso: want 2026-08-01, got %q", data.Buckets[0].BucketISO)
	}
	if last := data.Buckets[len(data.Buckets)-1]; last.BucketISO != "2026-08-31" {
		t.Errorf("末桶 iso: want 2026-08-31, got %q", last.BucketISO)
	}
	for _, b := range data.Buckets {
		if b.BucketISO > "2026-08-31" {
			t.Errorf("桶 %q 越出区间", b.BucketISO)
		}
	}
	if data.Totals.Input != 100 {
		t.Errorf("totals 不该含区间外（9/20）的数据: want 100, got %d", data.Totals.Input)
	}
	if len(data.Sessions) != 1 {
		t.Errorf("sessions 应只剩区间内 1 条, got %d", len(data.Sessions))
	}
	if data.Totals.Sessions != 1 {
		t.Errorf("会话数应只数区间内的: want 1, got %d", data.Totals.Sessions)
	}
}

// TestAPI_CustomWindow_SingleDayHourly 断言单日区间出小时桶。
func TestAPI_CustomWindow_SingleDayHourly(t *testing.T) {
	inside := time.Date(2026, 8, 15, 12, 0, 0, 0, time.Local)
	ts, srv := newRangeServer(t, rangeNow(), inside)
	client := authedClient(t, ts, srv)

	data := fetchStats(t, client, ts.URL+"/api/stats?window=custom&from=2026-08-15&to=2026-08-15")
	if len(data.Buckets) != 24 {
		t.Fatalf("单日区间应有 24 个小时桶, got %d", len(data.Buckets))
	}
	for _, b := range data.Buckets {
		if !strings.HasPrefix(b.BucketISO, "2026-08-15") {
			t.Errorf("桶 %q 不属于 8/15", b.BucketISO)
		}
	}
}

// TestAPI_CustomWindow_Invalid 断言五种非法区间一律 400，且错误信息说清是哪条。
func TestAPI_CustomWindow_Invalid(t *testing.T) {
	now := rangeNow()
	earliest := now.AddDate(0, 0, -89)
	tooOld := now.AddDate(0, 0, -90)

	cases := []struct {
		name  string
		query string
		want  string // 错误信息里必须出现的片段
	}{
		{"缺 from 和 to", "?window=custom", "from"},
		{"缺 to", "?window=custom&from=2026-08-01", "to"},
		{"缺 from", "?window=custom&to=2026-08-31", "from"},
		{"格式非法", "?window=custom&from=2026-8-1&to=2026-08-31", "2026-8-1"},
		{"不存在的日期", "?window=custom&from=2026-02-30&to=2026-08-31", "2026-02-30"},
		{"起止颠倒", "?window=custom&from=2026-08-31&to=2026-08-01", "颠倒"},
		{"终点在未来", "?window=custom&from=2026-08-01&to=2999-01-01", "未来"},
		{"超出保留期", "?window=custom&from=" + tooOld.Format("2006-01-02") +
			"&to=" + tooOld.Format("2006-01-02"), "保留"},
	}
	ts, srv := newRangeServer(t, now)
	client := authedClient(t, ts, srv)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := getStatsRaw(t, client, ts.URL+"/api/stats"+tc.query)
			if code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d (body=%s)", code, body)
			}
			var errBody map[string]string
			if err := json.Unmarshal(body, &errBody); err != nil {
				t.Fatalf("错误响应不是 JSON: %s", body)
			}
			if !strings.Contains(errBody["error"], tc.want) {
				t.Errorf("错误信息应点明违规项（want 含 %q）, got %q", tc.want, errBody["error"])
			}
		})
	}

	// 边界：to = 今天 - 89 天合法（恰好 90 个日历日）
	data := fetchStats(t, client, ts.URL+"/api/stats?window=custom&from="+
		earliest.Format("2006-01-02")+"&to="+earliest.Format("2006-01-02"))
	if len(data.Buckets) != 24 {
		t.Errorf("保留期边界（今天-89 天）应合法且出 24 个小时桶, got %d", len(data.Buckets))
	}
}

// TestAPI_CustomWindow_IgnoredWhenNotCustom 断言非 custom 窗口下 from/to 被忽略
// （spec：MUST be ignored otherwise）—— 不能因为多带了参数就 400。
func TestAPI_CustomWindow_IgnoredWhenNotCustom(t *testing.T) {
	ts, srv := newRangeServer(t, rangeNow(), rangeNow().Add(-2*time.Hour))
	client := authedClient(t, ts, srv)

	data := fetchStats(t, client, ts.URL+"/api/stats?window=7d&from=2026-08-01&to=2026-08-31")
	if data.Window != "7d" {
		t.Fatalf("window 应为 7d, got %q", data.Window)
	}
	if len(data.Buckets) != 7 {
		t.Fatalf("7d 应有 7 个桶（from/to 被忽略）, got %d", len(data.Buckets))
	}
}

// TestAPI_TodayAnd24hWindows 断言 today 与 24h 同窗口（都是 24 个小时桶），
// 只是响应里的 window 字段各自保留原值。
func TestAPI_TodayAnd24hWindows(t *testing.T) {
	ts, srv := newRangeServer(t, rangeNow(), rangeNow().Add(-2*time.Hour))
	client := authedClient(t, ts, srv)

	today := fetchStats(t, client, ts.URL+"/api/stats?window=today")
	if today.Window != "today" {
		t.Errorf("window 应为 today, got %q", today.Window)
	}
	alias := fetchStats(t, client, ts.URL+"/api/stats?window=24h")
	if alias.Window != "24h" {
		t.Errorf("window 应为 24h, got %q", alias.Window)
	}
	if len(today.Buckets) != 24 || len(alias.Buckets) != 24 {
		t.Fatalf("today / 24h 都应有 24 个小时桶, got %d / %d", len(today.Buckets), len(alias.Buckets))
	}
	for i := range today.Buckets {
		if today.Buckets[i].BucketISO != alias.Buckets[i].BucketISO {
			t.Errorf("today 与 24h 的桶边界应逐个相同: [%d] %q vs %q",
				i, today.Buckets[i].BucketISO, alias.Buckets[i].BucketISO)
		}
	}
	// 恰好一个 current 桶（当前小时）
	var current int
	for _, b := range today.Buckets {
		if b.IsCurrent {
			current++
		}
	}
	if current != 1 {
		t.Errorf("今日窗口应恰好 1 个 current 桶, got %d", current)
	}
}

// TestAPI_YesterdayWindow 断言昨日窗口出 24 个小时桶且**不含今天**。
func TestAPI_YesterdayWindow(t *testing.T) {
	now := rangeNow()
	yesterday := now.AddDate(0, 0, -1).Add(3 * time.Hour) // 昨天 20:30
	ts, srv := newRangeServer(t, now, yesterday)
	client := authedClient(t, ts, srv)

	data := fetchStats(t, client, ts.URL+"/api/stats?window=yesterday")
	if data.Window != "yesterday" {
		t.Fatalf("window 应为 yesterday, got %q", data.Window)
	}
	if len(data.Buckets) != 24 {
		t.Fatalf("昨日应有 24 个小时桶, got %d", len(data.Buckets))
	}
	today := now.Format("2006-01-02")
	yesterdayStr := yesterday.Format("2006-01-02")
	for _, b := range data.Buckets {
		if !strings.HasPrefix(b.BucketISO, yesterdayStr) {
			t.Errorf("桶 %q 不属于昨天（%s）", b.BucketISO, yesterdayStr)
		}
		if strings.HasPrefix(b.BucketISO, today) {
			t.Errorf("昨日窗口不该含今天（%s）的桶: %q", today, b.BucketISO)
		}
		if b.IsCurrent {
			t.Errorf("昨日窗口没有「当前小时」, 桶 %q 不该标 current", b.BucketISO)
		}
	}
	if data.Totals.Input != 100 {
		t.Errorf("昨日的活动应计入: want 100, got %d", data.Totals.Input)
	}
}

// TestAPI_90dWindowStillValid 断言 90d 仍合法（UI 不暴露，但接口保留）。
func TestAPI_90dWindowStillValid(t *testing.T) {
	ts, srv := newRangeServer(t, rangeNow(), rangeNow().Add(-2*time.Hour))
	client := authedClient(t, ts, srv)

	data := fetchStats(t, client, ts.URL+"/api/stats?window=90d")
	if data.Window != "90d" {
		t.Fatalf("window 应为 90d, got %q", data.Window)
	}
	if len(data.Buckets) != 90 {
		t.Fatalf("90d 应有 90 个日桶, got %d", len(data.Buckets))
	}
}

// TestAPI_StatsCacheRatio 断言 /api/stats 的响应：
//   - totals / sessions[] / buckets[] 各带 cache_ratio
//   - projects / providers / models **不带**（占比图不显示缓存占比）
//
// **键集用原始 JSON 断言**（不是解码后的结构体）：解码到结构体后，结构体里
// 没声明的字段本来就看不见 —— 只有原始 JSON 才能证明"响应里确实没有这个键"。
//
// fixture 每条 session 是 input=100 / output=10 / cacheRead=5 → 占比 5/115。
func TestAPI_StatsCacheRatio(t *testing.T) {
	ts, srv, _ := newTestServer(t)
	jar, _ := newJar()
	client := &http.Client{Jar: jar}
	resp, _ := client.Get(ts.URL + "/ui?token=" + srv.Token())
	resp.Body.Close()

	raw := fetchRaw(t, client, ts.URL+"/api/stats")
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, raw)
	}

	wantRatio := 5.0 / 115.0
	checkRatio := func(where string, v any) {
		f, ok := v.(float64)
		if !ok {
			t.Errorf("%s 的 cache_ratio = %v (%T), 想要数字", where, v, v)
			return
		}
		if math.Abs(f-wantRatio) > 1e-9 {
			t.Errorf("%s 的 cache_ratio = %v, 想要 %v", where, f, wantRatio)
		}
	}
	checkRows := func(where string, arr []any, wantPresent bool) {
		for i, rawRow := range arr {
			row, ok := rawRow.(map[string]any)
			if !ok {
				t.Fatalf("%s[%d] 不是对象", where, i)
			}
			v, present := row["cache_ratio"]
			if present != wantPresent {
				if wantPresent {
					t.Errorf("%s[%d] 缺少 cache_ratio", where, i)
				} else {
					t.Errorf("%s[%d] 不该带 cache_ratio（占比图不显示缓存占比）", where, i)
				}
				continue
			}
			if wantPresent {
				checkRatio(fmt.Sprintf("%s[%d]", where, i), v)
			}
		}
	}

	// 必须带的三处
	totals, ok := doc["totals"].(map[string]any)
	if !ok {
		t.Fatalf("totals 不是对象: %v", doc["totals"])
	}
	if v, present := totals["cache_ratio"]; present {
		checkRatio("totals", v)
	} else {
		t.Errorf("totals 缺少 cache_ratio")
	}
	sessions, ok := doc["sessions"].([]any)
	if !ok || len(sessions) == 0 {
		t.Fatalf("sessions 形状不对: %v", doc["sessions"])
	}
	checkRows("sessions", sessions, true)

	// 桶：只断言"字段在" —— **空桶的占比是 null（无定义），那是正确的**。
	// 7d 窗口里只有今天那个桶有数据，前 6 个是空桶（fixture 的 metric 全部
	// 落在同一个 captured_at 上），拿 5/115 去要求空桶会得到假红。
	buckets, ok := doc["buckets"].([]any)
	if !ok || len(buckets) == 0 {
		t.Fatalf("buckets 形状不对: %v", doc["buckets"])
	}
	for i, rawRow := range buckets {
		row, ok := rawRow.(map[string]any)
		if !ok {
			t.Fatalf("buckets[%d] 不是对象", i)
		}
		v, present := row["cache_ratio"]
		if !present {
			t.Errorf("buckets[%d] 缺少 cache_ratio", i)
			continue
		}
		if v == nil {
			continue // 空桶：比例无定义 → null
		}
		f, ok := v.(float64)
		if !ok || f < 0 || f > 1 {
			t.Errorf("buckets[%d].cache_ratio = %v, 想要 [0,1] 之间的数或 null", i, v)
		}
	}

	// 不该带的三处（占比分解）
	for _, key := range []string{"projects", "providers", "models"} {
		arr, ok := doc[key].([]any)
		if !ok {
			t.Fatalf("%s 不是数组: %v", key, doc[key])
		}
		checkRows(key, arr, false)
	}
}
