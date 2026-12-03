package stats

import (
	"testing"
	"time"

	"cc-launcher/internal/collector"
)

// setupExactDB 造一个专门用来验"精确匹配"的库。
//
//	s1: provider=minimax,     cwd=/home/u/my_project,  model=MiniMax-M3
//	s2: provider=minimax-m3,  cwd=/home/u/myXproject,  model=MiniMax-M3.1
//	s3: provider=minimax,     cwd=/home/u/proj-a,      model=MiniMax-M3
//	s4: provider=other,       cwd=/home/u/proj-a,      model=claude-opus
//
// 这几个值是**故意挑的**：minimax / minimax-m3 只差一个后缀（子串匹配会把
// 两个一起命中）；my_project / myXproject 只差一个字符（`_` 在 LIKE 里是
// 任意单字符通配符）；proj-a / proj-b 只差一个字符。
func setupExactDB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dbPath := dir + "/telemetry.db"
	store, err := collector.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sessions := []collector.Session{
		{ID: "s1", StartedAt: now.Add(-4 * time.Hour), Provider: "minimax", Cwd: "/home/u/my_project", Model: "MiniMax-M3"},
		{ID: "s2", StartedAt: now.Add(-3 * time.Hour), Provider: "minimax-m3", Cwd: "/home/u/myXproject", Model: "MiniMax-M3.1"},
		{ID: "s3", StartedAt: now.Add(-2 * time.Hour), Provider: "minimax", Cwd: "/home/u/proj-a", Model: "MiniMax-M3"},
		{ID: "s4", StartedAt: now.Add(-1 * time.Hour), Provider: "other", Cwd: "/home/u/proj-a", Model: "claude-opus"},
	}
	for _, s := range sessions {
		if err := store.WriteSession(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range sessions {
		for _, m := range []collector.Metric{
			{SessionID: s.ID, Name: "claude_code.token.usage", Value: 100, Labels: map[string]string{"type": "input"}, CapturedAt: now},
			{SessionID: s.ID, Name: "claude_code.cost.usage", Value: 0.01, CapturedAt: now},
		} {
			if err := store.WriteMetric(m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

// queryIDs 返回一次查询选中的 session ID 集合。
func queryIDs(t *testing.T, dbPath string, q Query) map[string]bool {
	t.Helper()
	res, err := QueryStats(dbPath, q)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range res.Sessions {
		ids[s.SessionID] = true
	}
	return ids
}

// assertIDs 断言选中的 session 集合正好是 want。
func assertIDs(t *testing.T, got map[string]bool, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("选中 %d 个 session, want %d 个（got=%v want=%v）", len(got), len(want), keys(got), want)
		return
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("应选中 %q，实际选中 %v", w, keys(got))
		}
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestProviderFilterIsExact 断言 provider 过滤是等值匹配。
func TestProviderFilterIsExact(t *testing.T) {
	dbPath := setupExactDB(t)
	// minimax 精确命中 s1 / s3，**不**命中 minimax-m3（s2）
	assertIDs(t, queryIDs(t, dbPath, Query{Provider: "minimax"}), []string{"s1", "s3"})
	// 前缀不再命中任何一个
	assertIDs(t, queryIDs(t, dbPath, Query{Provider: "mini"}), nil)
	// minimax-m3 只命中 s2
	assertIDs(t, queryIDs(t, dbPath, Query{Provider: "minimax-m3"}), []string{"s2"})
}

// TestModelFilterIsExact 断言 model 过滤是等值匹配。
func TestModelFilterIsExact(t *testing.T) {
	dbPath := setupExactDB(t)
	assertIDs(t, queryIDs(t, dbPath, Query{Model: "MiniMax-M3"}), []string{"s1", "s3"})
	assertIDs(t, queryIDs(t, dbPath, Query{Model: "MiniMax"}), nil)
}

// TestProjectFilterMatchesBasename 断言项目过滤匹配的是**项目名**（路径末段）。
func TestProjectFilterMatchesBasename(t *testing.T) {
	dbPath := setupExactDB(t)
	// proj-a 命中 s3 / s4（两者 cwd 相同）
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "proj-a"}), []string{"s3", "s4"})
	// 前缀不再命中
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "proj"}), nil)
	// 粘一整条路径也命中（归一成末段）
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "/home/u/proj-a"}), []string{"s3", "s4"})
	// **前缀不同**的一整条路径也命中 —— 归一化只看末段。
	// 这条用例是"归一化真的发生了"的证据：库里存的是 /home/u/proj-a，
	// 粘一条前缀不同的路径（/somewhere/else/proj-a）仍要命中 ——
	// 不归一时它一条都匹配不上（变异测试实测：不归一 → 这条断言红）。
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "/somewhere/else/proj-a"}), []string{"s3", "s4"})
}

