package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProviderExists_ArchivedReturnsFalse(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"k"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	archivedDir := filepath.Join(dir, "archived")
	if err := os.MkdirAll(archivedDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archivedDir, "old.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"k"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	if !providerExists(dir, "active") {
		t.Error("providerExists(active) = false, want true")
	}
	if providerExists(dir, "old") {
		t.Error("providerExists(archived) = true, want false（激活声明应被拒）")
	}
}

func TestQuotaLiveSet_AllProviders(t *testing.T) {
	dir := t.TempDir()
	write := func(path, cfg string) {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// 活跃且有额度接口（minimax base_url 可识别）
	write(filepath.Join(dir, "active.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://api.minimax.cn/anthropic","ANTHROPIC_AUTH_TOKEN":"sk-a"}}`)
	// 活跃但没有额度接口：也是存在的 provider，必须在 live 里（不能被误 prune）
	write(filepath.Join(dir, "plain.json"), `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-p"}}`)
	// 归档且有额度接口：不进 refs，但必须进 live
	write(filepath.Join(dir, "archived", "old.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://api.minimax.cn/anthropic","ANTHROPIC_AUTH_TOKEN":"sk-o"}}`)

	live, err := quotaLiveSet(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"active", "plain", "old"} {
		if !live[name] {
			t.Errorf("live 应含 %s（全部 provider 名）", name)
		}
	}
	if len(live) != 3 {
		t.Errorf("live = %v, want 3 个 provider", live)
	}
}

func TestQuotaLiveSet_ErrorOnUnreadableArchive(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"sk"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	// archived 是普通文件（ENOTDIR）→ ListAll 报错 → quotaLiveSet 必须返回
	// error（调用方跳过本轮刷新），不能退化成残缺 live 集合去 prune。
	if err := os.WriteFile(filepath.Join(dir, "archived"), []byte("not a dir"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := quotaLiveSet(dir); err == nil {
		t.Fatal("quotaLiveSet should return error when archived is unreadable")
	}
}
