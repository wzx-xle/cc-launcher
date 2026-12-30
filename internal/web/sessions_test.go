package web

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-launcher/internal/sessionindex"
)

// projectDirName 是测试里用的项目目录名。
//
// 它长得像真实的编码目录名（含用户名），用来断言**它绝不出现在响应里**。
const projectDirName = "-home-user-workspace-demo"

// writeSessionFile 造一个会话记录文件。
func (e *consoleEnv) writeSessionFile(t *testing.T, project, id, content string) string {
	t.Helper()
	dir := filepath.Join(e.projectsDir, project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// getSessions 拉一次会话索引。
func (e *consoleEnv) getSessions(t *testing.T, query string) sessionsResponse {
	t.Helper()
	path := "/api/sessions"
	if query != "" {
		path += "?" + query
	}
	resp, body := e.do(t, http.MethodGet, path, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var out sessionsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	return out
}

// ---------------------------------------------------------------------------
// 列表
// ---------------------------------------------------------------------------

// TestAPISessions_ListsSessions 断言会话索引被列出来，字段名符合 spec。
func TestAPISessions_ListsSessions(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/srv/proj"}`+"\n")

	out := e.getSessions(t, "")
	if !out.ProjectsDirAvailable {
		t.Error("会话目录存在时 projects_dir_available 应为 true")
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("会话数 = %d，期望 1: %+v", len(out.Sessions), out.Sessions)
	}
	s := out.Sessions[0]
	if s.ID != "S1" {
		t.Errorf("id = %q", s.ID)
	}
	if s.Project != sessionindex.ProjectID(projectDirName) {
		t.Errorf("project = %q，期望不透明 ID %q", s.Project, sessionindex.ProjectID(projectDirName))
	}
	if s.Size != 40 {
		t.Errorf("size = %d，期望 40", s.Size)
	}
	if _, err := time.Parse(time.RFC3339, s.ModTime); err != nil {
		t.Errorf("mod_time 不是 RFC 3339: %q", s.ModTime)
	}
	if len(out.Projects) != 1 || out.Projects[0].SessionCount != 1 {
		t.Errorf("项目列表不对: %+v", out.Projects)
	}
}

// TestAPISessions_FieldNames 断言响应里的字段名与 spec 一致 —— **恰好一致**。
//
// spec: "An entry MUST NOT carry any field other than `id`, `cwd`, `title`,
// `size`, `mod_time`, `start_time` and `project`" —— 字段名变了就是 breaking change。
//
// **双向断言**：既查「该有的有」，也查「不该有的没有」。
//
// # 为什么必须解析原始 body，不能用 sessionsResponse struct
//
// `encoding/json` 把 struct 里没有的字段**静默丢掉** —— 用 struct 断言的话，
// 实现多报一个字段，测试照样绿。**这正是 `start_time` 那次漏账没被发现的根因**：
// spec 的字段名清单漏了它、抄 spec 的断言也跟着漏了，而断言是单向的。
func TestAPISessions_FieldNames(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/srv/proj"}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}

	// 白名单 = spec 的字段名清单。顺序固定，错误信息才稳定。
	want := []string{"id", "cwd", "title", "size", "mod_time", "start_time", "project", "usage"}
	wantSet := make(map[string]bool, len(want))
	for _, k := range want {
		wantSet[k] = true
	}

	// **解析原始 body**（不用 struct —— 见上面的注释）。
	var out struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	if len(out.Sessions) == 0 {
		t.Fatalf("响应里没有会话：%s", body)
	}

	for i, s := range out.Sessions {
		got := make(map[string]bool, len(s))
		for k := range s {
			got[k] = true
		}
		for _, k := range want {
			if !got[k] {
				t.Errorf("会话 %d 缺少字段 %q —— spec 说响应必须有 %v", i, k, want)
			}
		}
		for k := range got {
			if !wantSet[k] {
				t.Errorf("会话 %d 出现清单外的字段 %q —— spec 说响应只能有 %v", i, k, want)
			}
		}
	}
}

// TestAPISessions_Usage 断言 `usage` 的字段名、分段聚合与缓存占比口径。
func TestAPISessions_Usage(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1",
		`{"type":"attachment","cwd":"/srv/proj"}`+"\n"+
			// 同一 startTime 的两条快照：只取最后一条（100/100/600/100，total 900）
			`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":50,"outputTokens":50,"cacheReadInputTokens":300,"cacheCreationInputTokens":50}}}`+"\n"+
			`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":100,"outputTokens":100,"cacheReadInputTokens":600,"cacheCreationInputTokens":100}}}`+"\n"+
			// 不同 startTime 的第二段：100/100/100/0（total 300）
			`{"type":"cost-state","startTime":2000,"modelUsage":{"m":{"inputTokens":100,"outputTokens":100,"cacheReadInputTokens":100,"cacheCreationInputTokens":0}}}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var out struct {
		Sessions []struct {
			ID    string         `json:"id"`
			Usage map[string]any `json:"usage"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("会话数 = %d，期望 1", len(out.Sessions))
	}
	u := out.Sessions[0].Usage
	if u == nil {
		t.Fatalf("usage 不该为 null: %s", body)
	}
	wantKeys := []string{"total", "input", "output", "cache_read", "cache_creation", "cache_ratio"}
	if len(u) != len(wantKeys) {
		t.Errorf("usage 字段数 = %d，期望 %d：%v", len(u), len(wantKeys), u)
	}
	for _, k := range wantKeys {
		if _, ok := u[k]; !ok {
			t.Errorf("usage 缺少字段 %q：%v", k, u)
		}
	}
	checkNum := func(key string, want float64) {
		t.Helper()
		got, ok := u[key].(float64)
		if !ok {
			t.Errorf("usage.%s 不是数字: %v", key, u[key])
			return
		}
		if got != want {
			t.Errorf("usage.%s = %v，期望 %v", key, got, want)
		}
	}
	checkNum("input", 200)
	checkNum("output", 200)
	checkNum("cache_read", 700)
	checkNum("cache_creation", 100)
	checkNum("total", 1200)
	ratio, ok := u["cache_ratio"].(float64)
	if !ok {
		t.Fatalf("usage.cache_ratio 不是数字: %v", u["cache_ratio"])
	}
	if math.Abs(ratio-800.0/1200.0) > 1e-9 {
		t.Errorf("usage.cache_ratio = %v，期望 %v", ratio, 800.0/1200.0)
	}
}

// TestAPISessions_UsageNullAndZero 断言没有 cost-state → usage 为 null（字段仍在），
// 全零 cost-state → 对象全零且 cache_ratio 为 null。
func TestAPISessions_UsageNullAndZero(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "NONE",
		`{"type":"attachment","cwd":"/srv/proj"}`+"\n"+
			`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":2,"cache_creation_input_tokens":0}}}`+"\n")
	e.writeSessionFile(t, projectDirName, "ZERO",
		`{"type":"cost-state","startTime":1000,"modelUsage":{"m":{"inputTokens":0,"outputTokens":0,"cacheReadInputTokens":0,"cacheCreationInputTokens":0}}}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var out struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	byID := map[string]map[string]any{}
	for _, s := range out.Sessions {
		byID[s["id"].(string)] = s
	}
	none, ok := byID["NONE"]
	if !ok {
		t.Fatalf("没有 NONE 会话：%s", body)
	}
	v, present := none["usage"]
	if !present {
		t.Errorf("NONE 缺少 usage 字段：%v", none)
	}
	if v != nil {
		t.Errorf("没有 cost-state 时 usage 应为 null，实际 %v", v)
	}

	zero, ok := byID["ZERO"]
	if !ok {
		t.Fatalf("没有 ZERO 会话：%s", body)
	}
	zu, ok := zero["usage"].(map[string]any)
	if !ok {
		t.Fatalf("全零 cost-state 的 usage 应为对象，实际 %v", zero["usage"])
	}
	if zu["total"].(float64) != 0 {
		t.Errorf("total = %v，期望 0", zu["total"])
	}
	if zu["cache_ratio"] != nil {
		t.Errorf("total=0 时 cache_ratio 应为 null，实际 %v", zu["cache_ratio"])
	}
}

// TestAPISessions_StartTime 断言 `start_time` 的来源与格式。
//
// spec: "The `start_time` field MUST carry the timestamp of the first record of
// the session that carries a `timestamp` field, and MUST report it in RFC 3339 form."
//
// 取的是**第一条带 timestamp 的记录**的时间 —— 不是第一条记录的时间，也不是
// 文件的 mtime（mtime 会被恢复操作改写，见 trash 的 mtime 保留修复）。
func TestAPISessions_StartTime(t *testing.T) {
	e := newConsoleServer(t)
	// 前两条是无时间戳的元信息记录（实测真实数据里前几条是 `last-prompt` /
	// `mode` / `permission-mode` 这类），带 timestamp 的在第 3 条。
	e.writeSessionFile(t, projectDirName, "S1",
		`{"type":"last-prompt"}`+"\n"+
			`{"type":"mode","mode":"default"}`+"\n"+
			`{"type":"attachment","cwd":"/srv/proj","timestamp":"2026-11-20T08:00:00Z"}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}
	var out struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("会话数 = %d，期望 1: %s", len(out.Sessions), body)
	}
	s := out.Sessions[0]

	st, _ := s["start_time"].(string)
	if st != "2026-11-20T08:00:00Z" {
		t.Errorf("start_time = %q，期望 %q（第一条带 timestamp 的记录）", st, "2026-11-20T08:00:00Z")
	}
	if _, err := time.Parse(time.RFC3339, st); err != nil {
		t.Errorf("start_time 不是 RFC 3339: %q", st)
	}
	// 开始时间晚于最后修改是物理上不可能的组合。
	mt, _ := s["mod_time"].(string)
	t1, err1 := time.Parse(time.RFC3339, st)
	t2, err2 := time.Parse(time.RFC3339, mt)
	if err1 == nil && err2 == nil && t1.After(t2) {
		t.Errorf("start_time %v 晚于 mod_time %v", t1, t2)
	}
}

