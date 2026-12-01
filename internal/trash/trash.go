// Package trash 实现 ccl 的回收站：删掉的会话先搬进这里，可以恢复。
//
// # 为什么要回收站
//
// 用户要解决的是**磁盘占用**（本机实测会话记录已涨到 206 MB，单个最大
// 44.9 MB）。所以删除必须是**移动**而不是复制——复制会让占用翻倍，白做。
//
// # 条目结构
//
//	~/.cc-launcher/trash/
//	  20261123T101500Z-session-<session-id>/
//	    meta.json          条目元数据（类型 / 原绝对路径 / 大小 / 时间）
//	    payload/
//	      session.jsonl     ← 原 <session-id>.jsonl
//	      companion/        ← 原 <session-id>/（有才建）
//	  20261123T101500Z-project-<project-id>/
//	    meta.json
//	    payload/
//	      project/          ← 原项目目录（整个目录作为一个单元搬）
//
// **payload 布局定死**：恢复时按固定布局还原即可，少一个可能填错的字段。
// 项目条目用 `payload/project/` 装**整个目录**，是为了让"恢复"变成一次
// 原子 rename（逐个子文件搬回去的话，中途失败会留下半还原的目录）。
//
// # 为什么 meta.json 最后写
//
// 先写 meta 的话，崩溃后会留下"有 meta 没内容"的空条目——7 天后被清掉，
// 用户永远不知道自己删过什么。反过来（先内容、后 meta）崩溃留下的是
// "有内容没 meta"的条目：**视为无效**，prune 时直接删、**不提供恢复**。
//
// # 为什么条目名里不放项目目录名
//
// 项目目录名是**编码后的绝对路径**（`-home-user-workspace-proj`），含用户名与
// 完整目录结构 → 比脱敏后的 cwd 泄露更多。而条目名会出现在回收站接口的
// 响应里 → 这里一律用**不透明项目 ID**代替。
//
// # 权限
//
// 回收站目录 0700、meta.json 0600、payload 内的文件**保留原权限**。
// 回收站里是完整的会话内容（对话里可能有 token、代码、私密路径），meta.json
// 里的 orig_path 还含用户名 → 必须是私有的。
package trash

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Kind 是回收站条目的类型。
const (
	// KindSession 是单个会话（记录文件 + 附属目录）。
	KindSession = "session"
	// KindProject 是整个项目目录。
	KindProject = "project"
)

const (
	// metaFileName 是条目的元数据文件名。
	metaFileName = "meta.json"
	// payloadDirName 是内容目录名。
	payloadDirName = "payload"
	// payloadTmpName 是内容目录的临时名。
	//
	// 跨文件系统时内容先落在这里，**flush 完再 rename 成 payload** —— 搬
	// 到一半的目录不该长得像"搬完了"。
	payloadTmpName = "payload.tmp"
	// sessionFileName 是会话记录在 payload 里的**固定**名字。
	sessionFileName = "session.jsonl"
	// companionDirName 是附属目录在 payload 里的**固定**名字。
	companionDirName = "companion"
	// projectDirName 是项目目录在 payload 里的名字。
	projectDirName = "project"
	// entryTimeLayout 是条目名里的时间戳格式（UTC）。
	entryTimeLayout = "20060102T150405Z"
	// copySuffix 是跨盘复制时的临时后缀。
	copySuffix = ".part"
)

// ErrInvalidEntry 表示条目缺 meta.json（搬了一半的残留）→ 不可恢复。
var ErrInvalidEntry = errors.New("回收站条目不完整（缺 meta.json），不可恢复")

// ErrPathOutsideProjects 表示 meta.json 记的原路径落在会话目录之外 → 拒绝恢复。
var ErrPathOutsideProjects = errors.New("回收站条目的原路径不在会话目录内，拒绝恢复")

// ErrTargetOccupied 表示原路径已被占用 → 不写任何东西。
var ErrTargetOccupied = errors.New("原路径已被占用")

