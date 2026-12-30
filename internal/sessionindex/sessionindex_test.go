package sessionindex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSession 在 projectsDir/<project>/<id>.jsonl 写一段内容。
func writeSession(t *testing.T, projectsDir, project, id, content string) string {
	t.Helper()
	dir := filepath.Join(projectsDir, project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// findSession 在索引里找某个 id 的会话。
func findSession(idx *Index, id string) (Session, bool) {
	for _, s := range idx.Sessions {
		if s.ID == id {
			return s, true
		}
	}
	return Session{}, false
}

// findProject 在索引里找某个 ID 的项目。
func findProject(idx *Index, id string) (Project, bool) {
	for _, p := range idx.Projects {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

// TestIndex_ReadsCwdFromAttachmentRecord 断言 cwd 能从 `attachment` 记录里取到。
//
// 真实数据里**每个文件第一条带 cwd 的记录 100% 是 attachment**——按记录类型
// 过滤会让 cwd 永远取不到。这条用例钉住"字段级白名单"的口径。
func TestIndex_ReadsCwdFromAttachmentRecord(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "-home-u-proj", "S1",
		`{"type":"attachment","cwd":"/home/u/proj","uuid":"u1"}`+"\n")

	idx := New(dir).Index(false)
	s, ok := findSession(idx, "S1")
	if !ok {
		t.Fatalf("索引里没有 S1: %+v", idx.Sessions)
	}
	if s.Cwd != "/home/u/proj" {
		t.Errorf("cwd = %q，期望 /home/u/proj", s.Cwd)
	}
}

// TestIndex_TitleOnlyFromAITitleRecord 断言 **aiTitle 只从 ai-title 记录取**。
//
// 这是"记录类型黑名单"的落点：别的记录即便带着 aiTitle 字段也不认。
func TestIndex_TitleOnlyFromAITitleRecord(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"user","aiTitle":"不该被认","cwd":"/home/u/proj"}`+"\n")
	writeSession(t, dir, "p", "S2",
		`{"type":"ai-title","aiTitle":"正经标题","cwd":"/home/u/proj"}`+"\n")

	idx := New(dir).Index(false)

	s1, _ := findSession(idx, "S1")
	if s1.Title != "" {
		t.Errorf("非 ai-title 记录的 aiTitle 不该被取: %q", s1.Title)
	}
	s2, ok := findSession(idx, "S2")
	if !ok {
		t.Fatal("索引里没有 S2")
	}
	if s2.Title != "正经标题" {
		t.Errorf("title = %q，期望 正经标题", s2.Title)
	}
}

// TestIndex_NeverDecodesMessage 是**护栏测试**：会话内容绝不进内存/索引。
//
// 造一条带巨大 message 的 user 记录 + 一条 attachment 记录：
//   - message 的内容**不出现在索引的任何地方**
//   - cwd 仍然取得到（证明 message 是被 token 流跳过的，不是"解失败就连 cwd
//     一起丢"）
//
// 顺带把 message 写成**字符串**而不是对象——真实的 message 是对象/数组，
// 写成字符串能证明"它压根没被解进任何结构体"（解进结构体就会类型不符）。
func TestIndex_NeverDecodesMessage(t *testing.T) {
	const secret = "PROMPT-SECRET-DO-NOT-READ"
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"user","message":"`+secret+`","uuid":"u1"}`+"\n"+
			`{"type":"attachment","cwd":"/home/u/proj","uuid":"u2"}`+"\n")

	idx := New(dir).Index(false)
	s, ok := findSession(idx, "S1")
	if !ok {
		t.Fatal("索引里没有 S1")
	}
	if s.Cwd != "/home/u/proj" {
		t.Errorf("cwd = %q，期望 /home/u/proj（message 被跳过不该影响 cwd）", s.Cwd)
	}
	blob := dumpIndex(idx)
	if strings.Contains(blob, secret) {
		t.Errorf("索引里出现了会话内容: %s", blob)
	}
}

// TestIndex_MalformedLineKeepsEarlierFields 断言坏行只跳过自己。
func TestIndex_MalformedLineKeepsEarlierFields(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"attachment","cwd":"/home/u/proj"}`+"\n"+
			"not json at all\n"+
			`{"type":"ai-title","aiTitle":"坏行之后的标题"}`+"\n")

	idx := New(dir).Index(false)
	s, ok := findSession(idx, "S1")
	if !ok {
		t.Fatal("索引里没有 S1")
	}
	if s.Cwd != "/home/u/proj" {
		t.Errorf("cwd = %q，期望 /home/u/proj（坏行不该丢掉已取到的字段）", s.Cwd)
	}
	// 坏行之后的行照样处理
	if s.Title != "坏行之后的标题" {
		t.Errorf("title = %q，期望 坏行之后的标题", s.Title)
	}
}

// TestIndex_StartTimeComesFromFirstTimestampedRecord 断言「开始时间」取的是
// **第一条**带 timestamp 的记录。
//
// 真机实测：会话开头几条是 last-prompt / mode / permission-mode 这类**没有
// 时间戳**的元信息记录，第一条带 timestamp 的是第 5 条左右（那条 attachment）。
//
// 同时守住两条：
//   - 后面的记录的时间戳**不覆盖**开始时间
//   - 开始时间不会晚于文件的最后修改时间（演示数据曾经造出过这种物理上不可能
//     的组合，2026-11-30 用户指出）
func TestIndex_StartTimeComesFromFirstTimestampedRecord(t *testing.T) {
	dir := t.TempDir()
	first := "2026-11-27T03:12:27.501Z"
	last := "2026-11-27T09:00:00.000Z"
	p := filepath.Join(dir, "-home-u-proj")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"type":"last-prompt","lastPrompt":"x"}` + "\n" +
		`{"type":"mode","mode":"default"}` + "\n" +
		`{"type":"permission-mode","mode":"default"}` + "\n" +
		`{"type":"attachment","cwd":"/home/u/proj","timestamp":"` + first + `"}` + "\n" +
		`{"type":"user","message":{"content":"hi"},"timestamp":"` + last + `"}` + "\n"
	path := filepath.Join(p, "S1.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// 文件的 mtime = 最后一条记录的时间（自洽）
	mt, err := time.Parse(time.RFC3339, last)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}

	idx := New(dir).Index(false)
	s, ok := findSession(idx, "S1")
	if !ok {
		t.Fatal("索引里没有 S1")
	}
	if s.StartTime.IsZero() {
		t.Fatal("开始时间没取到")
	}
	want, _ := time.Parse(time.RFC3339, first)
	if !s.StartTime.Equal(want) {
		t.Errorf("开始时间 = %v，期望 %v（第一条带 timestamp 的记录）", s.StartTime, want)
	}
	if s.StartTime.After(s.ModTime) {
		t.Errorf("开始时间 %v 晚于最后修改 %v", s.StartTime, s.ModTime)
	}
}

