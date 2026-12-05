package collector

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// modelBackfillFixture 造一份"模型名被抹掉"的库：
//
//	sess-1  有带 model 标签的 metric，但 session 行的 model 是空的 → 该被补上
//	sess-2  只有不带 model 标签的 metric → 模型对它不可观测 → 保持空
//	sess-3  session 行已有 model → 不该被动
//
// 这正是真实库里的形态：Claude Code 上报的一批 metric 不带 model 属性
// （active_time.total / code_edit_tool.decision / commit.count /
// session.count），在写入层修好之前，它们会把已知模型名抹成空
// （session-model-not-erased change）。
func modelBackfillFixture(t *testing.T) (dbPath string) {
	t.Helper()
	dir := t.TempDir()
	dbPath = filepath.Join(dir, "telemetry.db")

	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	// session 行：sess-1 / sess-2 的 model 为空，sess-3 已有模型名
	for _, sess := range []Session{
		{ID: "sess-1", StartedAt: now},
		{ID: "sess-2", StartedAt: now},
		{ID: "sess-3", StartedAt: now, Model: "model-known"},
	} {
		if err := s.WriteSession(sess); err != nil {
			t.Fatal(err)
		}
	}

	// metrics：sess-1 带 model 标签（两次，模拟换过模型 → 取最近的那条），
	// sess-2 不带 model 标签
	metrics := []Metric{
		{SessionID: "sess-1", Name: "claude_code.token.usage", Value: 10,
			Labels: map[string]string{"model": "model-old", "type": "input"}, CapturedAt: now.Add(-time.Minute)},
		{SessionID: "sess-1", Name: "claude_code.token.usage", Value: 20,
			Labels: map[string]string{"model": "model-new", "type": "input"}, CapturedAt: now},
		{SessionID: "sess-2", Name: "claude_code.active_time.total", Value: 30,
			Labels: map[string]string{}, CapturedAt: now},
	}
	for _, m := range metrics {
		if err := s.WriteMetric(m); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

// TestBackfillModels_FillsEmptyRows 断言回填把"metrics 里有 model、session 行里
// 没有"的行补上。
func TestBackfillModels_FillsEmptyRows(t *testing.T) {
	dbPath := modelBackfillFixture(t)

	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	resolved, failed, err := s.BackfillModels(0)
	if err != nil {
		t.Fatalf("BackfillModels: %v", err)
	}
	if resolved != 1 {
		t.Errorf("resolved: want 1, got %d", resolved)
	}
	/* sess-2 的遥测里没有 model 标签 → 不可观测 → 计入 failed（不是错误） */
	if failed != 1 {
		t.Errorf("failed: want 1, got %d", failed)
	}

	_, _, _, model := readSessionRow(t, dbPath, "sess-1")
	if model != "model-new" {
		t.Errorf("应回填成最近一条 metric 的模型名: got %q", model)
	}
	_, _, _, model = readSessionRow(t, dbPath, "sess-2")
	if model != "" {
		t.Errorf("没有可观测模型的行应保持空: got %q", model)
	}
	_, _, _, model = readSessionRow(t, dbPath, "sess-3")
	if model != "model-known" {
		t.Errorf("已有模型名的行不该被动: got %q", model)
	}
}

// TestBackfillModels_Idempotent 断言回填幂等：跑两次结果一致，第二次没有新增。
func TestBackfillModels_Idempotent(t *testing.T) {
	dbPath := modelBackfillFixture(t)

	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	resolved1, _, err := s.BackfillModels(0)
	if err != nil {
		t.Fatalf("第一次回填: %v", err)
	}
	if resolved1 != 1 {
		t.Fatalf("第一次 resolved: want 1, got %d", resolved1)
	}
	resolved2, _, err := s.BackfillModels(0)
	if err != nil {
		t.Fatalf("第二次回填: %v", err)
	}
	if resolved2 != 0 {
		t.Errorf("第二次不该有新增: resolved=%d", resolved2)
	}
}

// TestBackfillModels_NoSchemaChange 断言回填不改 schema。
func TestBackfillModels_NoSchemaChange(t *testing.T) {
	dbPath := modelBackfillFixture(t)

	before := sessionColumns(t, dbPath)

	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()
	if _, _, err := s.BackfillModels(0); err != nil {
		t.Fatalf("BackfillModels: %v", err)
	}

	after := sessionColumns(t, dbPath)
	if len(before) != len(after) {
		t.Fatalf("列数变了: before=%v after=%v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("列 %d 变了: before=%q after=%q", i, before[i], after[i])
		}
	}
}

// TestBackfillModels_MissingDatabase 断言库不存在时报错（而不是静默成功）。
func TestBackfillModels_MissingDatabase(t *testing.T) {
	if _, _, err := BackfillModelsInFile(filepath.Join(t.TempDir(), "nope.db"), 0); err == nil {
		t.Fatal("库不存在时应报错")
	}
}
