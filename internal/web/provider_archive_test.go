package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (e *consoleEnv) writeArchivedProvider(t *testing.T, name, content string) {
	t.Helper()
	dir := filepath.Join(e.providersDir, "archived")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func decodeItems(t *testing.T, body []byte) []providerItem {
	t.Helper()
	var items []providerItem
	if err := json.Unmarshal(body, &items); err != nil {
		t.Fatalf("decode items: %v (body=%s)", err, body)
	}
	return items
}

func TestAPIProviders_DefaultOmitsArchived(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "active", providerContent)
	e.writeArchivedProvider(t, "old", `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-old"}}`)

	resp, body := e.do(t, http.MethodGet, "/api/providers", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	items := decodeItems(t, body)
	if len(items) != 1 || items[0].Name != "active" {
		t.Fatalf("items = %+v, want only active", items)
	}
	if items[0].Archived {
		t.Error("active item Archived = true, want false")
	}
	// archived 字段必须始终存在（不加 omitempty）
	if !strings.Contains(string(body), `"archived":false`) {
		t.Errorf("response should carry \"archived\":false: %s", body)
	}
}

func TestAPIProviders_IncludeArchivedActiveFirst(t *testing.T) {
	e := newConsoleServer(t)
	// 活跃 order=100，归档 order=0：活跃仍必须在前面
	e.writeProvider(t, "active", `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-a"},"order":100}`)
	e.writeArchivedProvider(t, "old", `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-o"},"order":0,"note":"旧"}`)

	resp, body := e.do(t, http.MethodGet, "/api/providers?include_archived=1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	items := decodeItems(t, body)
	if len(items) != 2 {
		t.Fatalf("items = %+v, want 2", items)
	}
	if items[0].Name != "active" || items[0].Archived {
		t.Fatalf("items[0] = %+v, want active", items[0])
	}
	if items[1].Name != "old" || !items[1].Archived || items[1].Note != "旧" {
		t.Fatalf("items[1] = %+v, want archived old with note", items[1])
	}
}

func TestAPIProviderArchiveRestore(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "foo", providerContent)

	// 归档
	resp, body := e.do(t, http.MethodPost, "/api/providers/foo/archive", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("archive status = %d, body = %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "foo.json")); !os.IsNotExist(err) {
		t.Fatalf("active foo.json still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "archived", "foo.json")); err != nil {
		t.Fatalf("archived foo.json missing: %v", err)
	}

	// 再归档一次 → 404
	resp, _ = e.do(t, http.MethodPost, "/api/providers/foo/archive", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("archive archived status = %d, want 404", resp.StatusCode)
	}
	// 归档不存在 → 404
	resp, _ = e.do(t, http.MethodPost, "/api/providers/nope/archive", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("archive unknown status = %d, want 404", resp.StatusCode)
	}

	// 恢复
	resp, body = e.do(t, http.MethodPost, "/api/providers/foo/restore", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("restore status = %d, body = %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "foo.json")); err != nil {
		t.Fatalf("active foo.json missing after restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "archived", "foo.json")); !os.IsNotExist(err) {
		t.Fatalf("archived foo.json still exists: %v", err)
	}
	// 恢复活跃项 → 404
	resp, _ = e.do(t, http.MethodPost, "/api/providers/foo/restore", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("restore active status = %d, want 404", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/api/providers/nope/restore", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("restore unknown status = %d, want 404", resp.StatusCode)
	}
}

func TestAPIProviderArchiveRestore_Conflict(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "foo", `{"env":{"ANTHROPIC_AUTH_TOKEN":"active"}}`)
	e.writeArchivedProvider(t, "foo", `{"env":{"ANTHROPIC_AUTH_TOKEN":"archived"}}`)

	resp, _ := e.do(t, http.MethodPost, "/api/providers/foo/archive", nil, nil)
	if resp.StatusCode != 409 {
		t.Errorf("archive conflict status = %d, want 409", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/api/providers/foo/restore", nil, nil)
	if resp.StatusCode != 409 {
		t.Errorf("restore conflict status = %d, want 409", resp.StatusCode)
	}
	// 两个文件都不变
	active, _ := os.ReadFile(filepath.Join(e.providersDir, "foo.json"))
	if !strings.Contains(string(active), "active") {
		t.Errorf("active file changed: %s", active)
	}
	archived, _ := os.ReadFile(filepath.Join(e.providersDir, "archived", "foo.json"))
	if !strings.Contains(string(archived), "archived") {
		t.Errorf("archived file changed: %s", archived)
	}
}

func TestAPIProviderArchive_RequiresWriteGuard(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "foo", providerContent)

	// 非 JSON content-type → 415，且文件不动
	req, err := http.NewRequest(http.MethodPost, e.ts.URL+"/api/providers/foo/archive?token="+e.token, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Errorf("status = %d, want 415", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "foo.json")); err != nil {
		t.Errorf("active foo.json should remain: %v", err)
	}
}

func TestAPIProvider_ArchivedReadUpdateCopyDelete(t *testing.T) {
	e := newConsoleServer(t)
	e.writeArchivedProvider(t, "old", providerContent)

	// GET 归档项
	resp, body := e.do(t, http.MethodGet, "/api/providers/old", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET archived status = %d, body = %s", resp.StatusCode, body)
	}
	var env fileEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	if env.Content != providerContent {
		t.Fatalf("content = %q, want raw providerContent", env.Content)
	}

	// PUT 归档项（写回归档路径 + 备份）
	next := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-updated"}}`
	resp, body = e.do(t, http.MethodPut, "/api/providers/old", map[string]any{"content": next},
		map[string]string{"If-Match": env.ETag})
	if resp.StatusCode != 200 {
		t.Fatalf("PUT archived status = %d, body = %s", resp.StatusCode, body)
	}
	got, _ := os.ReadFile(filepath.Join(e.providersDir, "archived", "old.json"))
	if string(got) != next {
		t.Fatalf("archived file = %q, want %q", got, next)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "old.json")); !os.IsNotExist(err) {
		t.Errorf("PUT archived should not create active file: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(e.backupsDir, "old.json-*.bak"))
	if len(matches) == 0 {
		t.Error("PUT archived should back up previous content")
	}

	// 复制归档项 → 新的活跃 provider
	resp, body = e.do(t, http.MethodPost, "/api/providers/old/copy", map[string]any{"name": "old-copy"}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("copy archived status = %d, body = %s", resp.StatusCode, body)
	}
	copied, err := os.ReadFile(filepath.Join(e.providersDir, "old-copy.json"))
	if err != nil {
		t.Fatalf("copied active file missing: %v", err)
	}
	if string(copied) != next {
		t.Fatalf("copied content = %q, want %q", copied, next)
	}

	// DELETE 归档项 → 文件消失
	resp, body = e.do(t, http.MethodDelete, "/api/providers/old", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("DELETE archived status = %d, body = %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "archived", "old.json")); !os.IsNotExist(err) {
		t.Errorf("archived file should be deleted: %v", err)
	}
}

func TestAPIProviderPut_LocationChangedReturns409(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "foo", providerContent)

	// 读 ETag
	resp, body := e.do(t, http.MethodGet, "/api/providers/foo", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}
	var env fileEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}

	// 期间归档
	resp, _ = e.do(t, http.MethodPost, "/api/providers/foo/archive", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("archive status = %d", resp.StatusCode)
	}

	// 用旧 ETag 保存 → 409，且不重建活跃文件
	next := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-new"}}`
	resp, body = e.do(t, http.MethodPut, "/api/providers/foo", map[string]any{"content": next},
		map[string]string{"If-Match": env.ETag})
	if resp.StatusCode != 409 {
		t.Fatalf("PUT after archive status = %d, want 409 (body=%s)", resp.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "foo.json")); !os.IsNotExist(err) {
		t.Errorf("active foo.json must not be recreated: %v", err)
	}
}

func TestAPIProviderCreateCopy_ArchivedNameConflict(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "active", providerContent)
	e.writeArchivedProvider(t, "old", `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-old"}}`)

	// 创建与归档同名 → 409 + 文案提示归档
	resp, body := e.do(t, http.MethodPost, "/api/providers",
		map[string]any{"name": "old", "content": providerContent}, nil)
	if resp.StatusCode != 409 {
		t.Fatalf("create archived-name status = %d, body = %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "归档") {
		t.Errorf("409 body should mention archive: %s", body)
	}
	if _, err := os.Stat(filepath.Join(e.providersDir, "old.json")); !os.IsNotExist(err) {
		t.Errorf("active old.json should not be created: %v", err)
	}

	// 复制成归档同名 → 409
	resp, body = e.do(t, http.MethodPost, "/api/providers/active/copy", map[string]any{"name": "old"}, nil)
	if resp.StatusCode != 409 {
		t.Fatalf("copy to archived-name status = %d, body = %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "归档") {
		t.Errorf("409 body should mention archive: %s", body)
	}
}

func TestAPIProvider_QuotaUsageRejectArchived(t *testing.T) {
	e := newConsoleServer(t)
	e.writeArchivedProvider(t, "old", providerContent)

	resp, _ := e.do(t, http.MethodGet, "/api/providers/old/quota", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("quota archived status = %d, want 404", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodGet, "/api/providers/old/usage", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("usage archived status = %d, want 404", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/api/providers/old/quota/refresh", nil, nil)
	if resp.StatusCode != 404 {
		t.Errorf("quota refresh archived status = %d, want 404", resp.StatusCode)
	}
}

func TestPruneQuotaEntries_KeepsArchived(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "active", providerContent)
	e.writeArchivedProvider(t, "old", providerContent)
	if err := e.store.Update("active", "newapi", "pool-a", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Update("old", "newapi", "pool-o", nil); err != nil {
		t.Fatal(err)
	}

	// 删除活跃 provider：归档项额度条目保留，被删项的条目清掉
	resp, body := e.do(t, http.MethodDelete, "/api/providers/active", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete active status = %d, body = %s", resp.StatusCode, body)
	}
	f, err := e.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.EntryFor("old"); !ok {
		t.Error("archived provider's quota entry should be kept after deleting active provider")
	}
	if _, ok := f.EntryFor("active"); ok {
		t.Error("deleted active provider's quota entry should be pruned")
	}

	// 删除归档项：其额度条目被清掉
	resp, body = e.do(t, http.MethodDelete, "/api/providers/old", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete archived status = %d, body = %s", resp.StatusCode, body)
	}
	f, err = e.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.EntryFor("old"); ok {
		t.Error("deleted archived provider's quota entry should be pruned")
	}
}

func TestAPIProviders_IncludeArchived_UnreadableArchiveFallsBack(t *testing.T) {
	e := newConsoleServer(t)
	e.writeProvider(t, "active", providerContent)
	// archived 是普通文件（ENOTDIR）→ ListAll 报错；接口应降级为活跃列表，
	// 而不是让整个提供商视图 500 不可用。
	if err := os.WriteFile(filepath.Join(e.providersDir, "archived"), []byte("not a dir"), 0644); err != nil {
		t.Fatal(err)
	}

	resp, body := e.do(t, http.MethodGet, "/api/providers?include_archived=1", nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	items := decodeItems(t, body)
	if len(items) != 1 || items[0].Name != "active" {
		t.Fatalf("items = %+v, want fallback active list", items)
	}
}
