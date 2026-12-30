package provider

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeArchivedProvider(t *testing.T, dir, filename string, cfg map[string]any) {
	t.Helper()
	archivedDir := filepath.Join(dir, "archived")
	if err := os.MkdirAll(archivedDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeProvider(t, archivedDir, filename, cfg)
}

func TestList_ExcludesArchived(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)

	writeProvider(t, dir, "alpha.json", map[string]any{
		"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-a"},
	})
	writeArchivedProvider(t, dir, "old.json", map[string]any{
		"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-o"},
	})

	list, err := m.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 1 || list[0].Name != "alpha" {
		t.Fatalf("List() = %+v, want only alpha", list)
	}
	if list[0].Archived {
		t.Error("active entry Archived = true, want false")
	}
}

func TestListAll_ActiveThenArchivedSortedWithMetadata(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)

	writeProvider(t, dir, "zeta.json", map[string]any{
		"env":   map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-z"},
		"order": 100,
		"note":  "活跃",
	})
	writeProvider(t, dir, "alpha.json", map[string]any{
		"env":   map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-a"},
		"order": 20,
	})
	writeArchivedProvider(t, dir, "beta.json", map[string]any{
		"env":   map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-b"},
		"order": 0,
		"note":  "归档备注",
	})
	writeArchivedProvider(t, dir, "gamma.json", map[string]any{
		"env":   map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-g"},
		"order": 5,
	})
	// 归档目录里的非法 JSON 也要标 Error，不阻塞其他项
	archivedDir := filepath.Join(dir, "archived")
	if err := os.WriteFile(filepath.Join(archivedDir, "broken.json"), []byte("not json{{{"), 0644); err != nil {
		t.Fatal(err)
	}
	// 非 .json 与子目录应被跳过
	if err := os.WriteFile(filepath.Join(archivedDir, "README.md"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(archivedDir, "nested"), 0755); err != nil {
		t.Fatal(err)
	}

	all, err := m.ListAll()
	if err != nil {
		t.Fatalf("ListAll() error = %v", err)
	}
	var gotNames []string
	for _, info := range all {
		gotNames = append(gotNames, info.Name)
	}
	// 活跃：alpha(20) < zeta(100)；归档：beta(0) < broken(0) < gamma(5)
	want := []string{"alpha", "zeta", "beta", "broken", "gamma"}
	if !slicesEqual(gotNames, want) {
		t.Fatalf("ListAll() order = %v, want %v", gotNames, want)
	}

	byName := map[string]Info{}
	for _, info := range all {
		byName[info.Name] = info
	}
	if byName["alpha"].Archived || byName["zeta"].Archived {
		t.Error("active entries should have Archived=false")
	}
	if !byName["beta"].Archived || byName["beta"].Note != "归档备注" {
		t.Errorf("beta = %+v, want Archived=true Note=归档备注", byName["beta"])
	}
	if byName["broken"].Error == "" || !byName["broken"].Archived {
		t.Errorf("broken = %+v, want archived with Error set", byName["broken"])
	}
}

func TestListAll_MissingArchivedDirIsEmpty(t *testing.T) {
	m := NewManager(t.TempDir())
	all, err := m.ListAll()
	if err != nil {
		t.Fatalf("ListAll() error = %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("ListAll() len = %d, want 0", len(all))
	}
}

func TestListAll_ActiveShadowsArchivedDuplicate(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)

	writeProvider(t, dir, "foo.json", map[string]any{
		"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-active"},
	})
	writeArchivedProvider(t, dir, "foo.json", map[string]any{
		"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-archived"},
	})

	all, err := m.ListAll()
	if err != nil {
		t.Fatalf("ListAll() error = %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("ListAll() len = %d, want 1 (active shadows archived)", len(all))
	}
	if all[0].Name != "foo" || all[0].Archived {
		t.Fatalf("ListAll()[0] = %+v, want active foo", all[0])
	}

	path, archived, ok := m.Resolve("foo")
	if !ok || archived {
		t.Fatalf("Resolve(foo) = (%q, %v, %v), want active path", path, archived, ok)
	}
	if path != filepath.Join(dir, "foo.json") {
		t.Fatalf("Resolve(foo) path = %q, want active path", path)
	}
}