// TestProjectFilterUnderscoreIsLiteral 断言 '_' 不是通配符。
//
// 老实现（likeArg）只转义了 '%'，SQLite 的 '_' 匹配任意**单个**字符 ——
// 项目名 my_project 会命中 myXproject。
func TestProjectFilterUnderscoreIsLiteral(t *testing.T) {
	dbPath := setupExactDB(t)
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "my_project"}), []string{"s1"})
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "myXproject"}), []string{"s2"})
	// 通配符写法不该命中任何东西
	assertIDs(t, queryIDs(t, dbPath, Query{Project: "my_project%"}), nil)
}

// TestCountSessionsMatchesQueryStats 断言 **CountSessionsInWindow 与
// QueryStats 选中同一批 session**。
//
// 这条是"两份过滤实现"的守门人：count.go 以前自己抄了一份 LIKE，
// 抄的地方不同步改就会静默对不上（页面上"会话数"与明细行数不一致，
// 而且没有任何测试会红 —— 两边各自都有测试，各自都"对"，只是对得不一样）。
func TestCountSessionsMatchesQueryStats(t *testing.T) {
	dbPath := setupExactDB(t)
	cases := []Query{
		{},
		{Provider: "minimax"},
		{Provider: "minimax-m3"},
		{Provider: "mini"},
		{Model: "MiniMax-M3"},
		{Project: "proj-a"},
		{Project: "proj"},
		{Project: "/home/u/proj-a"},
		{Project: "my_project"},
		{Provider: "minimax", Project: "proj-a"},
		{Provider: "minimax", Model: "MiniMax-M3", Project: "proj-a"},
	}
	for _, q := range cases {
		got := queryIDs(t, dbPath, q)
		n, err := CountSessionsInWindow(dbPath, q)
		if err != nil {
			t.Fatalf("CountSessionsInWindow(%+v): %v", q, err)
		}
		if int(n) != len(got) {
			t.Errorf("过滤 %+v：CountSessionsInWindow=%d，明细行数=%d（应一致）", q, n, len(got))
		}
	}
}

// TestBucketsAndDetailSelectSameSessions 断言桶视图与明细视图在精确过滤下
// 选同一批 session。
func TestBucketsAndDetailSelectSameSessions(t *testing.T) {
	dbPath := setupExactDB(t)
	n := 7
	q := Query{Buckets: &n, Provider: "minimax"}
	res, err := QueryStats(dbPath, q)
	if err != nil {
		t.Fatal(err)
	}
	var bucketSessions int64
	for _, b := range res.BucketRows {
		bucketSessions += b.Sessions
	}
	if bucketSessions != 2 {
		t.Errorf("桶里的 session 合计 = %d, want 2（精确过滤后只剩 minimax 的两个）", bucketSessions)
	}
	// 桶的 token 合计也必须与明细一致
	if res.BucketTotals == nil {
		t.Fatal("BucketTotals 为 nil")
	}
	if res.BucketTotals.InputTokens != res.Totals.InputTokens {
		t.Errorf("桶合计 input=%d != 明细合计 input=%d",
			res.BucketTotals.InputTokens, res.Totals.InputTokens)
	}
}
