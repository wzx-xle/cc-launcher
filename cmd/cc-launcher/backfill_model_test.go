package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-launcher/internal/collector"
)

// TestServeBackfill_BackfillsModel 断言 `ccl serve --backfill` 同时做 **cwd 与
// model 两项**回填，并分别报告计数。
//
// 为什么要在 CLI 层再测一遍：回填逻辑本身在 collector 层有单测，但**"命令有没有
// 真的把两项都跑、输出是不是分别报告"** 只有从命令入口看得到 —— 两项共用一个
// flag，漏掉一项不会有任何单测变红。
//
// 用临时 HOME 隔离：stateDirOrError → cclLauncherBaseDir → os.UserHomeDir()，
// 所以 HOME 指到临时目录就不会碰到真实的 ~/.cc-launcher/telemetry.db。
func TestServeBackfill_BackfillsModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows 上 os.UserHomeDir 读它

	stateDir := filepath.Join(home, ".cc-launcher")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(stateDir, "telemetry.db")

	// 造一个"模型名被抹掉"的库：session 行 model 为空，但 metrics 里有 model 标签
	s, err := collector.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.WriteSession(collector.Session{ID: "sess-1", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteMetric(collector.Metric{
		SessionID: "sess-1", Name: "claude_code.token.usage", Value: 1,
		Labels: map[string]string{"model": "model-a"}, CapturedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = runServe([]string{"--backfill"})
	})
	if runErr != nil {
		t.Fatalf("serve --backfill: %v", runErr)
	}

	/* 两项都要报告 —— 漏掉一项不会有别的地方变红 */
	if !strings.Contains(out, "cwd 回填完成") {
		t.Errorf("输出应含 cwd 回填的计数, got:\n%s", out)
	}
	if !strings.Contains(out, "model 回填完成") {
		t.Errorf("输出应含 model 回填的计数, got:\n%s", out)
	}

	/* 库里那一行的模型名应被补上 */
	db, err := sql.Open("sqlite", dbPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var model string
	if err := db.QueryRow(`SELECT model FROM sessions WHERE id='sess-1'`).Scan(&model); err != nil {
		t.Fatal(err)
	}
	if model != "model-a" {
		t.Errorf("模型名应被回填成 model-a, got %q", model)
	}
}