// TestAPISessions_StartTimeEmpty 断言没有 timestamp 的会话：`start_time` 报**空串**，
// 且**字段存在**（不是省略）。
//
// spec: "A session carrying no such record MUST report an empty `start_time`
// rather than omitting the field, so that the set of fields of an entry never varies."
func TestAPISessions_StartTimeEmpty(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/srv/proj"}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}
	var out struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, body)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("会话数 = %d，期望 1: %s", len(out.Sessions), body)
	}
	s := out.Sessions[0]

	v, ok := s["start_time"]
	if !ok {
		t.Fatalf("响应里没有 start_time 字段（应报空串而不是省略）：%s", body)
	}
	if v != "" {
		t.Errorf("start_time = %v，期望空串", v)
	}
}

// TestAPISessions_MissingProjectsDir 断言会话目录不存在 → 空列表 + 标记不可用。
func TestAPISessions_MissingProjectsDir(t *testing.T) {
	e := newConsoleServer(t)
	// 删掉 projects 目录
	if err := os.RemoveAll(e.projectsDir); err != nil {
		t.Fatal(err)
	}
	out := e.getSessions(t, "")
	if out.ProjectsDirAvailable {
		t.Error("目录不存在时 projects_dir_available 应为 false")
	}
	if len(out.Sessions) != 0 {
		t.Errorf("会话应为空: %+v", out.Sessions)
	}
}