// TestIndex_EmptyProjectDirectoryIsListed 断言空项目目录也产出条目。
func TestIndex_EmptyProjectDirectoryIsListed(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "-home-u-empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	idx := New(dir).Index(false)
	p, ok := findProject(idx, ProjectID("-home-u-empty"))
	if !ok {
		t.Fatalf("空项目目录没有出现在索引里: %+v", idx.Projects)
	}
	if p.SessionCount != 0 {
		t.Errorf("SessionCount = %d，期望 0", p.SessionCount)
	}
	if p.Cwd != "" {
		t.Errorf("空项目的 cwd = %q，期望空（目录名绝不作为 cwd 来源）", p.Cwd)
	}
}

// TestIndex_ProjectCwdIsMode 断言 cwd 取**众数**、并报告不同路径数。
func TestIndex_ProjectCwdIsMode(t *testing.T) {
	dir := t.TempDir()
	// /a 出现 2 次，/b 出现 1 次 → 众数是 /a
	writeSession(t, dir, "p", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	writeSession(t, dir, "p", "S2", `{"type":"attachment","cwd":"/a"}`+"\n")
	writeSession(t, dir, "p", "S3", `{"type":"attachment","cwd":"/b"}`+"\n")

	idx := New(dir).Index(false)
	p, ok := findProject(idx, ProjectID("p"))
	if !ok {
		t.Fatal("项目 p 不在索引里")
	}
	if p.Cwd != "/a" {
		t.Errorf("cwd = %q，期望 /a（众数）", p.Cwd)
	}
	if p.DistinctCwds != 2 {
		t.Errorf("DistinctCwds = %d，期望 2", p.DistinctCwds)
	}
	if p.SessionCount != 3 {
		t.Errorf("SessionCount = %d，期望 3", p.SessionCount)
	}
}

// TestIndex_ProjectCwdNeverFromDirName 断言目录名绝不当作 cwd 来源。
func TestIndex_ProjectCwdNeverFromDirName(t *testing.T) {
	dir := t.TempDir()
	// 项目目录里**没有任何会话** → cwd 只能为空（不能拿目录名顶上）。
	if err := os.MkdirAll(filepath.Join(dir, "-home-u-proj"), 0o755); err != nil {
		t.Fatal(err)
	}

	idx := New(dir).Index(false)
	p, _ := findProject(idx, ProjectID("-home-u-proj"))
	if strings.Contains(p.Cwd, "-home-u-proj") {
		t.Errorf("cwd 里出现了目录名: %q", p.Cwd)
	}
	if p.Cwd != "" {
		t.Errorf("cwd = %q，期望空串", p.Cwd)
	}
}

// TestIndex_MissingProjectsDir 断言 projects 目录不存在 → 空索引 + 标记不可用。
func TestIndex_MissingProjectsDir(t *testing.T) {
	idx := New(filepath.Join(t.TempDir(), "nope")).Index(false)
	if idx.ProjectsDirAvailable {
		t.Error("目录不存在时 ProjectsDirAvailable 应为 false")
	}
	if len(idx.Sessions) != 0 || len(idx.Projects) != 0 {
		t.Errorf("索引应为空: %+v", idx)
	}
}

// TestIndex_CachesWithinTTL 断言 TTL 内的重复请求**不重扫**。
//
// 断言方式：缓存命中返回**同一个指针**。
func TestIndex_CachesWithinTTL(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	ix := New(dir)
	first := ix.Index(false)
	second := ix.Index(false)
	if first != second {
		t.Error("TTL 内重复请求应命中缓存（返回同一个索引）")
	}
}

// TestIndex_RefreshForcesRescan 断言 force 会重扫。
func TestIndex_RefreshForcesRescan(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	ix := New(dir)
	first := ix.Index(false)
	forced := ix.Index(true)
	if first == forced {
		t.Error("force=true 应重扫（返回新的索引）")
	}
}

// TestIndex_InvalidatesOnProjectDirChange 断言**项目子目录**的 mtime 变化会
// 让缓存失效。
//
// 这是关键的一条：用户在**已有项目**里新建会话只改项目子目录的 mtime，
// 顶层 projects 目录的 mtime 不变 → 只看顶层的话新会话出不来。
func TestIndex_InvalidatesOnProjectDirChange(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	ix := New(dir)
	ix.Index(false)

	// 新建会话后强制把项目子目录的 mtime 推到一个明确不同的值（不依赖
	// 文件系统 mtime 粒度）。
	writeSession(t, dir, "p", "S2", `{"type":"attachment","cwd":"/a"}`+"\n")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, "p"), future, future); err != nil {
		t.Fatal(err)
	}

	idx := ix.Index(false)
	if _, ok := findSession(idx, "S2"); !ok {
		t.Errorf("已有项目里新增的会话应出现在下一次索引里: %+v", idx.Sessions)
	}
}

