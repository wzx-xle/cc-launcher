package trash

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// env 是一次性测试环境。
type env struct {
	trash       *Trash
	trashDir    string
	projectsDir string
	logs        []string
}

// newEnv 造一个回收站 + 会话目录。
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	trashDir := filepath.Join(root, "trash")
	projectsDir := filepath.Join(root, "projects")
	if err := os.MkdirAll(projectsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &env{trashDir: trashDir, projectsDir: projectsDir}
	e.trash = New(trashDir, projectsDir)
	e.trash.SetLogger(func(format string, args ...any) {
		e.logs = append(e.logs, format)
	})
	return e
}

// makeSession 造一个会话（记录文件 + 附属目录）。
func (e *env) makeSession(t *testing.T, project, id, content string) (recordPath, companionPath string) {
	t.Helper()
	dir := filepath.Join(e.projectsDir, project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	recordPath = filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(recordPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	companionPath = filepath.Join(dir, id)
	if err := os.MkdirAll(filepath.Join(companionPath, "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(companionPath, "subagents", "a.jsonl"), []byte("agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	return recordPath, companionPath
}

// TestMoveSession_RelocatesContent 断言会话被搬进回收站、原处清空。
func TestMoveSession_RelocatesContent(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "-home-u-proj", "S1", `{"a":1}`)

	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("记录文件还在原处: %v", err)
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Errorf("附属目录还在原处: %v", err)
	}

	// payload 布局定死：payload/session.jsonl + payload/companion/
	entryDir := filepath.Join(e.trashDir, entry.ID)
	payload := filepath.Join(entryDir, "payload")
	if _, err := os.Stat(filepath.Join(payload, "session.jsonl")); err != nil {
		t.Errorf("payload/session.jsonl 不存在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(payload, "companion", "subagents", "a.jsonl")); err != nil {
		t.Errorf("payload/companion 不完整: %v", err)
	}
	// meta.json 记录原路径
	meta, err := readMeta(entryDir)
	if err != nil {
		t.Fatalf("meta.json 读不了: %v", err)
	}
	if meta.OrigPath != record {
		t.Errorf("meta.orig_path = %q，期望 %q", meta.OrigPath, record)
	}
	if meta.Kind != KindSession || meta.SessionID != "S1" {
		t.Errorf("meta 内容不对: %+v", meta)
	}
}

// TestMoveSession_NoCompanion 断言没有附属目录时也能搬。
func TestMoveSession_NoCompanion(t *testing.T) {
	e := newEnv(t)
	record, _ := e.makeSession(t, "p", "S1", `{"a":1}`)
	// 删掉附属目录，只留记录文件
	if err := os.RemoveAll(filepath.Join(e.projectsDir, "p", "S1")); err != nil {
		t.Fatal(err)
	}

	if _, err := e.trash.MoveSession(MoveSpec{Path: record, SessionID: "S1", Cwd: "/home/u/proj"}); err != nil {
		t.Fatal(err)
	}
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].Valid {
		t.Fatalf("条目不对: %+v", entries)
	}
}

// TestMoveSession_CompanionFailureAborts 断言**附属目录搬失败则整体放弃**。
func TestMoveSession_CompanionFailureAborts(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	// 让"搬进回收站"这一步失败（非 EXDEV 的错误）。
	e.trash.SetRename(func(old, new string) error {
		if strings.HasPrefix(old, e.projectsDir) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EACCES}
		}
		return os.Rename(old, new)
	})

	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err == nil {
		t.Fatal("附属目录搬失败时应当报错")
	}
	// 原封不动
	if _, err := os.Stat(record); err != nil {
		t.Errorf("记录文件不该被动: %v", err)
	}
	if _, err := os.Stat(companion); err != nil {
		t.Errorf("附属目录不该被动: %v", err)
	}
}