// Meta 是条目的元数据（meta.json 的内容）。
//
// **orig_path 记绝对路径**——恢复要靠它。但它**绝不能出现在响应里**
// （spec：the original path MUST NOT appear in a response）。
//
// 响应里报的是 **cwd**（会话/项目的工作目录）——它脱敏后是 `~/...` 形式，
// **不含编码后的项目目录名**（目录名里含用户名，比脱敏后的 cwd 泄露更多）。
type Meta struct {
	// Kind 是条目类型（session / project）。
	Kind string `json:"kind"`
	// OrigPath 是内容的**绝对**原路径（**只进 meta.json，不进响应**）。
	OrigPath string `json:"orig_path"`
	// SessionID 是会话 id（kind=session 时有值）。
	SessionID string `json:"session_id,omitempty"`
	// ProjectID 是项目的**不透明** ID。
	ProjectID string `json:"project_id,omitempty"`
	// Cwd 是会话/项目的工作目录（**绝对路径**，展示时由调用方脱敏）。
	Cwd string `json:"cwd,omitempty"`
	// MTime 是原内容的最后修改时间（RFC 3339）。
	MTime string `json:"mtime"`
	// Title 是会话的标题（回收站列表要显示它）。
	//
	// 内容来自会话记录里的 ai-title 字段（**用户自己的文字**，不是会话正文）。
	Title string `json:"title,omitempty"`
	// StartTime 是原内容的**开始时间**（RFC 3339）。
	//
	// 与 MTime **来源不同**：StartTime 来自内容（会话第一条带 timestamp 的
	// 记录），MTime 来自文件系统（文件的 mtime）。两个都要留着 —— 恢复之后
	// 列表要能显示"这个会话什么时候开始、最后什么时候动过"。
	StartTime string `json:"start_time,omitempty"`
	// Size 是内容的字节数。
	Size int64 `json:"size"`
	// CreatedAt 是条目进回收站的时间（RFC 3339）。
	CreatedAt string `json:"created_at"`
}

// MoveSpec 是一次"搬进回收站"的描述。
type MoveSpec struct {
	// Path 是内容的绝对原路径（记录进 meta.json，恢复要用）。
	Path string
	// Companion 是会话附属目录的绝对路径（kind=session；不存在时为空）。
	Companion string
	// SessionID 是会话 id（kind=session）。
	SessionID string
	// ProjectID 是项目的**不透明** ID（**绝不用目录名**）。
	ProjectID string
	// Title 是会话的标题（列表里显示用）。
	Title string
	// StartTime 是内容的开始时间（会话第一条带 timestamp 的记录的时间）。
	//
	// 零值 = 不知道（记录里没有 timestamp）。
	StartTime time.Time
	// Cwd 是会话/项目的工作目录（**绝对路径**）。
	//
	// 为什么要记它：回收站列表要告诉用户"删的是哪个项目下的会话"，而
	// **原路径不能出现在响应里**（它是编码后的绝对路径，含用户名）。cwd
	// 脱敏后是 `~/...` 形式 → 列表报它。
	Cwd string
}

// Entry 是回收站里的一个条目。
type Entry struct {
	// ID 是条目标识（= 目录名），客户端用它来恢复。
	ID string
	// Kind 是条目类型（session / project）；无效条目为空串。
	Kind string
	// OrigPath 是内容的绝对原路径（**只用于恢复**——响应里不许出现）。
	OrigPath string
	// SessionID 是会话 id（kind=session 时有值）。
	SessionID string
	// ProjectID 是项目的不透明 ID。
	ProjectID string
	// Cwd 是会话/项目的工作目录（**绝对路径**——展示时由调用方脱敏）。
	Cwd string
	// MTime 是原内容的最后修改时间。
	MTime time.Time
	// Title 是会话的标题（可能为空）。
	Title string
	// StartTime 是原内容的开始时间（零值 = 不知道）。
	StartTime time.Time
	// Size 是占用字节数。
	Size int64
	// CreatedAt 是条目进回收站的时间。
	CreatedAt time.Time
	// Valid 为 false 表示条目**没有 meta.json** → 不可恢复。
	Valid bool

	// sortKey 是排序键（条目目录的 mtime，纳秒精度）。
	//
	// **不能用 CreatedAt 排**：created_at 只到秒（RFC 3339），同一秒里创建
	// 的多个条目会撞在一起，而撞在一起时的先后由**目录名**决定（ReadDir 按
	// 名字排）—— 目录名里的时间戳与 created_at 是两次独立的取时，可能差一秒
	// → "最新的在最前"就失真了（2026-11-30 实测：删除与阈值删落在同一秒，
	// 列表把最早的那条排到了最前）。
	//
	// 目录 mtime 是纳秒精度的"实际创建时刻"，且是文件系统的权威说法。
	sortKey time.Time
}