// TestIndex_Invalidate 断言显式失效。
func TestIndex_Invalidate(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	ix := New(dir)
	first := ix.Index(false)
	ix.Invalidate()
	second := ix.Index(false)
	if first == second {
		t.Error("Invalidate 后应重扫")
	}
}

// TestProjectID_IsStableAndOpaque 断言项目 ID 稳定、不可推。
func TestProjectID_IsStableAndOpaque(t *testing.T) {
	id := ProjectID("-home-u-workspace-proj")
	if !ValidProjectID(id) {
		t.Fatalf("ID %q 不是合法形态", id)
	}
	if id != ProjectID("-home-u-workspace-proj") {
		t.Error("同一目录名两次算出的 ID 应相同")
	}
	if id == ProjectID("-home-u-workspace-other") {
		t.Error("不同目录名的 ID 应不同")
	}
	// 不可推：ID 里不含目录名的任何片段
	if strings.Contains(id, "home") || strings.Contains(id, "proj") {
		t.Errorf("ID %q 泄露了目录名", id)
	}
}

// TestResolveProjectDir 断言 ID 能反查回目录，且只认真目录。
func TestResolveProjectDir(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "-home-u-proj")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	// 一个指向外部的符号链接：形态合法但**不是真目录** → 必须拒。
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "-home-u-link")); err != nil {
		t.Skipf("建不了符号链接: %v", err)
	}

	got, ok := ResolveProjectDir(dir, ProjectID("-home-u-proj"))
	if !ok || got != real {
		t.Errorf("反查失败: %q %v", got, ok)
	}
	if _, ok := ResolveProjectDir(dir, "nothex!!"); ok {
		t.Error("非法形态的 ID 不该被接受")
	}
	if _, ok := ResolveProjectDir(dir, ProjectID("-home-u-link")); ok {
		t.Error("符号链接目录不该被接受")
	}
}

