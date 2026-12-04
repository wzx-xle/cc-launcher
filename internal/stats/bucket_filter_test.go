package stats

import (
	"testing"
	"time"
)

// 桶视图的筛选条件测试。
//
// **为什么这些断言必须存在**：web 控制台的「用量趋势」与 `ccl stats --day N`
// 都走桶聚合，而桶的 SQL 原本**只按时间过滤** → 表格按 provider 筛了、趋势图
// 没筛（用户看到的现象）。spec web-usage-stats 要求 "for the requested window
// **and filters**"，而实现只落实了后半句。
//
// **现有测试为什么没抓到**：web-usage-stats 的三个过滤场景只断言了 `sessions`
// 与 `totals`，**没有一个断言 `buckets`** —— 与会话接口那次漏账同一种病。

// bucketByLabel 从桶列表里按 label 取一行。
func bucketByLabel(t *testing.T, rows []BucketRow, label string) BucketRow {
	t.Helper()
	for _, r := range rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("没有 label=%q 的桶", label)
	return BucketRow{}
}

// TestBucket_FollowsProviderFilter 断言：桶视图**跟随 provider 过滤**。
//
// s1 = deepseek（15:30 桶），s2 = anthropic（16:30 桶）。
func TestBucket_FollowsProviderFilter(t *testing.T) {
	dbPath := setupBucketTestDB(t)
	rows, err := queryBucketSummaryAt(dbPath, "hour", fixedTodayStartMs(), 0, fixedNow(), Filter{Provider: "deepseek"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bucketByLabel(t, rows, "15:00").InputTokens; got != 200 {
		t.Errorf("15:00 桶 input = %d, want 200（s1 属于 deepseek）", got)
	}
	if got := bucketByLabel(t, rows, "16:00").InputTokens; got != 0 {
		t.Errorf("16:00 桶 input = %d, want 0（s2 是 anthropic，不该被算进来）", got)
	}
	if got := bucketByLabel(t, rows, "16:00").Sessions; got != 0 {
		t.Errorf("16:00 桶 sessions = %d, want 0", got)
	}
}

// TestBucket_FollowsProjectFilter 断言：桶视图**跟随 project 过滤**。
func TestBucket_FollowsProjectFilter(t *testing.T) {
	dbPath := setupBucketTestDB(t)
	rows, err := queryBucketSummaryAt(dbPath, "hour", fixedTodayStartMs(), 0, fixedNow(), Filter{Project: "proj-b"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bucketByLabel(t, rows, "15:00").InputTokens; got != 0 {
		t.Errorf("15:00 桶 input = %d, want 0（s1 在 proj-a）", got)
	}
	if got := bucketByLabel(t, rows, "16:00").InputTokens; got != 500 {
		t.Errorf("16:00 桶 input = %d, want 500（s2 在 proj-b）", got)
	}
}

// TestBucket_FollowsModelFilter 断言：桶视图**跟随 model 过滤**。
func TestBucket_FollowsModelFilter(t *testing.T) {
	dbPath := setupBucketTestDB(t)
	rows, err := queryBucketSummaryAt(dbPath, "hour", fixedTodayStartMs(), 0, fixedNow(), Filter{Model: "claude-opus"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bucketByLabel(t, rows, "15:00").InputTokens; got != 0 {
		t.Errorf("15:00 桶 input = %d, want 0（s1 是 deepseek-chat）", got)
	}
	if got := bucketByLabel(t, rows, "16:00").InputTokens; got != 500 {
		t.Errorf("16:00 桶 input = %d, want 500（s2 是 claude-opus）", got)
	}
}

// TestBucket_FilterCombinesAndMatchesDetail 断言：**组合过滤**也生效，且
// 过滤后桶的 token 合计与**明细路径**（buildSessionStatsSQL）在同一过滤下
// 完全一致。
//
// **这是"口径不能分叉"的守门人**：桶与明细是两条 SQL，只要过滤条件写得不
// 一致，就会出现"表格和趋势图数字对不上"。
func TestBucket_FilterCombinesAndMatchesDetail(t *testing.T) {
	dbPath := setupBucketTestDB(t)
	f := Filter{Project: "proj", Provider: "s"} // 两个都命中（子串匹配）
	rows, err := queryBucketSummaryAt(dbPath, "hour", fixedTodayStartMs(), 0, fixedNow(), f)
	if err != nil {
		t.Fatal(err)
	}
	var bucketInput int64
	for _, r := range rows {
		bucketInput += r.InputTokens
	}

	// 明细路径：同一过滤（**注入同一个 clock** —— 否则明细的窗口起点会按真实
	// 时间算，而测试数据在 fixedNow 那天）
	q := Query{
		Project:  f.Project,
		Provider: f.Provider,
		Model:    f.Model,
		Clock:    func() time.Time { return fixedNow() },
	}
	q.Buckets = intPtr(24)
	res, err := QueryStats(dbPath, q)
	if err != nil {
		t.Fatal(err)
	}
	if res.BucketTotals == nil {
		t.Fatal("明细路径应给出桶合计")
	}
	if res.BucketTotals.InputTokens != bucketInput {
		t.Errorf("桶 input = %d, 明细桶合计 = %d —— 两条路径口径分叉了",
			bucketInput, res.BucketTotals.InputTokens)
	}
}

// intPtr 是取 int 指针的小助手（测试里要传 *int 给 Query.Buckets）。
func intPtr(v int) *int { return &v }