// Logger 是日志函数（默认 [log.Printf]）。
type Logger func(format string, args ...any)

// Trash 是回收站。
//
// **零值不可用**——必须用 [New] 构造。
type Trash struct {
	dir         string
	projectsDir string
	now         func() time.Time
	// rename 是可注入的 rename —— 测试用它模拟跨文件系统（EXDEV）。
	rename func(oldpath, newpath string) error
	logf   Logger
}

// New 构造 Trash。
//
// dir 是回收站目录（通常是 ~/.cc-launcher/trash）；projectsDir 是 Claude Code
// 的会话目录（通常是 ~/.claude/projects）——恢复时用它校验原路径。
func New(dir, projectsDir string) *Trash {
	return &Trash{
		dir:         dir,
		projectsDir: projectsDir,
		now:         time.Now,
		rename:      os.Rename,
		logf:        log.Printf,
	}
}

// Dir 返回回收站目录。
func (t *Trash) Dir() string { return t.dir }

// SetClock 注入时钟（测试用）。
func (t *Trash) SetClock(f func() time.Time) { t.now = f }

// SetRename 注入 rename（测试用：模拟跨文件系统的 EXDEV 回退）。
func (t *Trash) SetRename(f func(oldpath, newpath string) error) { t.rename = f }

// SetLogger 注入日志函数。
func (t *Trash) SetLogger(f Logger) {
	if f == nil {
		f = log.Printf
	}
	t.logf = f
}