// TestAPISessions_Sort 断言 sort 参数生效。
func TestAPISessions_Sort(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.writeSessionFile(t, projectDirName, "S2", `{"type":"attachment","cwd":"/b"}`+"\n")
	// 让 S2 更大
	big := strings.Repeat("x", 500)
	e.writeSessionFile(t, projectDirName, "S2", `{"type":"attachment","cwd":"/b","pad":"`+big+`"}`+"\n")

	out := e.getSessions(t, "sort=size")
	if len(out.Sessions) != 2 {
		t.Fatalf("会话数 = %d", len(out.Sessions))
	}
	if out.Sessions[0].Size < out.Sessions[1].Size {
		t.Errorf("sort=size 应按体积倒序: %+v", out.Sessions)
	}
}

// TestAPISessions_RefreshForcesRescan 断言 refresh=1 触发重扫。
func TestAPISessions_RefreshForcesRescan(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.getSessions(t, "")
	e.writeSessionFile(t, projectDirName, "S2", `{"type":"attachment","cwd":"/a"}`+"\n")
	out := e.getSessions(t, "refresh=1")
	if len(out.Sessions) != 2 {
		t.Errorf("refresh 后应看到 2 个会话: %+v", out.Sessions)
	}
}

// ---------------------------------------------------------------------------
// 脱敏（护栏）
// ---------------------------------------------------------------------------

// TestAPISessions_NoProjectDirNameInResponse 是**护栏测试**：
// 响应里**不含任何项目目录名**。
//
// 项目目录名是编码后的绝对路径（含用户名）——比脱敏后的 cwd 泄露更多。
func TestAPISessions_NoProjectDirNameInResponse(t *testing.T) {
	e := newConsoleServer(t)
	// cwd 落在 HOME 下 → 脱敏成 ~/work/demo（**不含**项目目录名）。
	cwd := filepath.Join(e.dir, "work", "demo")
	e.writeSessionFile(t, projectDirName, "S1",
		`{"type":"attachment","cwd":"`+filepath.ToSlash(cwd)+`"}`+"\n")

	resp, body := e.do(t, http.MethodGet, "/api/sessions", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}
	if strings.Contains(string(body), projectDirName) {
		t.Errorf("响应里出现了项目目录名 %q：%s", projectDirName, body)
	}
	// cwd 应脱敏成 ~/...
	if !strings.Contains(string(body), `"cwd":"~/work/demo"`) {
		t.Errorf("cwd 应脱敏成 ~/work/demo：%s", body)
	}
}

