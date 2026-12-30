package quota

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestEnumerate_IgnoresArchivedDir 断言：quota.Enumerate 只扫 providers 目录
// 顶层，archived/ 子目录里的归档 provider 不会被枚举（也就不会被周期刷新）。
func TestEnumerate_IgnoresArchivedDir(t *testing.T) {
	dir := t.TempDir()
	writeProvider(t, dir, "active", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   "https://api.minimax.cn/anthropic",
			"ANTHROPIC_AUTH_TOKEN": "sk-active",
		},
	})
	archivedDir := filepath.Join(dir, "archived")
	if err := os.MkdirAll(archivedDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeProvider(t, archivedDir, "old", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   "https://api.minimax.cn/anthropic",
			"ANTHROPIC_AUTH_TOKEN": "sk-old",
		},
	})

	refs, err := Enumerate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].Name != "active" {
		t.Fatalf("Enumerate() = %+v, want only active", refs)
	}
}

// TestRefreshAll_KeepsArchivedEntryInLive 断言：归档 provider 不在 refs 里
// （本轮不刷），但 live 集合包含它时，它的额度条目不会被 Prune 清掉。
func TestRefreshAll_KeepsArchivedEntryInLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":true,"data":{"total_granted":200000000,"total_used":100,"total_available":199999900}}`)
	}))
	defer srv.Close()

	st := NewStore(t.TempDir())
	if err := st.Update("archived", "newapi", "pool-archived", nil); err != nil {
		t.Fatal(err)
	}
	before, ok := func() (Entry, bool) {
		f, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		e, ok := f.EntryFor("archived")
		return e, ok
	}()
	if !ok {
		t.Fatal("archived entry 应已写入")
	}

	refs := []ProviderRef{
		{Name: "active", Config: &Config{Source: "newapi", Endpoint: srv.URL}, APIKey: "sk-active"},
	}
	live := map[string]bool{"active": true, "archived": true}
	if err := RefreshAll(context.Background(), refs, live, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}

	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	after, ok := f.EntryFor("archived")
	if !ok {
		t.Fatal("归档 provider 的额度条目不应被 Prune 清掉")
	}
	if after.FetchedAt != before.FetchedAt {
		t.Errorf("归档条目的 fetched_at 不该被本轮改动: %d → %d", before.FetchedAt, after.FetchedAt)
	}
	if _, ok := f.EntryFor("active"); !ok {
		t.Error("活跃 provider 应被刷新写入条目")
	}
}