// Ensure 按需创建回收站目录，权限 0700。
//
// **显式 chmod**：不依赖 MkdirAll 的默认权限、也不依赖 umask —— 实测兄弟
// 目录 ~/.cc-launcher/providers 就是 0755，不能假设新建的子目录也会是 0700。
func (t *Trash) Ensure() error {
	if t.dir == "" {
		return errors.New("回收站目录未配置")
	}
	if err := os.MkdirAll(t.dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(t.dir, 0o700)
}

// MoveSession 把一个会话搬进回收站。
//
// spec 描述要搬的东西：记录文件（spec.Path）+ 附属目录（spec.Companion）。
//
// **附属目录先搬**：它失败就整体放弃（会话原封不动）。
//
// # 失败时的回滚
//
// 每一步失败都要把**已经搬走的东西放回去**——否则"搬了一半"会把会话记录
// 一起删掉（数据直接没了）。
//
// 例外：meta.json 写失败时**不删条目**——内容已经在回收站里了，删掉等于
// 永久丢失。那种条目缺 meta → 无效 → prune 时清掉，但内容至少留到那时。
func (t *Trash) MoveSession(spec MoveSpec) (*Entry, error) {
	sessionPath := spec.Path
	if sessionPath == "" {
		return nil, errors.New("会话路径为空")
	}
	fi, err := os.Stat(sessionPath)
	if err != nil {
		return nil, err
	}

	entryDir, createdAt, err := t.uniqueEntryDir(KindSession, spec.SessionID)
	if err != nil {
		return nil, err
	}

	payloadTmp := filepath.Join(entryDir, payloadTmpName)
	if err := os.MkdirAll(payloadTmp, 0o700); err != nil {
		t.discardEntry(entryDir)
		return nil, err
	}

	// 附属目录**先**搬。
	var companion movedFile
	if spec.Companion != "" {
		if _, err := os.Lstat(spec.Companion); err == nil {
			companion = movedFile{orig: spec.Companion, to: filepath.Join(payloadTmp, companionDirName)}
			copied, err := t.moveInto(spec.Companion, companion.to)
			if err != nil {
				// 附属目录搬失败 → **整个操作放弃，原封不动**。
				t.discardEntry(entryDir)
				return nil, fmt.Errorf("搬附属目录失败: %w", err)
			}
			companion.done, companion.copied = true, copied
		}
	}

	// 再搬记录文件。
	record := movedFile{orig: sessionPath, to: filepath.Join(payloadTmp, sessionFileName)}
	copied, err := t.moveInto(sessionPath, record.to)
	if err != nil {
		t.rollback(companion)
		t.discardEntry(entryDir)
		return nil, fmt.Errorf("搬会话记录失败: %w", err)
	}
	record.done, record.copied = true, copied

	// payload.tmp → payload。
	if err := t.rename(payloadTmp, filepath.Join(entryDir, payloadDirName)); err != nil {
		// 落定失败 → **两个都搬回去**（否则 discardEntry 会把会话记录一起删掉）。
		t.rollback(companion)
		t.rollback(record)
		t.discardEntry(entryDir)
		return nil, fmt.Errorf("落定 payload 失败: %w", err)
	}

	// meta.json **最后写**。
	payloadDir := filepath.Join(entryDir, payloadDirName)
	meta := Meta{
		Kind:      KindSession,
		OrigPath:  sessionPath,
		SessionID: spec.SessionID,
		ProjectID: spec.ProjectID,
		Title:     spec.Title,
		Cwd:       spec.Cwd,
		MTime:     fi.ModTime().Format(time.RFC3339),
		StartTime: formatTime(spec.StartTime),
		Size:      DirSize(payloadDir),
		CreatedAt: createdAt.Format(time.RFC3339),
	}
	if err := t.writeMeta(entryDir, meta); err != nil {
		// **不删条目**：内容已经在回收站里了，删掉等于永久丢失。
		// 这种条目缺 meta → 无效、不可恢复，prune 时清掉。
		t.logf("trash: 条目 %s 写 meta.json 失败（内容保留但不可恢复）: %v", entryDir, err)
		return nil, fmt.Errorf("写 meta.json 失败: %w", err)
	}

	// 跨盘复制路径：原文件**最后**才删（meta.json 写好之后）。
	t.removeOriginals(companion, record)

	return t.entryFromMeta(entryDir, meta), nil
}

// movedFile 记录一次"搬"的状态，用于失败时回滚。
type movedFile struct {
	// orig 是原路径。
	orig string
	// to 是搬到了哪。
	to string
	// copied 为 true 表示走的是复制路径（原件还在原地）。
	copied bool
	// done 表示确实搬了。
	done bool
}

// rollback 把搬走的东西放回去。
//
// copied 为 true（复制路径）→ 原件还在原地，只要删掉副本。
// 否则 → rename 回去。
func (t *Trash) rollback(m movedFile) {
	if !m.done {
		return
	}
	if m.copied {
		_ = os.RemoveAll(m.to)
		return
	}
	if err := t.rename(m.to, m.orig); err != nil {
		t.logf("trash: 回滚 %s 失败: %v", m.orig, err)
	}
}

// removeOriginals 删掉复制路径下的原件。
//
// **只在 meta.json 写好之后调用**——"先复制、最后删原件"才能保证搬被打断
// 时原件还在，而不是两边都没有。
func (t *Trash) removeOriginals(ms ...movedFile) {
	for _, m := range ms {
		if !m.done || !m.copied {
			continue
		}
		if err := os.RemoveAll(m.orig); err != nil {
			t.logf("trash: 删除原文件失败 %s: %v", m.orig, err)
		}
	}
}

// MoveProject 把整个项目目录搬进回收站。
//
// spec.Path 是项目目录的绝对路径；spec.ProjectID 是项目的**不透明** ID
// （绝不用目录名——目录名是编码后的绝对路径）。
func (t *Trash) MoveProject(spec MoveSpec) (*Entry, error) {
	projectDir := spec.Path
	if projectDir == "" {
		return nil, errors.New("项目目录为空")
	}
	fi, err := os.Stat(projectDir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s 不是目录", projectDir)
	}

	entryDir, createdAt, err := t.uniqueEntryDir(KindProject, spec.ProjectID)
	if err != nil {
		return nil, err
	}
	payloadTmp := filepath.Join(entryDir, payloadTmpName)
	if err := os.MkdirAll(payloadTmp, 0o700); err != nil {
		t.discardEntry(entryDir)
		return nil, err
	}

	// 整个项目目录作为一个单元搬（恢复时一次 rename 还原）。
	project := movedFile{orig: projectDir, to: filepath.Join(payloadTmp, projectDirName)}
	copied, err := t.moveInto(projectDir, project.to)
	if err != nil {
		t.discardEntry(entryDir)
		return nil, fmt.Errorf("搬项目目录失败: %w", err)
	}
	project.done, project.copied = true, copied

	if err := t.rename(payloadTmp, filepath.Join(entryDir, payloadDirName)); err != nil {
		// 落定失败 → 把项目目录搬回去（否则 discardEntry 会把它一起删掉）。
		t.rollback(project)
		t.discardEntry(entryDir)
		return nil, fmt.Errorf("落定 payload 失败: %w", err)
	}

	payloadDir := filepath.Join(entryDir, payloadDirName)
	meta := Meta{
		Kind:      KindProject,
		OrigPath:  projectDir,
		ProjectID: spec.ProjectID,
		Title:     spec.Title,
		Cwd:       spec.Cwd,
		MTime:     fi.ModTime().Format(time.RFC3339),
		StartTime: formatTime(spec.StartTime),
		Size:      DirSize(payloadDir),
		CreatedAt: createdAt.Format(time.RFC3339),
	}
	if err := t.writeMeta(entryDir, meta); err != nil {
		// **不删条目**：内容已经在回收站里了，删掉等于永久丢失。
		t.logf("trash: 条目 %s 写 meta.json 失败（内容保留但不可恢复）: %v", entryDir, err)
		return nil, fmt.Errorf("写 meta.json 失败: %w", err)
	}

	t.removeOriginals(project)

	return t.entryFromMeta(entryDir, meta), nil
}

// List 列出回收站里的条目。
//
// **缺 meta.json 的条目也算条目**（Valid=false）：它们是"搬了一半"的残留，
// prune 会直接删掉——但列出来才能让用户知道回收站里还有半成品。
//
// 回收站目录不存在 → 空列表（不是错误）。
func (t *Trash) List() ([]Entry, error) {
	out := []Entry{}
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		entryDir := filepath.Join(t.dir, e.Name())
		created := time.Time{}
		if info, ierr := e.Info(); ierr == nil {
			created = info.ModTime()
		}
		meta, err := readMeta(entryDir)
		if err != nil {
			// 无效条目（缺 meta.json / meta 坏了）。
			out = append(out, Entry{
				ID:        e.Name(),
				Size:      DirSize(filepath.Join(entryDir, payloadDirName)),
				CreatedAt: created,
				sortKey:   created,
				Valid:     false,
			})
			continue
		}
		entry := *t.entryFromMeta(entryDir, meta)
		entry.sortKey = created
		out = append(out, entry)
	}
	// 按进回收站的时间倒序（新的在前）。
	//
	// 排序键是**目录 mtime**（纳秒精度），不是 meta 里的 created_at（只到秒）——
	// 同一秒里创建的多个条目靠 created_at 分不开（见 Entry.sortKey 的注释）。
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].sortKey.After(out[j].sortKey)
	})
	return out, nil
}