// TestMoveSession_CrossFilesystem 断言跨文件系统（EXDEV）时走复制路径。
//
// 用注入的 rename 模拟"源在项目目录、目标在回收站 → 跨设备"。
func TestMoveSession_CrossFilesystem(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	e.trash.SetRename(func(old, new string) error {
		if strings.HasPrefix(old, e.projectsDir) && !strings.HasPrefix(new, e.projectsDir) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EXDEV}
		}
		return os.Rename(old, new)
	})

	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	// 原文件在 meta 写好之后被删 → 不该还在
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("跨盘复制后原文件应被删除: %v", err)
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Errorf("跨盘复制后原附属目录应被删除: %v", err)
	}
	// 内容在回收站里
	payload := filepath.Join(e.trashDir, entry.ID, "payload")
	if _, err := os.Stat(filepath.Join(payload, "session.jsonl")); err != nil {
		t.Errorf("payload/session.jsonl 不存在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(payload, "companion", "subagents", "a.jsonl")); err != nil {
		t.Errorf("payload/companion 不完整: %v", err)
	}
}

// TestMoveSession_CrossFilesystemInterruptedKeepsOriginal 断言**搬被打断时原件还在**。
//
// 模拟：跨盘复制路径（EXDEV）+ 最后的"落定 payload"失败。
// 原件必须原封不动——"先复制、最后删原件"就是为了这个。
func TestMoveSession_CrossFilesystemInterruptedKeepsOriginal(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	e.trash.SetRename(func(old, new string) error {
		// 落定 payload 失败
		if strings.HasSuffix(old, payloadTmpName) && strings.HasSuffix(new, payloadDirName) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EIO}
		}
		// 搬出项目目录 = 跨设备
		if strings.HasPrefix(old, e.projectsDir) && !strings.HasPrefix(new, e.projectsDir) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EXDEV}
		}
		return os.Rename(old, new)
	})

	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err == nil {
		t.Fatal("落定失败时应当报错")
	}
	// 原件必须还在
	if _, err := os.Stat(record); err != nil {
		t.Errorf("搬被打断时记录文件必须还在: %v", err)
	}
	if _, err := os.Stat(companion); err != nil {
		t.Errorf("搬被打断时附属目录必须还在: %v", err)
	}
	// 半成品条目不该留在回收站里
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("失败的搬不该留下条目: %+v", entries)
	}
}

// TestMoveSession_PayloadFinalizeFailureRollsBack 断言**落定失败时把已搬的
// 东西搬回去**。
//
// 这是**数据丢失的防线**：落定失败后如果直接删条目目录，已经搬进去的会话
// 记录会跟着一起没了。
func TestMoveSession_PayloadFinalizeFailureRollsBack(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	e.trash.SetRename(func(old, new string) error {
		if strings.HasSuffix(old, payloadTmpName) && strings.HasSuffix(new, payloadDirName) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EIO}
		}
		return os.Rename(old, new)
	})

	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err == nil {
		t.Fatal("落定失败时应当报错")
	}
	// 同盘 rename 路径 → 记录文件被搬走了 → 必须搬回来
	if _, err := os.Stat(record); err != nil {
		t.Errorf("记录文件必须被搬回原处: %v", err)
	}
	if _, err := os.Stat(filepath.Join(companion, "subagents", "a.jsonl")); err != nil {
		t.Errorf("附属目录必须被搬回原处: %v", err)
	}
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("失败的搬不该留下条目: %+v", entries)
	}
}

// TestList_ReportsContent 断言列出条目时报出持有什么、占多少字节。
func TestList_ReportsContent(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err != nil {
		t.Fatal(err)
	}

	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("条目数 = %d，期望 1", len(entries))
	}
	ent := entries[0]
	if ent.Kind != KindSession || ent.SessionID != "S1" {
		t.Errorf("条目内容不对: %+v", ent)
	}
	// 记录 7 字节 + agent 5 字节
	if ent.Size != 12 {
		t.Errorf("size = %d，期望 12", ent.Size)
	}
	if ent.OrigPath != record {
		t.Errorf("orig_path = %q", ent.OrigPath)
	}
}

// TestRestore_PutsContentBack 断言恢复把内容放回原处。
func TestRestore_PutsContentBack(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}

	if err := e.trash.Restore(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); err != nil {
		t.Errorf("记录文件没恢复: %v", err)
	}
	if _, err := os.Stat(filepath.Join(companion, "subagents", "a.jsonl")); err != nil {
		t.Errorf("附属目录没恢复: %v", err)
	}
	// 条目本身被清掉
	if _, err := os.Stat(filepath.Join(e.trashDir, entry.ID)); !os.IsNotExist(err) {
		t.Errorf("恢复后条目应被移除: %v", err)
	}
}