func TestArchiveRestore_PreservesBytes(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	raw := []byte("{\n  // 注释\n  \"env\": {\"ANTHROPIC_AUTH_TOKEN\": \"sk-x\"}\n}\n")
	if err := os.WriteFile(filepath.Join(dir, "foo.json"), raw, 0644); err != nil {
		t.Fatal(err)
	}

	if err := m.Archive("foo"); err != nil {
		t.Fatalf("Archive() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "foo.json")); !os.IsNotExist(err) {
		t.Fatalf("active file still exists after Archive: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "archived", "foo.json"))
	if err != nil {
		t.Fatalf("read archived: %v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("archived bytes changed:\n got %q\nwant %q", got, raw)
	}
	if m.Exists("foo") {
		t.Error("Exists(foo) = true after Archive, want false")
	}
	if _, err := m.Get("foo"); err == nil {
		t.Error("Get(foo) should fail after Archive")
	}

	if err := m.Restore("foo"); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "archived", "foo.json")); !os.IsNotExist(err) {
		t.Fatalf("archived file still exists after Restore: %v", err)
	}
	got, err = os.ReadFile(filepath.Join(dir, "foo.json"))
	if err != nil {
		t.Fatalf("read active: %v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("restored bytes changed:\n got %q\nwant %q", got, raw)
	}
}

func TestArchive_RefusesExistingArchivedFile(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeProvider(t, dir, "foo.json", map[string]any{"env": map[string]any{"A": "active"}})
	writeArchivedProvider(t, dir, "foo.json", map[string]any{"env": map[string]any{"A": "archived"}})

	err := m.Archive("foo")
	if err == nil {
		t.Fatal("Archive() expected conflict error")
	}
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Archive() error = %v, want ErrConflict", err)
	}
	// 两个文件都不变
	active, _ := os.ReadFile(filepath.Join(dir, "foo.json"))
	if !strings.Contains(string(active), "active") {
		t.Fatalf("active file changed: %s", active)
	}
	archived, _ := os.ReadFile(filepath.Join(dir, "archived", "foo.json"))
	if !strings.Contains(string(archived), "archived") {
		t.Fatalf("archived file changed: %s", archived)
	}
}

func TestRestore_RefusesExistingActiveFile(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeProvider(t, dir, "foo.json", map[string]any{"env": map[string]any{"A": "active"}})
	writeArchivedProvider(t, dir, "foo.json", map[string]any{"env": map[string]any{"A": "archived"}})

	err := m.Restore("foo")
	if err == nil {
		t.Fatal("Restore() expected conflict error")
	}
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Restore() error = %v, want ErrConflict", err)
	}
	active, _ := os.ReadFile(filepath.Join(dir, "foo.json"))
	if !strings.Contains(string(active), "active") {
		t.Fatalf("active file changed: %s", active)
	}
	archived, _ := os.ReadFile(filepath.Join(dir, "archived", "foo.json"))
	if !strings.Contains(string(archived), "archived") {
		t.Fatalf("archived file changed: %s", archived)
	}
}

func TestArchiveRestore_StateErrors(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeProvider(t, dir, "active.json", map[string]any{"env": map[string]any{}})
	writeArchivedProvider(t, dir, "old.json", map[string]any{"env": map[string]any{}})

	if err := m.Archive("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Archive(unknown) error = %v, want ErrNotFound", err)
	}
	if err := m.Archive("old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Archive(already archived) error = %v, want ErrNotFound", err)
	}
	if err := m.Restore("active"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Restore(active) error = %v, want ErrNotFound", err)
	}
	if err := m.Restore("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Restore(unknown) error = %v, want ErrNotFound", err)
	}
}