// Restore 把条目恢复回原路径。
//
// 流程：
//
//  1. 校验条目 id 的形态（不含路径分隔符 / `..`）
//  2. 读 meta.json —— **没有 meta 的条目不可恢复**
//  3. 校验原路径落在会话目录之内 —— 不在则拒绝**并记日志**
//  4. 原路径已被占用 → 明确报错、**不写任何东西**
//  5. 按固定 payload 布局搬回去
func (t *Trash) Restore(id string) error {
	if !ValidEntryID(id) {
		return errors.New("回收站条目标识不合法")
	}
	entryDir := filepath.Join(t.dir, id)
	if fi, err := os.Lstat(entryDir); err != nil || !fi.IsDir() {
		return os.ErrNotExist
	}
	meta, err := readMeta(entryDir)
	if err != nil {
		return ErrInvalidEntry
	}
	// meta.json 是**外部可改的文件** → 原路径必须校验。
	if !t.withinProjects(meta.OrigPath) {
		t.logf("trash: 拒绝恢复条目 %s——原路径 %s 不在会话目录内", id, meta.OrigPath)
		return ErrPathOutsideProjects
	}
	payloadDir := filepath.Join(entryDir, payloadDirName)

	switch meta.Kind {
	case KindSession:
		return t.restoreSession(entryDir, payloadDir, meta)
	case KindProject:
		return t.restoreProject(entryDir, payloadDir, meta)
	default:
		return fmt.Errorf("未知的条目类型 %q", meta.Kind)
	}
}