// TestValidSessionID 断言 session id 的形态校验。
func TestValidSessionID(t *testing.T) {
	ok := []string{"d36e0f1a-2b3c-4d5e-8f90-abcdef123456", "abc123"}
	for _, id := range ok {
		if !ValidSessionID(id) {
			t.Errorf("%q 应是合法 session id", id)
		}
	}
	bad := []string{"", "..", "../etc/passwd", "a/b", `a\b`, "C:foo", "..foo", " x", "x "}
	for _, id := range bad {
		if ValidSessionID(id) {
			t.Errorf("%q 不该是合法 session id", id)
		}
	}
}

// ---------------------------------------------------------------------------
// 用量（cost-state）
// ---------------------------------------------------------------------------

// TestIndex_UsageSumsAcrossModels 断言一条 cost-state 记录的 modelUsage 按模型求和。
func TestIndex_UsageSumsAcrossModels(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"cost-state","sessionId":"S1","startTime":1000,"totalCostUSD":9.9,`+
			`"modelUsage":{"m1":{"inputTokens":10,"outputTokens":2,"cacheReadInputTokens":3,"cacheCreationInputTokens":1,"costUSD":1.5},`+
			`"m2":{"inputTokens":20,"outputTokens":4,"cacheReadInputTokens":6,"cacheCreationInputTokens":2,"costUSD":2.5}}}`+"\n")

	idx := New(dir).Index(false)
	s, ok := findSession(idx, "S1")
	if !ok {
		t.Fatal("索引里没有 S1")
	}
	if s.Usage == nil {
		t.Fatal("Usage 不该为 nil")
	}
	want := Usage{Input: 30, Output: 6, CacheRead: 9, CacheCreation: 3}
	if *s.Usage != want {
		t.Errorf("Usage = %+v，期望 %+v", *s.Usage, want)
	}
}

// TestIndex_UsageAggregatesSegments 断言不同 startTime 的分段求和。
func TestIndex_UsageAggregatesSegments(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":10,"outputTokens":1,"cacheReadInputTokens":100,"cacheCreationInputTokens":0}}}`+"\n"+
			`{"type":"cost-state","startTime":2000,"modelUsage":{"m":{"inputTokens":20,"outputTokens":2,"cacheReadInputTokens":200,"cacheCreationInputTokens":5}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage == nil {
		t.Fatal("Usage 不该为 nil")
	}
	want := Usage{Input: 30, Output: 3, CacheRead: 300, CacheCreation: 5}
	if *s.Usage != want {
		t.Errorf("Usage = %+v，期望 %+v", *s.Usage, want)
	}
}

// TestIndex_UsageRepeatedSnapshotCountsOnce 断言同一 startTime 的多条快照只算一次（取最后一条）。
func TestIndex_UsageRepeatedSnapshotCountsOnce(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":10,"outputTokens":1,"cacheReadInputTokens":100,"cacheCreationInputTokens":0}}}`+"\n"+
			`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":15,"outputTokens":3,"cacheReadInputTokens":150,"cacheCreationInputTokens":1}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage == nil {
		t.Fatal("Usage 不该为 nil")
	}
	want := Usage{Input: 15, Output: 3, CacheRead: 150, CacheCreation: 1}
	if *s.Usage != want {
		t.Errorf("Usage = %+v，期望最后一条快照 %+v（不是相加）", *s.Usage, want)
	}
}

// TestIndex_UsageNilWithoutCostState 断言没有 cost-state 时 Usage 为 nil，
// 且 assistant message 的 usage 字段不被用来推算。
func TestIndex_UsageNilWithoutCostState(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":5,"cache_creation_input_tokens":0}}}`+"\n"+
			`{"type":"attachment","cwd":"/home/u/proj"}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage != nil {
		t.Errorf("没有 cost-state 时 Usage 应为 nil，实际 %+v", *s.Usage)
	}
	if s.Cwd != "/home/u/proj" {
		t.Errorf("cwd = %q，期望 /home/u/proj", s.Cwd)
	}
}

// TestIndex_UsageZeroCostStateIsNotNil 断言全零 cost-state 仍算「有数据」。
func TestIndex_UsageZeroCostStateIsNotNil(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":0,"outputTokens":0,"cacheReadInputTokens":0,"cacheCreationInputTokens":0}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage == nil {
		t.Fatal("全零 cost-state 的 Usage 不该为 nil")
	}
	if *s.Usage != (Usage{}) {
		t.Errorf("Usage = %+v，期望全零", *s.Usage)
	}
}

// TestIndex_UsageIgnoresNonCostStateRecord 断言非 cost-state 记录带 modelUsage 也不参与累计。
func TestIndex_UsageIgnoresNonCostStateRecord(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"assistant","modelUsage":{"m":{"inputTokens":999,"outputTokens":999,"cacheReadInputTokens":999,"cacheCreationInputTokens":999}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage != nil {
		t.Errorf("非 cost-state 记录的 modelUsage 不该被算入，实际 %+v", *s.Usage)
	}
}

// TestIndex_UsageAfterTitleStillScanned 断言标题命中后仍继续扫到文件尾找 cost-state。
func TestIndex_UsageAfterTitleStillScanned(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"ai-title","aiTitle":"标题"}`+"\n"+
			`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":7,"outputTokens":8,"cacheReadInputTokens":9,"cacheCreationInputTokens":10}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Title != "标题" {
		t.Errorf("title = %q，期望 标题", s.Title)
	}
	if s.Usage == nil {
		t.Fatal("标题命中后仍应继续读到 cost-state")
	}
	want := Usage{Input: 7, Output: 8, CacheRead: 9, CacheCreation: 10}
	if *s.Usage != want {
		t.Errorf("Usage = %+v，期望 %+v", *s.Usage, want)
	}
}

// TestIndex_UsageMissingStartTimeAccumulates 断言 startTime 缺失或类型不对时
// 不共用 key 0 互相覆盖，而是各自计入（累加）。
func TestIndex_UsageMissingStartTimeAccumulates(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"cost-state","modelUsage":{"m":{"inputTokens":10,"outputTokens":1,"cacheReadInputTokens":100,"cacheCreationInputTokens":0}}}`+"\n"+
			`{"type":"cost-state","startTime":"not-a-number","modelUsage":{"m":{"inputTokens":20,"outputTokens":2,"cacheReadInputTokens":200,"cacheCreationInputTokens":0}}}`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Usage == nil {
		t.Fatal("Usage 不该为 nil")
	}
	want := Usage{Input: 30, Output: 3, CacheRead: 300, CacheCreation: 0}
	if *s.Usage != want {
		t.Errorf("Usage = %+v，期望 %+v（缺失 startTime 的记录应累加而不是覆盖）", *s.Usage, want)
	}
}

// TestIndex_MalformedCostStateKeepsMetadata 断言坏 cost-state 行不影响已取到的元数据。
func TestIndex_MalformedCostStateKeepsMetadata(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "p", "S1",
		`{"type":"attachment","cwd":"/home/u/proj"}`+"\n"+
			`{"type":"cost-state","modelUsage":`+"\n")

	idx := New(dir).Index(false)
	s, _ := findSession(idx, "S1")
	if s.Cwd != "/home/u/proj" {
		t.Errorf("cwd = %q，期望 /home/u/proj", s.Cwd)
	}
}

// dumpIndex 把索引拍成字符串（用来断言"内容没进索引"）。
func dumpIndex(idx *Index) string {
	var b strings.Builder
	for _, s := range idx.Sessions {
		b.WriteString(s.ID + "|" + s.Cwd + "|" + s.Title + "|")
	}
	for _, p := range idx.Projects {
		b.WriteString(p.ID + "|" + p.Cwd + "|")
	}
	return b.String()
}