func TestArchiveRestore_RejectsInvalidNames(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	for _, name := range []string{"", ".", "..", "../evil", "foo/bar", `foo\bar`} {
		if err := m.Archive(name); err == nil {
			t.Errorf("Archive(%q) should be rejected", name)
		}
		if err := m.Restore(name); err == nil {
			t.Errorf("Restore(%q) should be rejected", name)
		}
		if _, _, ok := m.Resolve(name); ok {
			t.Errorf("Resolve(%q) should report not found", name)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.json")); err == nil {
		t.Error("目录外出现了文件")
	}
}

func TestResolve_ActiveAndArchived(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeProvider(t, dir, "a.json", map[string]any{"env": map[string]any{}})
	writeArchivedProvider(t, dir, "b.json", map[string]any{"env": map[string]any{}})

	path, archived, ok := m.Resolve("a")
	if !ok || archived || path != filepath.Join(dir, "a.json") {
		t.Errorf("Resolve(a) = (%q, %v, %v)", path, archived, ok)
	}
	path, archived, ok = m.Resolve("b")
	if !ok || !archived || path != filepath.Join(dir, "archived", "b.json") {
		t.Errorf("Resolve(b) = (%q, %v, %v)", path, archived, ok)
	}
	if _, _, ok := m.Resolve("nope"); ok {
		t.Error("Resolve(nope) should be false")
	}
}

func TestCreateWithEnv_RejectsArchivedName(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeArchivedProvider(t, dir, "foo.json", map[string]any{
		"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-old"},
	})

	err := m.CreateWithEnv("foo", map[string]any{"ANTHROPIC_AUTH_TOKEN": "sk-new"})
	if err == nil {
		t.Fatal("CreateWithEnv() expected error for archived name")
	}
	if !strings.Contains(err.Error(), "归档") {
		t.Errorf("error should mention archive: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "foo.json")); !os.IsNotExist(statErr) {
		t.Errorf("active foo.json should not be created: %v", statErr)
	}
}

func TestSaveRawAt_WritesAndValidates(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	m := NewManager(dir)
	m.SetBackupDir(backups)

	archivedDir := filepath.Join(dir, "archived")
	if err := os.MkdirAll(archivedDir, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(archivedDir, "old.json")
	if err := os.WriteFile(target, []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"a"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	next := []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"b"}}`)
	if err := m.SaveRawAt(target, next); err != nil {
		t.Fatalf("SaveRawAt() error = %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != string(next) {
		t.Fatalf("content = %q, want %q", got, next)
	}
	matches, _ := filepath.Glob(filepath.Join(backups, "old.json-*.bak"))
	if len(matches) != 1 {
		t.Fatalf("backup count = %d, want 1", len(matches))
	}

	if err := m.SaveRawAt(target, []byte(`{"env":"bad"}`)); err == nil {
		t.Fatal("SaveRawAt() should reject invalid schema")
	}
	if err := m.SaveRawAt(filepath.Join(filepath.Dir(dir), "outside.json"), next); err == nil {
		t.Fatal("SaveRawAt() should reject path outside providers dir")
	}
}

func TestSaveRawResolved_LocationCheck(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	m.SetBackupDir(filepath.Join(dir, "backups"))
	writeProvider(t, dir, "foo.json", map[string]any{"env": map[string]any{"ANTHROPIC_AUTH_TOKEN": "old"}})
	next := []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"new"}}`)

	// 活跃 provider 以「归档」位置写 → 位置不符，拒绝且不改文件
	if err := m.SaveRawResolved("foo", true, next); !errors.Is(err, ErrLocationChanged) {
		t.Fatalf("SaveRawResolved(active, expect archived) = %v, want ErrLocationChanged", err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "foo.json"))
	if strings.Contains(string(got), "new") {
		t.Fatalf("active file should be unchanged: %s", got)
	}

	// 归档后以「活跃」位置写 → 拒绝且不重建活跃文件
	if err := m.Archive("foo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveRawResolved("foo", false, next); !errors.Is(err, ErrLocationChanged) {
		t.Fatalf("SaveRawResolved(archived, expect active) = %v, want ErrLocationChanged", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "foo.json")); !os.IsNotExist(err) {
		t.Fatalf("active file must not be recreated: %v", err)
	}

	// 归档位置写成功 → 更新归档文件
	if err := m.SaveRawResolved("foo", true, next); err != nil {
		t.Fatalf("SaveRawResolved(archived, expect archived) = %v", err)
	}
	got, _ = os.ReadFile(filepath.Join(dir, "archived", "foo.json"))
	if string(got) != string(next) {
		t.Fatalf("archived content = %q, want %q", got, next)
	}

	// 不存在的名字
	if err := m.SaveRawResolved("nope", false, next); !errors.Is(err, ErrLocationChanged) {
		t.Fatalf("SaveRawResolved(unknown) = %v, want ErrLocationChanged", err)
	}
}

func TestDeleteResolved_ActiveAndArchived(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	writeProvider(t, dir, "a.json", map[string]any{"env": map[string]any{}})
	writeArchivedProvider(t, dir, "b.json", map[string]any{"env": map[string]any{}})

	if err := m.DeleteResolved("a"); err != nil {
		t.Fatalf("DeleteResolved(active) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.json")); !os.IsNotExist(err) {
		t.Fatal("active file should be deleted")
	}
	if err := m.DeleteResolved("b"); err != nil {
		t.Fatalf("DeleteResolved(archived) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "archived", "b.json")); !os.IsNotExist(err) {
		t.Fatal("archived file should be deleted")
	}
	if err := m.DeleteResolved("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteResolved(unknown) = %v, want ErrNotFound", err)
	}
}