// restoreSession 把会话的记录文件与附属目录搬回原处。
func (t *Trash) restoreSession(entryDir, payloadDir string, meta Meta) error {
	recordSrc := filepath.Join(payloadDir, sessionFileName)
	if _, err := os.Lstat(recordSrc); err != nil {
		return ErrInvalidEntry
	}
	companionSrc := filepath.Join(payloadDir, companionDirName)
	hasCompanion := false
	if _, err := os.Lstat(companionSrc); err == nil {
		hasCompanion = true
	}

	// 目标占用检查：**先查全**再动任何东西。
	if _, err := os.Lstat(meta.OrigPath); err == nil {
		return fmt.Errorf("%w: %s", ErrTargetOccupied, meta.OrigPath)
	}
	companionDst := ""
	if hasCompanion {
		companionDst = strings.TrimSuffix(meta.OrigPath, ".jsonl")
		if _, err := os.Lstat(companionDst); err == nil {
			return fmt.Errorf("%w: %s", ErrTargetOccupied, companionDst)
		}
	}

	if err := t.moveBack(recordSrc, meta.OrigPath); err != nil {
		return fmt.Errorf("恢复记录文件失败: %w", err)
	}
	if hasCompanion {
		if err := t.moveBack(companionSrc, companionDst); err != nil {
			// 记录文件已经搬回去了 —— 附属目录恢复失败：条目留在原地，
			// 用户可以再试一次（记录文件已在原处 → 下次会报"原路径被占用"，
			// 但内容没丢）。
			return fmt.Errorf("恢复附属目录失败: %w", err)
		}
	}
	t.discardEntry(entryDir)
	return nil
}

// restoreProject 把项目目录搬回原处。
func (t *Trash) restoreProject(entryDir, payloadDir string, meta Meta) error {
	projectSrc := filepath.Join(payloadDir, projectDirName)
	if _, err := os.Lstat(projectSrc); err != nil {
		return ErrInvalidEntry
	}
	if _, err := os.Lstat(meta.OrigPath); err == nil {
		return fmt.Errorf("%w: %s", ErrTargetOccupied, meta.OrigPath)
	}
	if err := os.MkdirAll(filepath.Dir(meta.OrigPath), 0o755); err != nil {
		return err
	}
	if err := t.moveBack(projectSrc, meta.OrigPath); err != nil {
		return fmt.Errorf("恢复项目目录失败: %w", err)
	}
	t.discardEntry(entryDir)
	return nil
}