// TestAPISessionsTrash_NoAbsolutePathInResponse 是**护栏测试**：
// 回收站响应里**不含绝对路径**，也**不含项目目录名**。
//
// 回收站是**另一个 endpoint** —— spec 原来的脱敏 requirement 只覆盖
// "session endpoint 报的工作目录"，回收站不在覆盖范围内 → 真实漏洞。
//
// **原路径整个不进响应**（spec：the original path MUST NOT appear in a
// response）：它是编码后的绝对路径
// （`~/.claude/projects/-home-user-workspace-proj/S1.jsonl`），**里面含项目
// 目录名 → 含用户名**。只过 pathutil.Shorten **挡不住**——Shorten 只去掉
// home 前缀，编码后的目录名还在路径里。响应里报的是**工作目录**。
func TestAPISessionsTrash_NoAbsolutePathInResponse(t *testing.T) {
	e := newConsoleServer(t)
	cwd := filepath.Join(e.dir, "work", "demo")
	record := e.writeSessionFile(t, projectDirName, "S1",
		`{"type":"attachment","cwd":"`+filepath.ToSlash(cwd)+`"}`+"\n")

	pid := sessionindex.ProjectID(projectDirName)
	resp, body := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("删除失败: %d %s", resp.StatusCode, body)
	}

	resp, body = e.do(t, http.MethodGet, "/api/sessions/trash", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}
	if strings.Contains(string(body), e.dir) {
		t.Errorf("回收站响应里出现了绝对路径：%s", body)
	}
	if strings.Contains(string(body), record) {
		t.Errorf("回收站响应里出现了原路径：%s", body)
	}
	// **项目目录名也不该出现**（它含用户名）。
	if strings.Contains(string(body), projectDirName) {
		t.Errorf("回收站响应里出现了项目目录名 %q：%s", projectDirName, body)
	}
	// 报的是脱敏后的工作目录
	if !strings.Contains(string(body), `"cwd":"~/work/demo"`) {
		t.Errorf("回收站响应应报脱敏后的工作目录：%s", body)
	}
}

// ---------------------------------------------------------------------------
// 删除
// ---------------------------------------------------------------------------

// TestAPISessionDelete_MovesToTrash 断言删会话 → 文件进回收站、原处清空。
func TestAPISessionDelete_MovesToTrash(t *testing.T) {
	e := newConsoleServer(t)
	record := e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	// 附属目录
	companion := filepath.Join(e.projectsDir, projectDirName, "S1")
	if err := os.MkdirAll(companion, 0o755); err != nil {
		t.Fatal(err)
	}

	pid := sessionindex.ProjectID(projectDirName)
	resp, body := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var del deleteResponse
	if err := json.Unmarshal(body, &del); err != nil {
		t.Fatal(err)
	}
	if del.Deleted != 1 {
		t.Errorf("deleted = %d，期望 1", del.Deleted)
	}
	if del.Bytes <= 0 {
		t.Errorf("bytes = %d，期望 > 0", del.Bytes)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("记录文件应被搬走: %v", err)
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Errorf("附属目录应被搬走: %v", err)
	}
	// 回收站里出现条目
	entries, err := os.ReadDir(e.trashDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("回收站条目数 = %d，期望 1", len(entries))
	}
	// 索引缓存失效 → 会话不再出现
	out := e.getSessions(t, "")
	if len(out.Sessions) != 0 {
		t.Errorf("删除后索引应失效: %+v", out.Sessions)
	}
}

// TestAPISessionDelete_TraversalRejected 断言路径穿越 → 404 且不碰文件系统。
func TestAPISessionDelete_TraversalRejected(t *testing.T) {
	e := newConsoleServer(t)
	pid := sessionindex.ProjectID(projectDirName)

	for _, bad := range []string{
		"..%2F..%2Fetc%2Fpasswd",
		"..",
		"a%2Fb",
		`a%5Cb`,
		"C%3Afoo",
	} {
		resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/"+bad, nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("session id %q 状态 = %d，期望 404", bad, resp.StatusCode)
		}
	}
}