// TestList_NewestFirst 断言列表**最新的在最前**。
//
// **同秒创建的多个条目**是这条的难点：meta 里的 created_at 只到秒
// （RFC 3339），同一秒里创建的条目靠它分不开先后；而列表排序的 tie-break
// 走的是**目录名**（ReadDir 按名字排）→ 目录名里的时间戳一旦与 created_at
// 差一秒，"最新的在最前"就失真了。
//
// 2026-11-30 实测踩到：删除与阈值删落在同一秒 → 列表把**最早**的那条排到了
// 最前 → 前端按位置恢复时恢复了错的那一条。
//
// 这里把时钟**钉死**（所有条目 created_at 同秒），只靠排序键分先后。
func TestList_NewestFirst(t *testing.T) {
	e := newEnv(t)
	// 固定时钟 → 所有条目的 created_at 完全相同
	fixed := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	e.trash.SetClock(func() time.Time { return fixed })

	// 按 a1 → a2 → a3 的顺序搬进去（a3 最新）
	for _, id := range []string{"a1", "a2", "a3"} {
		record, companion := e.makeSession(t, "p", id, `{"a":1}`)
		if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: id}); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("条目数 = %d，期望 3", len(entries))
	}
	want := []string{"a3", "a2", "a1"}
	for i, id := range want {
		if entries[i].SessionID != id {
			t.Errorf("第 %d 个条目 = %q，期望 %q（完整顺序：%v）", i, entries[i].SessionID, id, sessionIDs(entries))
		}
	}
}

// sessionIDs 把条目的 session id 依次列出（报错时看得到全序）。
func sessionIDs(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.SessionID)
	}
	return out
}

// TestRestore_CrossFilesystem 断言**跨文件系统**时恢复也能成。
//
// 回收站目录与会话目录**不一定在同一个盘上** —— 实测（2026-11-30）会话目录
// 是容器里的 bind mount → 另一个设备 → 直接 os.Rename 报
// `invalid cross-device link`，恢复直接失败。
//
// 用注入的 rename 模拟：源在回收站目录、目标在会话目录 → 跨设备。
func TestRestore_CrossFilesystem(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1"})
	if err != nil {
		t.Fatal(err)
	}

	// 从回收站搬回会话目录 = 跨设备
	e.trash.SetRename(func(old, new string) error {
		if strings.HasPrefix(old, e.trashDir) && !strings.HasPrefix(new, e.trashDir) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EXDEV}
		}
		return os.Rename(old, new)
	})

	if err := e.trash.Restore(entry.ID); err != nil {
		t.Fatalf("跨文件系统恢复失败: %v", err)
	}
	// 内容回到原处
	if _, err := os.Stat(record); err != nil {
		t.Errorf("记录文件没恢复: %v", err)
	}
	if _, err := os.Stat(filepath.Join(companion, "subagents", "a.jsonl")); err != nil {
		t.Errorf("附属目录没恢复: %v", err)
	}
	// 回收站里的副本已清掉（复制路径的最后一步）
	payload := filepath.Join(e.trashDir, entry.ID, "payload")
	if _, err := os.Stat(filepath.Join(payload, "session.jsonl")); !os.IsNotExist(err) {
		t.Errorf("回收站里的副本应被清掉: %v", err)
	}
}

// TestRestore_CrossFilesystemKeepsModTime 断言跨文件系统恢复后**修改时间不变**。
//
// 跨盘恢复走的是"复制"路径 → 复制出来的是**新文件**，它的 mtime 天然是
// **复制时刻** → 恢复之后会话的"最后修改"变成了恢复时间（用户一眼看出不对：
// 一个三个月前的会话突然变成"刚刚"）。
func TestRestore_CrossFilesystemKeepsModTime(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)

	// 给会话一个明确的老 mtime
	past := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(record, past, past); err != nil {
		t.Fatal(err)
	}

	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1"})
	if err != nil {
		t.Fatal(err)
	}

	// 从回收站搬回会话目录 = 跨设备 → 复制路径
	e.trash.SetRename(func(old, new string) error {
		if strings.HasPrefix(old, e.trashDir) && !strings.HasPrefix(new, e.trashDir) {
			return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EXDEV}
		}
		return os.Rename(old, new)
	})

	if err := e.trash.Restore(entry.ID); err != nil {
		t.Fatalf("跨文件系统恢复失败: %v", err)
	}

	fi, err := os.Stat(record)
	if err != nil {
		t.Fatal(err)
	}
	if d := fi.ModTime().Sub(past); d > time.Second || d < -time.Second {
		t.Errorf("恢复后修改时间变了: 期望 %v，实际 %v（差 %v）", past, fi.ModTime(), d)
	}
}