// Prune 删掉进回收站时间早于 cutoff 的条目，返回删除的条目数。
//
// 条目年龄用**目录的 mtime**判定（文件系统的事实），meta 里的 created_at
// 只作参考。
func (t *Trash) Prune(cutoff time.Time) (int, error) {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(t.dir, e.Name())); err != nil {
			t.logf("trash: 清理条目 %s 失败: %v", e.Name(), err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// Empty 清空回收站，返回删除的条目数。
func (t *Trash) Empty() (int, error) {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	var firstErr error
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(t.dir, e.Name())); err != nil {
			t.logf("trash: 清空条目 %s 失败: %v", e.Name(), err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// ---------------------------------------------------------------------------
// 内部实现
// ---------------------------------------------------------------------------

// uniqueEntryDir 找一个没被占用的条目目录。
//
// 用 os.Mkdir（不是 MkdirAll）建 —— 撞名时 Mkdir 返回 EEXIST，天然是原子的。
func (t *Trash) uniqueEntryDir(kind, id string) (string, time.Time, error) {
	if err := t.Ensure(); err != nil {
		return "", time.Time{}, err
	}
	// **取一次时间，两处用**：目录名里的时间戳与 meta.json 的 created_at
	// 必须是同一个时刻。两次取时跨秒的话，两者会差一秒 → 列表排序错乱
	// （见 Entry.sortKey 的注释）。
	now := t.now()
	base := now.UTC().Format(entryTimeLayout) + "-" + kind + "-" + id
	for i := 0; i < 100; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		dir := filepath.Join(t.dir, name)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, now, nil
		}
		if !os.IsExist(err) {
			return "", time.Time{}, err
		}
	}
	return "", time.Time{}, errors.New("回收站条目名冲突")
}

// moveInto 把 src 搬到 dst。
//
// 同盘 → rename（原子）。
// 跨盘（EXDEV）→ 复制到 dst+".part" → flush → rename 成 dst → **原文件保留**
// （调用方在 meta.json 写好之后统一删——"先复制、最后删原件"才能保证中断时
// 原件还在）。
//
// 返回 true 表示走了复制路径（原文件还在原地）。
func (t *Trash) moveInto(src, dst string) (bool, error) {
	err := t.rename(src, dst)
	if err == nil {
		return false, nil
	}
	if !isExdev(err) {
		return false, err
	}
	part := dst + copySuffix
	if err := copyPath(src, part); err != nil {
		_ = os.RemoveAll(part)
		return true, err
	}
	if err := t.rename(part, dst); err != nil {
		_ = os.RemoveAll(part)
		return true, err
	}
	return true, nil
}

// moveBack 把回收站里的内容搬回原处。
//
// **必须处理跨文件系统**：回收站目录与会话目录**不一定在同一个盘上** ——
// 实测（2026-11-30）会话目录是容器里的 bind mount → 另一个设备 → 直接
// os.Rename 报 `invalid cross-device link`，恢复直接失败。
//
// 走的是与"搬进回收站"同一条回退路径：复制 → flush → rename → 最后删掉
// 回收站里的那份（复制成功之后才删原件）。
func (t *Trash) moveBack(src, dst string) error {
	copied, err := t.moveInto(src, dst)
	if err != nil {
		return err
	}
	if copied {
		// 复制路径：回收站里的那份已经复制到位 → 删掉它。
		if err := os.RemoveAll(src); err != nil {
			t.logf("trash: 删除回收站里的副本失败 %s: %v", src, err)
		}
	}
	return nil
}

// writeMeta 写条目的 meta.json（权限 0600，原子写）。
func (t *Trash) writeMeta(entryDir string, m Meta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(entryDir, ".meta.json.tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// CreateTemp 建的是 0600，但显式 chmod 一遍（不依赖 umask 推断）。
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(entryDir, metaFileName))
}

// readMeta 读条目的 meta.json。
//
// 没有 / 读不了 / 解析失败 → 报错（调用方据此判定"无效条目"）。
func readMeta(entryDir string) (Meta, error) {
	var m Meta
	data, err := os.ReadFile(filepath.Join(entryDir, metaFileName))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.Kind == "" || m.OrigPath == "" {
		return m, ErrInvalidEntry
	}
	return m, nil
}

// entryFromMeta 把 meta 组装成对外的条目。
func (t *Trash) entryFromMeta(entryDir string, m Meta) *Entry {
	e := &Entry{
		ID:        filepath.Base(entryDir),
		Kind:      m.Kind,
		OrigPath:  m.OrigPath,
		SessionID: m.SessionID,
		ProjectID: m.ProjectID,
		Title:     m.Title,
		Cwd:       m.Cwd,
		Size:      m.Size,
		Valid:     true,
	}
	if ts, err := time.Parse(time.RFC3339, m.MTime); err == nil {
		e.MTime = ts
	}
	if ts, err := time.Parse(time.RFC3339, m.StartTime); err == nil {
		e.StartTime = ts
	}
	if ts, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
		e.CreatedAt = ts
	}
	return e
}

// discardEntry 删掉一个条目目录（失败只记日志）。
func (t *Trash) discardEntry(entryDir string) {
	if err := os.RemoveAll(entryDir); err != nil {
		t.logf("trash: 清理条目目录失败 %s: %v", entryDir, err)
	}
}

// withinProjects 判断 p 是否落在会话目录之内。
//
// 照抄 internal/web/paths.go 的 providerPath 写法：**Abs + 前缀 + 分隔符**。
// 不要用 filepath.Rel "不以 .. 开头"——`..foo` 这种兄弟目录名会被误拒。
func (t *Trash) withinProjects(p string) bool {
	if t.projectsDir == "" || p == "" {
		return false
	}
	absDir, err := filepath.Abs(t.projectsDir)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	return strings.HasPrefix(absPath, absDir+string(os.PathSeparator))
}

// ValidEntryID 判断回收站条目 id 的形态对不对。
//
// 条目 id 就是目录名 → 必须挡住路径分隔符与 `..`。
func ValidEntryID(id string) bool {
	if id == "" || len(id) > 255 {
		return false
	}
	if strings.ContainsAny(id, `/\:`) {
		return false
	}
	if strings.Contains(id, "..") {
		return false
	}
	if strings.TrimSpace(id) != id {
		return false
	}
	return true
}

// isExdev 判断错误是不是"跨文件系统"。
func isExdev(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// DirSize 递归算目录占用的字节数（只算普通文件）。
//
// **导出**是因为「字节数」这件事必须有**一个**事实来源：回收站条目报的 Size
// 与预演报的字节数都得用它。两份递归求和实现迟早漂移，届时两个数字对不上 ——
// 那比不报数字更让人不信任。
//
// 路径**不存在**时返回 0（WalkDir 报错即跳过）—— 附属目录大部分会话都没有。
func DirSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 读不到就跳过
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// ---------------------------------------------------------------------------
// 跨文件系统复制
// ---------------------------------------------------------------------------

// copyPath 递归复制 src 到 dst（dst 不该存在）。
//
// 文件复制完 **fsync**（"flush"）→ 调用方再 rename 成正式名字。
// 权限位保留原样。
func copyPath(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		// 符号链接：复制链接本身（不跟随）。
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case fi.IsDir():
		if err := os.MkdirAll(dst, fi.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		// 目录的 mtime 要**在内容拷完之后**还原（拷内容会更新它）。
		return preserveTimes(dst, fi.ModTime())
	case fi.Mode().IsRegular():
		if err := copyFile(src, dst, fi.Mode().Perm()); err != nil {
			return err
		}
		return preserveTimes(dst, fi.ModTime())
	default:
		// 设备文件 / socket 之类：会话目录里不会有，跳过。
		return nil
	}
}

// formatTime 把时间格式化成 RFC 3339；零值返回空串。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// preserveTimes 把 path 的修改时间设成 mtime。
//
// **为什么必须做**：跨文件系统恢复走的是"复制"路径，复制出来的是**新文件**
// —— 它的 mtime 是**复制时刻**，不是会话原本的修改时间 → 恢复之后"最后修改"
// 变成了恢复时间（用户一眼就能看出不对：会话突然变成"刚刚"）。
//
// atime 没有单独保留（会话文件不被读成热数据，atime 意义不大）。
func preserveTimes(path string, mtime time.Time) error {
	return os.Chtimes(path, mtime, mtime)
}

// copyFile 复制文件，保留权限，写完 fsync。
func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	// flush：数据真正落盘，之后 rename 才是安全的。
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// OpenFile 的 mode 会被 umask 改 → 显式 chmod 还原。
	return os.Chmod(dst, mode)
}