// TestAPIProjectDelete_InvalidIDRejected 断言非法形态的项目 ID → 404。
func TestAPIProjectDelete_InvalidIDRejected(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	for _, bad := range []string{"nothex!!", "ABCDEF12", "abc", "abcdef123", "..%2F.."} {
		resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+bad, nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("项目 ID %q 状态 = %d，期望 404", bad, resp.StatusCode)
		}
	}
	// 文件还在
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, "S1.jsonl")); err != nil {
		t.Errorf("不该动会话目录里的文件: %v", err)
	}
}

// TestAPIProjectDelete_MovesWholeProject 断言整项目删除（含 memory/）。
func TestAPIProjectDelete_MovesWholeProject(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.writeSessionFile(t, projectDirName, "S2", `{"type":"attachment","cwd":"/a"}`+"\n")
	memDir := filepath.Join(e.projectsDir, projectDirName, "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "note.md"), []byte("记忆"), 0o644); err != nil {
		t.Fatal(err)
	}

	pid := sessionindex.ProjectID(projectDirName)
	resp, body := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var del deleteResponse
	if err := json.Unmarshal(body, &del); err != nil {
		t.Fatal(err)
	}
	if del.Deleted != 2 {
		t.Errorf("deleted = %d，期望 2", del.Deleted)
	}
	// 项目目录整体没了
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName)); !os.IsNotExist(err) {
		t.Errorf("项目目录应被搬走: %v", err)
	}
	// 回收站里能看到 memory
	out := e.getSessions(t, "")
	_ = out
	entries, err := os.ReadDir(e.trashDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("回收站条目数 = %d，期望 1", len(entries))
	}
	found := false
	_ = filepath.Walk(filepath.Join(e.trashDir, entries[0].Name()), func(p string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Name() == "note.md" {
			found = true
		}
		return nil
	})
	if !found {
		t.Error("memory 文件应随项目进回收站")
	}
}

// TestAPISessionsPrune_DeletesOldOnly 断言阈值删只删够旧的。
func TestAPISessionsPrune_DeletesOldOnly(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "old", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.writeSessionFile(t, projectDirName, "new", `{"type":"attachment","cwd":"/a"}`+"\n")

	// 把 old 的 mtime 推到 30 天前
	oldPath := filepath.Join(e.projectsDir, projectDirName, "old.jsonl")
	past := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, past, past); err != nil {
		t.Fatal(err)
	}

	resp, body := e.do(t, http.MethodPost, "/api/sessions/prune", map[string]int{"days": 7}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var pr pruneResponse
	if err := json.Unmarshal(body, &pr); err != nil {
		t.Fatal(err)
	}
	if pr.Deleted != 1 || pr.Failed != 0 {
		t.Errorf("prune 结果不对: %+v", pr)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Errorf("旧的应被删: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, "new.jsonl")); err != nil {
		t.Errorf("新的不该被删: %v", err)
	}
}

// TestAPISessionsPrune_RejectsZeroDays 断言 days < 1 → 400 且不删任何东西。
func TestAPISessionsPrune_RejectsZeroDays(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	for _, days := range []int{0, -1} {
		resp, _ := e.do(t, http.MethodPost, "/api/sessions/prune", map[string]int{"days": days}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("days=%d 状态 = %d，期望 400", days, resp.StatusCode)
		}
	}
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, "S1.jsonl")); err != nil {
		t.Errorf("不该删任何东西: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 回收站
// ---------------------------------------------------------------------------

// TestAPISessionsTrash_Restore 断言恢复把文件放回原处。
func TestAPISessionsTrash_Restore(t *testing.T) {
	e := newConsoleServer(t)
	record := e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	pid := sessionindex.ProjectID(projectDirName)
	resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("删除失败: %d", resp.StatusCode)
	}

	// 取条目 id
	resp, body := e.do(t, http.MethodGet, "/api/sessions/trash", nil, nil)
	var tr trashResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Count != 1 {
		t.Fatalf("回收站条目数 = %d，期望 1", tr.Count)
	}

	resp, body = e.do(t, http.MethodPost, "/api/sessions/trash/"+tr.Entries[0].ID+"/restore", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("恢复失败: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(record); err != nil {
		t.Errorf("记录文件没恢复: %v", err)
	}
}

// TestAPISessionsTrash_Empty 断言"立即清空"。
func TestAPISessionsTrash_Empty(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	pid := sessionindex.ProjectID(projectDirName)
	e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)

	resp, body := e.do(t, http.MethodDelete, "/api/sessions/trash", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var out map[string]int
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out["removed"] != 1 {
		t.Errorf("removed = %d，期望 1", out["removed"])
	}
	entries, err := os.ReadDir(e.trashDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("回收站应为空: %+v", entries)
	}
}

// ---------------------------------------------------------------------------
// CSRF 闸
// ---------------------------------------------------------------------------

// TestAPISessions_WriteGuarded 断言写接口受 CSRF 闸约束。
func TestAPISessions_WriteGuarded(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	pid := sessionindex.ProjectID(projectDirName)

	// 非 JSON content-type → 415
	resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil,
		map[string]string{"Content-Type": "text/plain"})
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("状态 = %d，期望 415", resp.StatusCode)
	}

	// 跨源 → 403
	resp, _ = e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil,
		map[string]string{"Origin": "http://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("状态 = %d，期望 403", resp.StatusCode)
	}

	// 文件还在
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, "S1.jsonl")); err != nil {
		t.Errorf("被拒的请求不该动文件: %v", err)
	}
}

