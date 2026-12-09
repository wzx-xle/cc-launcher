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
	"cc-launcher/internal/stats"
)

// 占比分解的口径等价性测试。
//
// **背景**：/api/stats 原来为三份占比各跑一次 QueryStats（每次还自带一次桶
// 聚合，桶结果被丢弃）；现在改成一次 UNION ALL 查询 + 按分组复用主查询。
// 这个测试把"新旧两条路径算出的占比必须逐项相同"钉死 ——
// 占比是页面上"用量去了哪"的结论，与明细表对不上就是错账。
//
// **参考实现就是改造前的那几次单独查询**（stats.Query + By<维度>），
// 它们的 detail SQL 与新路径共用同一段构造器，所以逐项相等即说明口径没变。

// sharesFixtureNow 是这批测试的固定时刻。
var sharesFixtureNow = time.Date(2026, 12, 8, 14, 0, 0, 0, time.Local)

// makeSharesDB 造一份多维度数据：3 个 provider、3 个项目、3 个模型，
// 外加一条零词元的 session（维度值全空）。
func makeSharesDB(t *testing.T, path string, capturedAt time.Time) {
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
		in, out, cre, read       int64
	}{
		{"s1", "minimax", "/home/u/alpha", "M2", 100, 10, 0, 500},
		{"s2", "minimax", "/home/u/alpha", "M2", 200, 20, 0, 1000},
		{"s3", "deepseek", "/home/u/beta", "ds-chat", 50, 5, 1, 250},
		{"s4", "deepseek", "/home/u/gamma", "ds-chat", 70, 7, 0, 350},
		{"s5", "", "", "", 0, 0, 0, 0},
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
			{"input", float64(r.in)}, {"output", float64(r.out)},
			{"cacheCreation", float64(r.cre)}, {"cacheRead", float64(r.read)},
		} {
			if tk.val == 0 {
				continue
			}
			labels, _ := json.Marshal(map[string]string{"type": tk.typ, "model": r.model})
			if _, err := db.Exec(`INSERT INTO metrics (session_id, name, value, labels, captured_at)
				VALUES (?, 'claude_code.token.usage', ?, ?, ?)`, r.id, tk.val, string(labels), ms); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// newSharesServer 造一个带固定遥测数据、固定时钟的 server。
func newSharesServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	providersDir := filepath.Join(dir, "providers")
	dbPath := filepath.Join(dir, "telemetry.db")
	makeSharesDB(t, dbPath, sharesFixtureNow)

	pm := provider.NewManager(providersDir)
	tokenPath := filepath.Join(dir, TokenFileName)
	srv, err := NewServer(Options{
		DBPath:    dbPath,
		TokenPath: tokenPath,
		Providers: pm,
		Now:       func() time.Time { return sharesFixtureNow },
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
	return ts, tok, dbPath
}

// fetchSharesStats 取一次 /api/stats 并解码。
//
// 名字带 Shares 后缀：web 包里已有一个 fetchStats（server_test.go）。
func fetchSharesStats(t *testing.T, ts *httptest.Server, token, query string) apiResponse {
	t.Helper()
	resp, err := http.Get(ts.URL + "/api/stats?" + query + "&token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 %d", resp.StatusCode)
	}
	var doc apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestAPIStatsSharesMatchLegacyQueries 断言四种分组下的占比分解与改造前逐项相同。
func TestAPIStatsSharesMatchLegacyQueries(t *testing.T) {
	ts, token, dbPath := newSharesServer(t)

	// 窗口与 handler 里用的完全一致
	win, ok := parseWindow("7d")
	if !ok {
		t.Fatal("parseWindow 失败")
	}
	since, until, _, err := resolveWindow(win, sharesFixtureNow)
	if err != nil {
		t.Fatal(err)
	}

	for _, group := range []string{"session", "project", "provider", "model"} {
		t.Run(group, func(t *testing.T) {
			doc := fetchSharesStats(t, ts, token, "window=7d&group="+group)

			// 参考实现：改造前的那几次单独查询
			base := stats.Query{Since: since, Until: until, SkipBuckets: true}
			main := base
			switch group {
			case "project":
				main.ByProject = true
			case "provider":
				main.ByProvider = true
			case "model":
				main.ByModel = true
			}
			mainRes, err := stats.QueryStats(dbPath, main)
			if err != nil {
				t.Fatal(err)
			}
			byProject := base
			byProject.ByProject = true
			projRes, err := stats.QueryStats(dbPath, byProject)
			if err != nil {
				t.Fatal(err)
			}
			byModel := base
			byModel.ByModel = true
			modelRes, err := stats.QueryStats(dbPath, byModel)
			if err != nil {
				t.Fatal(err)
			}
			// provider 占比：改造前只在 group=project / model 时单独查
			providerRows := mainRes.Sessions
			if group == "project" || group == "model" {
				byProvider := base
				byProvider.ByProvider = true
				providerRes, err := stats.QueryStats(dbPath, byProvider)
				if err != nil {
					t.Fatal(err)
				}
				providerRows = providerRes.Sessions
			}

			wantProjects := sharesFrom(projRes.Sessions, "project", mainRes.Totals)
			wantProviders := sharesFrom(providerRows, "provider", mainRes.Totals)
			wantModels := sharesFrom(modelRes.Sessions, "model", mainRes.Totals)

			compareShares(t, "projects", doc.Projects, wantProjects)
			compareShares(t, "providers", doc.Providers, wantProviders)
			compareShares(t, "models", doc.Models, wantModels)
		})
	}
}

// compareShares 比对两份占比分解（名字、词元、占比都要一致）。
func compareShares(t *testing.T, what string, got, want []apiShare) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s 条目数不一致: 新 %d, 旧 %d\n新: %+v\n旧: %+v", what, len(got), len(want), got, want)
		return
	}
	for i := range got {
		if got[i].Name != want[i].Name || got[i].Tokens != want[i].Tokens {
			t.Errorf("%s 第 %d 项不一致: 新 %+v, 旧 %+v", what, i, got[i], want[i])
			continue
		}
		if got[i].TokenShare != want[i].TokenShare {
			t.Errorf("%s 第 %d 项（%s）占比不一致: 新 %v, 旧 %v",
				what, i, got[i].Name, got[i].TokenShare, want[i].TokenShare)
		}
	}
}