// TestRestore_OccupiedTargetFails 断言原路径被占用时**不写任何东西**。
func TestRestore_OccupiedTargetFails(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	// 原路径被别的文件占了
	if err := os.WriteFile(record, []byte("占用"), 0o644); err != nil {
		t.Fatal(err)
	}

	err = e.trash.Restore(entry.ID)
	if err == nil {
		t.Fatal("原路径被占用时应当报错")
	}
	if !strings.Contains(err.Error(), "已被占用") {
		t.Errorf("错误信息应说明冲突: %v", err)
	}
	// 占用者没被动
	data, rerr := os.ReadFile(record)
	if rerr != nil || string(data) != "占用" {
		t.Errorf("占用者被改了: %q %v", data, rerr)
	}
	// 条目还在（内容没丢）
	if _, err := os.Stat(filepath.Join(e.trashDir, entry.ID, "payload", "session.jsonl")); err != nil {
		t.Errorf("回收站里的内容不该丢: %v", err)
	}
}

// TestRestore_EntryWithoutMetaIsRefused 断言**没有 meta 的条目不可恢复**。
func TestRestore_EntryWithoutMetaIsRefused(t *testing.T) {
	e := newEnv(t)
	entryDir := filepath.Join(e.trashDir, "20260101T000000Z-session-S1")
	if err := os.MkdirAll(filepath.Join(entryDir, "payload"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entryDir, "payload", "session.jsonl"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := e.trash.Restore("20260101T000000Z-session-S1"); err == nil {
		t.Fatal("没有 meta.json 的条目不该能被恢复")
	}
	// 列出来时标记为无效
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Valid {
		t.Fatalf("无 meta 的条目应被列为无效: %+v", entries)
	}
}

// TestRestore_OutsideProjectsIsRefused 断言**原路径在会话目录外 → 拒绝 + 记日志**。
func TestRestore_OutsideProjectsIsRefused(t *testing.T) {
	e := newEnv(t)
	outside := filepath.Join(t.TempDir(), "evil.jsonl")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	entryDir := filepath.Join(e.trashDir, "20260101T000000Z-session-S1")
	if err := os.MkdirAll(filepath.Join(entryDir, "payload"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := Meta{Kind: KindSession, OrigPath: outside, SessionID: "S1"}
	if err := e.trash.writeMeta(entryDir, m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entryDir, "payload", "session.jsonl"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := e.trash.Restore("20260101T000000Z-session-S1")
	if err == nil {
		t.Fatal("原路径在会话目录外时应当拒绝恢复")
	}
	if len(e.logs) == 0 {
		t.Error("拒绝恢复应当记日志")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("不该动会话目录外的文件: %v", err)
	}
}

// TestPrune_RemovesExpired 断言按保留期清理。
func TestPrune_RemovesExpired(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	entry, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}

	// 条目"很老"
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(e.trashDir, entry.ID), old, old); err != nil {
		t.Fatal(err)
	}

	n, err := e.trash.Prune(time.Now().Add(-7 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("清理数 = %d，期望 1", n)
	}
	if _, err := os.Stat(filepath.Join(e.trashDir, entry.ID)); !os.IsNotExist(err) {
		t.Errorf("过期条目应被删除: %v", err)
	}
}

// TestPrune_KeepsFresh 断言没过期的不动。
func TestPrune_KeepsFresh(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err != nil {
		t.Fatal(err)
	}
	n, err := e.trash.Prune(time.Now().Add(-7 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("清理数 = %d，期望 0", n)
	}
}

// TestEmpty 断言"立即清空"。
func TestEmpty(t *testing.T) {
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err != nil {
		t.Fatal(err)
	}
	n, err := e.trash.Empty()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("清空数 = %d，期望 1", n)
	}
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("回收站应为空: %+v", entries)
	}
}

// TestMoveProject_MovesWholeDir 断言整项目搬进回收站（**含 memory/**）。
func TestMoveProject_MovesWholeDir(t *testing.T) {
	e := newEnv(t)
	projDir := filepath.Join(e.projectsDir, "-home-u-proj")
	if err := os.MkdirAll(filepath.Join(projDir, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "S1.jsonl"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "memory", "note.md"), []byte("记忆"), 0o644); err != nil {
		t.Fatal(err)
	}

	entry, err := e.trash.MoveProject(MoveSpec{Path: projDir, ProjectID: "abcd1234", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(projDir); !os.IsNotExist(err) {
		t.Errorf("项目目录应被搬走: %v", err)
	}
	payload := filepath.Join(e.trashDir, entry.ID, "payload", "project")
	if _, err := os.Stat(filepath.Join(payload, "memory", "note.md")); err != nil {
		t.Errorf("memory 没进回收站: %v", err)
	}

	// 恢复
	if err := e.trash.Restore(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projDir, "memory", "note.md")); err != nil {
		t.Errorf("memory 没恢复: %v", err)
	}
}

// TestPermissions 断言回收站目录 0700、meta.json 0600。
func TestPermissions(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root 下权限位不做断言")
	}
	e := newEnv(t)
	record, companion := e.makeSession(t, "p", "S1", `{"a":1}`)
	if _, err := e.trash.MoveSession(MoveSpec{Path: record, Companion: companion, SessionID: "S1", Cwd: "/home/u/proj"}); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(e.trashDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Errorf("回收站目录权限 = %o，期望 700", perm)
	}
	entries, err := e.trash.List()
	if err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(e.trashDir, entries[0].ID, "meta.json")
	fi, err = os.Stat(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("meta.json 权限 = %o，期望 600", perm)
	}
}

// TestPayloadKeepsOriginalPermissions 断言 payload 内文件**保留原权限**。
func TestPayloadKeepsOriginalPermissions(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root 下权限位不做断言")
	}
	e := newEnv(t)
	dir := filepath.Join(e.projectsDir, "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "S1.jsonl")
	if err := os.WriteFile(record, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := e.trash.MoveSession(MoveSpec{Path: record, SessionID: "S1", Cwd: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(e.trashDir, entry.ID, "payload", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("payload 内文件权限 = %o，期望 600（原权限）", perm)
	}
}

// TestValidEntryID 断言条目 id 的形态校验。
func TestValidEntryID(t *testing.T) {
	for _, id := range []string{"20260101T000000Z-session-S1", "abc"} {
		if !ValidEntryID(id) {
			t.Errorf("%q 应是合法条目 id", id)
		}
	}
	for _, id := range []string{"", "..", "a/b", `a\b`, "C:foo", "..x"} {
		if ValidEntryID(id) {
			t.Errorf("%q 不该是合法条目 id", id)
		}
	}
}

// TestDirSize 断言字节数算法：只算普通文件、递归、路径不存在时返回 0。
//
// **为什么单独测**：字节数有**两个**消费方 —— 回收站条目报的 Size 与预演报的
// 字节数。两边必须用同一个算法（`DirSize`），否则两个数字对不上。
func TestDirSize(t *testing.T) {
	root := t.TempDir()

	// 不存在的路径 → 0（附属目录大部分会话都没有）。
	if got := DirSize(filepath.Join(root, "nope")); got != 0 {
		t.Errorf("不存在的路径 DirSize = %d，期望 0", got)
	}

	// 空目录 → 0。
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := DirSize(empty); got != 0 {
		t.Errorf("空目录 DirSize = %d，期望 0", got)
	}

	// 嵌套目录 → 递归求和，且只算普通文件。
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(filepath.Join(nested, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "a.txt"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "sub", "b.txt"), make([]byte, 250), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DirSize(nested); got != 350 {
		t.Errorf("嵌套目录 DirSize = %d，期望 350（100 + 250）", got)
	}
}