// TestAPISessions_DeleteFailureKeepsIndex 断言**删除失败时索引不变**。
func TestAPISessions_DeleteFailureKeepsIndex(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	// 把回收站目录变成一个文件 → 回收站不可用 → 删除失败
	if err := os.RemoveAll(e.trashDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.trashDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	pid := sessionindex.ProjectID(projectDirName)
	resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)
	if resp.StatusCode == http.StatusOK {
		t.Error("回收站不可用时删除不该成功")
	}
	// 索引里还在
	out := e.getSessions(t, "")
	if len(out.Sessions) != 1 {
		t.Errorf("删除失败后索引应不变: %+v", out.Sessions)
	}
}

// TestAPISessions_FullChain 断言**全链路**：列 → 删 → 回收站有 → 恢复 → 又有了。
//
// 这是 design.md 里"手工验证"那条的**可重复版本** —— 手工点一遍只能验一次，
// 钉成用例才能守住。
func TestAPISessions_FullChain(t *testing.T) {
	e := newConsoleServer(t)
	record := e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	pid := sessionindex.ProjectID(projectDirName)

	// 1) 列得出来
	out := e.getSessions(t, "")
	if len(out.Sessions) != 1 || out.Sessions[0].Project != pid {
		t.Fatalf("列不出来: %+v", out.Sessions)
	}

	// 2) 删 → 文件没了
	resp, _ := e.do(t, http.MethodDelete, "/api/sessions/p/"+pid+"/S1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("删除失败: %d", resp.StatusCode)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("记录文件应被搬走: %v", err)
	}
	out = e.getSessions(t, "")
	if len(out.Sessions) != 0 {
		t.Fatalf("删完索引里不该还有: %+v", out.Sessions)
	}

	// 3) 回收站里有
	resp, body := e.do(t, http.MethodGet, "/api/sessions/trash", nil, nil)
	var tr trashResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Count != 1 || !tr.Entries[0].Valid {
		t.Fatalf("回收站条目不对: %+v", tr)
	}

	// 4) 恢复 → 文件回来了
	resp, body = e.do(t, http.MethodPost, "/api/sessions/trash/"+tr.Entries[0].ID+"/restore", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("恢复失败: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("记录文件没恢复: %v", err)
	}
	out = e.getSessions(t, "")
	if len(out.Sessions) != 1 {
		t.Fatalf("恢复后索引里该有: %+v", out.Sessions)
	}
}

// TestProjectID_StableAcrossRequests 断言**项目 ID 稳定**。
//
// 两次独立请求（中间无目录增删）→ ID 相同；新增/删除项目 → 其余项目的 ID
// **不变**。
//
// 这是"哈希派生 → 天然满足"的性质，但**必须有用例钉住**：哪天有人把 ID 改成
// 序号（扫描顺序派生），目录一增删，页面上所有项目的 ID 就全变了 —— 用户
// 刚拿到的删除链接立刻失效。
func TestProjectID_StableAcrossRequests(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, "-home-u-a", "S1", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.writeSessionFile(t, "-home-u-b", "S2", `{"type":"attachment","cwd":"/b"}`+"\n")

	ids := func() map[string]string {
		out := e.getSessions(t, "")
		m := map[string]string{}
		for _, p := range out.Projects {
			m[p.ID] = p.Cwd
		}
		return m
	}

	first := ids()
	if len(first) != 2 {
		t.Fatalf("项目数 = %d，期望 2: %+v", len(first), first)
	}
	// 记下两个项目各自的 ID 与 cwd（后面拿它们比）
	idA, idB := "", ""
	for id, cwd := range first {
		if cwd == "/a" {
			idA = id
		}
		if cwd == "/b" {
			idB = id
		}
	}
	if idA == "" || idB == "" {
		t.Fatalf("没拿到两个项目的 ID: %+v", first)
	}

	// 第二次请求：ID 必须一样
	second := ids()
	if second[idA] != "/a" || second[idB] != "/b" {
		t.Errorf("两次请求的项目 ID 不一致: %+v vs %+v", first, second)
	}

	// 新增一个项目 → 原有项目的 ID 不变
	e.writeSessionFile(t, "-home-u-c", "S3", `{"type":"attachment","cwd":"/c"}`+"\n")
	third := ids()
	if third[idA] != "/a" || third[idB] != "/b" {
		t.Errorf("新增项目后原有项目的 ID 变了: %+v → %+v", second, third)
	}

	// 删掉一个项目 → 其余项目的 ID 不变
	if err := os.RemoveAll(filepath.Join(e.projectsDir, "-home-u-a")); err != nil {
		t.Fatal(err)
	}
	fourth := ids()
	if len(fourth) != 2 {
		t.Fatalf("项目数 = %d，期望 2: %+v", len(fourth), fourth)
	}
	if fourth[idB] != "/b" {
		t.Errorf("删除项目后其余项目的 ID 变了: %+v → %+v", third, fourth)
	}
}

// ---------------------------------------------------------------------------
// 阈值删除的护栏与预演
// ---------------------------------------------------------------------------

// TestAPISessionsPrune_RejectsTooManyDays 断言 days 越界 → 400 且**什么都没删**。
//
// **这条是护栏，不是格式检查**：`days` 原来没有上限，而 cutoff 的换算
// `time.Duration(days) * 24 * time.Hour` 在 days 极大时会**运行期静默溢出**
// （body.Days 是变量，编译期不拦）——实测 days=100000 时 cutoff 落到 1753 年，
// 于是**一个 POST 删光全部历史会话**。
//
// 这里把会删光的几个值都钉住：它们必须被 400 拦下，且会话文件原封不动。
func TestAPISessionsPrune_RejectsTooManyDays(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	// 这些值在旧实现下会「删光全部会话」。
	for _, days := range []int{3651, 100000, 2147483647, 1000000000} {
		resp, _ := e.do(t, http.MethodPost, "/api/sessions/prune", map[string]int{"days": days}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("days=%d 状态 = %d，期望 400", days, resp.StatusCode)
		}
	}
	if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, "S1.jsonl")); err != nil {
		t.Errorf("不该删任何东西: %v", err)
	}
}

// TestAPISessionsPrune_AcceptsMaxDays 断言上界本身是合法的（别把 3650 也拒了）。
func TestAPISessionsPrune_AcceptsMaxDays(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "S1", `{"type":"attachment","cwd":"/a"}`+"\n")

	resp, body := e.do(t, http.MethodPost, "/api/sessions/prune", map[string]int{"days": 3650}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("days=3650 状态 = %d，期望 200，body = %s", resp.StatusCode, body)
	}
}

// TestAPISessionsPrune_DryRunDeletesNothing 断言预演**什么都不做**。
//
// 预演是只读的 —— 它不许碰回收站、不许删文件、不许写任何东西。
func TestAPISessionsPrune_DryRunDeletesNothing(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "old", `{"type":"attachment","cwd":"/a"}`+"\n")
	e.writeSessionFile(t, projectDirName, "new", `{"type":"attachment","cwd":"/a"}`+"\n")

	oldPath := filepath.Join(e.projectsDir, projectDirName, "old.jsonl")
	past := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, past, past); err != nil {
		t.Fatal(err)
	}

	before := e.getSessions(t, "")

	resp, body := e.do(t, http.MethodPost, "/api/sessions/prune",
		map[string]any{"days": 7, "dry_run": true}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d，body = %s", resp.StatusCode, body)
	}
	var pv prunePreviewResponse
	if err := json.Unmarshal(body, &pv); err != nil {
		t.Fatal(err)
	}
	if !pv.DryRun {
		t.Error("响应里 dry_run 应为 true")
	}
	if pv.WouldDelete != 1 {
		t.Errorf("预演说会删 %d 个，期望 1", pv.WouldDelete)
	}

	// **一个文件都不许少**。
	for _, name := range []string{"old.jsonl", "new.jsonl"} {
		if _, err := os.Stat(filepath.Join(e.projectsDir, projectDirName, name)); err != nil {
			t.Errorf("预演不该删文件 %s: %v", name, err)
		}
	}
	// 回收站里不该多出条目。
	_, trashBody := e.do(t, http.MethodGet, "/api/sessions/trash", nil, nil)
	var trashOut trashResponse
	if err := json.Unmarshal(trashBody, &trashOut); err != nil {
		t.Fatal(err)
	}
	if trashOut.Count != 0 {
		t.Errorf("预演不该动回收站，条目数 = %d", trashOut.Count)
	}
	// 列表结果不该变。
	after := e.getSessions(t, "")
	if len(before.Sessions) != len(after.Sessions) {
		t.Errorf("预演不该改变列表：%d → %d", len(before.Sessions), len(after.Sessions))
	}
}

// TestAPISessionsPrune_DryRunMatchesDeletion 断言**预演的那批 == 实际删的那批**。
//
// 这是本次的核心性质：预演与删除必须走**同一套计算**（同一个 planPrune），
// 否则用户看到的数字和实际发生的事就是两回事。
func TestAPISessionsPrune_DryRunMatchesDeletion(t *testing.T) {
	e := newConsoleServer(t)
	for _, id := range []string{"old1", "old2"} {
		e.writeSessionFile(t, projectDirName, id, `{"type":"attachment","cwd":"/a"}`+"\n")
	}
	e.writeSessionFile(t, projectDirName, "fresh", `{"type":"attachment","cwd":"/a"}`+"\n")

	for _, id := range []string{"old1", "old2"} {
		p := filepath.Join(e.projectsDir, projectDirName, id+".jsonl")
		past := time.Now().Add(-30 * 24 * time.Hour)
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}

	// 预演。
	resp, body := e.do(t, http.MethodPost, "/api/sessions/prune",
		map[string]any{"days": 7, "dry_run": true}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("预演状态 = %d，body = %s", resp.StatusCode, body)
	}
	var pv prunePreviewResponse
	if err := json.Unmarshal(body, &pv); err != nil {
		t.Fatal(err)
	}
	if len(pv.Sessions) != 2 {
		t.Fatalf("预演清单有 %d 项，期望 2：%+v", len(pv.Sessions), pv.Sessions)
	}
	previewed := map[string]bool{}
	for _, s := range pv.Sessions {
		previewed[s.ID] = true
	}

	// 实际删除。
	resp2, body2 := e.do(t, http.MethodPost, "/api/sessions/prune", map[string]int{"days": 7}, nil)
	if resp2.StatusCode != 200 {
		t.Fatalf("删除状态 = %d，body = %s", resp2.StatusCode, body2)
	}
	var pr pruneResponse
	if err := json.Unmarshal(body2, &pr); err != nil {
		t.Fatal(err)
	}
	if pr.Deleted != pv.WouldDelete {
		t.Errorf("预演说删 %d 个，实际删了 %d 个 —— 两套计算不一致", pv.WouldDelete, pr.Deleted)
	}
	if pr.Bytes != pv.Bytes {
		t.Errorf("预演说搬 %d 字节，实际搬了 %d 字节", pv.Bytes, pr.Bytes)
	}

	// 预演清单里的每一个，删除后都不该再存在。
	after := e.getSessions(t, "")
	remaining := map[string]bool{}
	for _, s := range after.Sessions {
		remaining[s.ID] = true
	}
	for id := range previewed {
		if remaining[id] {
			t.Errorf("预演说会删 %s，但它还在", id)
		}
	}
	if !remaining["fresh"] {
		t.Error("不该删那个够新的会话")
	}
}

// TestAPISessionsPrune_DryRunNoPathLeak 断言预演清单**不泄露路径**。
//
// 预演是新增的对外输出 —— 脱敏口径必须与 GET /api/sessions **完全一致**：
// cwd 脱敏成 ~/…、project 是不透明 ID、**没有路径字段**。
func TestAPISessionsPrune_DryRunNoPathLeak(t *testing.T) {
	e := newConsoleServer(t)
	e.writeSessionFile(t, projectDirName, "old", `{"type":"attachment","cwd":"/a"}`+"\n")
	past := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(e.projectsDir, projectDirName, "old.jsonl"), past, past); err != nil {
		t.Fatal(err)
	}

	resp, body := e.do(t, http.MethodPost, "/api/sessions/prune",
		map[string]any{"days": 7, "dry_run": true}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("状态 = %d", resp.StatusCode)
	}
	if strings.Contains(string(body), projectDirName) {
		t.Errorf("预演响应含项目目录名：%s", body)
	}
	if strings.Contains(string(body), e.dir) {
		t.Errorf("预演响应含绝对路径：%s", body)
	}
}
