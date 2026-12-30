// Package sessionindex 扫描 Claude Code 的会话目录，产出会话元数据索引。
//
// # 定位：与 sessiondir 的分工（别把纪律推广错了）
//
// internal/sessiondir 是**反查**（已知 session id → 找 cwd）：读法是
// "取到第一个带顶层 cwd 的记录即停"，且**任何记录类型**都算数。
//
// 本包是**枚举**（列出全部会话 + 多个元数据字段），用的是**记录类型黑名单**：
// `aiTitle` 只在 `type == "ai-title"` 的记录里取。
//
// **黑名单只适用于本包**：sessiondir 的 resolver 仍按原样读 cwd、**不看记录
// 类型**——真实数据里每个文件第一条带 cwd 的记录 100% 是 `attachment`
// （见 openspec/changes/web-session-console/design.md §D1），把黑名单推广过去
// 会让 cwd **永远取不到**。两侧互相指认。
//
// # 纪律：字段级白名单
//
// 只读这些字段：
//
//   - 顶层 `cwd`（**任何**记录类型都允许取）
//   - `type == "ai-title"` 记录的 `aiTitle`
//   - 第一条带 `timestamp` 记录的 `timestamp`
//   - `type == "cost-state"` 记录的 `startTime` 与 `modelUsage` 里四类词元计数
//     （只用于用量汇总，不物化成本等其他字段）
//
// 其余一律不解码（`message` / `lastPrompt` …）——见
// internal/jsonlscan 的说明（永不返回 RawMessage，prompt 内容不进内存）。
//
// # 目录名的处理
//
// 项目目录名是**编码后的绝对路径**（`-home-user-workspace-proj`），它含用户名
// 与完整目录结构 → **比脱敏后的 cwd 泄露更多**。所以：
//
//   - 目录名**绝不**当作 cwd 的来源（cwd 只来自会话记录）
//   - 目录名**绝不**出现在对外响应里 → 对外一律用 [ProjectID] 算出的不透明 ID
package sessionindex

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Usage 是一个会话的累计词元用量。
//
// 四类与 internal/stats 的 SessionStats 同口径：输入 + 输出 + 缓存读 + 缓存写。
type Usage struct {
	// Input 是输入词元数。
	Input int64
	// Output 是输出词元数。
	Output int64
	// CacheRead 是缓存读词元数。
	CacheRead int64
	// CacheCreation 是缓存写词元数。
	CacheCreation int64
}

// Session 是一个会话记录文件的元数据。
type Session struct {
	// ID 是 session id（文件名去掉 `.jsonl` 后缀）。
	ID string
	// Cwd 是会话记录里的工作目录（**绝对路径，未脱敏**）。
	//
	// 脱敏由调用方（web 层）负责——本包不做展示层的事。
	Cwd string
	// Title 是 ai-title 记录的标题（没有则为空串）。
	Title string
	// Size 是记录文件的字节数。
	Size int64
	// ModTime 是记录文件的最后修改时间。
	//
	// **它是"最后活动"不是"开始时间"**——阈值批量删的依据就是它。
	ModTime time.Time
	// StartTime 是会话的**开始时间**（第一条带 timestamp 的记录的时间）。
	//
	// 取不到时是零值。
	//
	// **不用文件的 mtime 代替**：那是"最后修改"，不是开始时间。
	StartTime time.Time
	// Project 是所属项目的**不透明 ID**（不是目录名——见包注释）。
	Project string
	// Usage 是会话的累计词元用量（来自 `cost-state` 记录）。
	//
	// **nil 表示记录里没有可用的 `cost-state`**（活动会话、异常终止等）——
	// 与"有记录但计数全零"不同。
	Usage *Usage
}

// Project 是一个项目目录的聚合。
type Project struct {
	// ID 是不透明项目 ID（见 [ProjectID]）。
	ID string
	// Cwd 是该项目下**出现次数最多**的工作目录。
	//
	// **目录名绝不作为 cwd 的来源**——目录名是编码后的路径，编码规则不唯一
	//（`-` 与路径分隔符有歧义），反推不出真实路径。
	Cwd string
	// DistinctCwds 是该项目下出现过的**不同**工作目录数。
	//
	// 一个项目目录可能有多个 cwd（编码歧义的直接后果）→ 大于 1 时前端要标注。
	DistinctCwds int
	// SessionCount 是该项目下的会话数。
	SessionCount int
	// TotalSize 是该项目下所有会话记录的总体积（字节）。
	TotalSize int64
	// MemoryFiles 是该项目目录下 `memory/` 里的文件数。
	//
	// **memory 不属于会话**——它是项目的长期记忆。整项目删除时它也会被搬进
	// 回收站，所以前端必须先告诉用户"连带 N 个 memory 文件"。
	MemoryFiles int
}

// Index 是一次扫描的结果。
type Index struct {
	// Sessions 是全部会话，默认按 mtime 倒序（最近修改的在前）。
	Sessions []Session
	// Projects 是全部项目（含没有会话的空项目目录）。
	Projects []Project
	// ProjectsDirAvailable 为 false 表示 projects 目录不存在或不可读。
	//
	// **这不是错误**——Claude Code 还没被用过就是这种情况，接口返回空列表。
	ProjectsDirAvailable bool
}

// DefaultTTL 是索引缓存的默认有效期。
const DefaultTTL = 30 * time.Second

// Indexer 扫描会话目录并缓存索引。
//
// **零值不可用**——必须用 [New] 构造。
type Indexer struct {
	projectsDir string
	ttl         time.Duration
	now         func() time.Time

	mu       sync.Mutex
	cached   *Index
	cachedAt time.Time
	stamps   []dirStamp
}

// New 构造 Indexer，projectsDir 是 Claude Code 的会话目录（通常是
// ~/.claude/projects）。
func New(projectsDir string) *Indexer {
	return &Indexer{
		projectsDir: projectsDir,
		ttl:         DefaultTTL,
		now:         time.Now,
	}
}

// SetTTL 设置缓存有效期。<= 0 表示**不缓存**（每次都重扫）。
func (ix *Indexer) SetTTL(d time.Duration) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.ttl = d
}

// SetClock 注入时钟（测试用）。
func (ix *Indexer) SetClock(f func() time.Time) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.now = f
}

// ProjectsDir 返回索引器使用的会话目录。
func (ix *Indexer) ProjectsDir() string { return ix.projectsDir }

// Invalidate 让缓存失效。
//
// **删除会话后必须调用**——但**只在内容确实进了回收站之后**（删除失败时索引
// 不该变：那件事由调用方保证顺序）。
func (ix *Indexer) Invalidate() {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.cached = nil
	ix.cachedAt = time.Time{}
	ix.stamps = nil
}

// Index 返回索引。
//
// force 为 true 时**强制重扫**（对应 `?refresh=1`）。
//
// 缓存失效的三个条件：
//
//  1. TTL 到期
//  2. force
//  3. **目录状态变了**（projects 目录本身或任一项目子目录的 mtime 变化）
//
// 第 3 条不能只看顶层：用户在**已有项目**里新建会话只改**项目子目录**的
// mtime，顶层不变 → 只看顶层的话新会话 30 秒内出不来。
func (ix *Indexer) Index(force bool) *Index {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	now := ix.now()
	if !force && ix.cached != nil && ix.ttl > 0 && now.Sub(ix.cachedAt) < ix.ttl {
		if ix.stampsUnchanged() {
			return ix.cached
		}
	}

	idx, stamps := ix.scan()
	ix.cached = idx
	ix.cachedAt = now
	ix.stamps = stamps
	return idx
}

// stampsUnchanged 比较当前目录状态与上次扫描时的状态。
func (ix *Indexer) stampsUnchanged() bool {
	return sameStamps(ix.stamps, ix.readStamps())
}

// dirStamp 是一个目录的修改时间快照。
type dirStamp struct {
	// name 是子目录名（顶层目录用空串）。
	name string
	mod  time.Time
}

// readStamps 读当前目录状态快照。
//
// 统计：projects 目录本身 + 它的每个子目录。目录数是个位数到几十，
// stat 一次几乎免费。
func (ix *Indexer) readStamps() []dirStamp {
	var out []dirStamp
	if fi, err := os.Stat(ix.projectsDir); err == nil {
		out = append(out, dirStamp{name: "", mod: fi.ModTime()})
	}
	entries, err := os.ReadDir(ix.projectsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		fi, err := os.Stat(filepath.Join(ix.projectsDir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, dirStamp{name: e.Name(), mod: fi.ModTime()})
	}
	return out
}

// sameStamps 比较两份快照是否一致。
func sameStamps(a, b []dirStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].name != b[i].name || !a[i].mod.Equal(b[i].mod) {
			return false
		}
	}
	return true
}

// scan 扫一遍 projects 目录。
func (ix *Indexer) scan() (*Index, []dirStamp) {
	idx := &Index{Sessions: []Session{}, Projects: []Project{}}

	entries, err := os.ReadDir(ix.projectsDir)
	if err != nil {
		// projects 目录不存在 / 不可读 → **空索引，不是错误**。
		return idx, ix.readStamps()
	}
	idx.ProjectsDirAvailable = true

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dirName := e.Name()
		proj, sessions := scanProject(dirName, filepath.Join(ix.projectsDir, dirName))
		idx.Projects = append(idx.Projects, proj)
		idx.Sessions = append(idx.Sessions, sessions...)
	}

	// 默认排序：mtime 倒序（最近修改的在前）。
	sort.SliceStable(idx.Sessions, func(i, j int) bool {
		return idx.Sessions[i].ModTime.After(idx.Sessions[j].ModTime)
	})
	// 项目按体积倒序（大项目排前面，用户先看到占地方的）。
	sort.SliceStable(idx.Projects, func(i, j int) bool {
		if idx.Projects[i].TotalSize != idx.Projects[j].TotalSize {
			return idx.Projects[i].TotalSize > idx.Projects[j].TotalSize
		}
		return idx.Projects[i].ID < idx.Projects[j].ID
	})

	return idx, ix.readStamps()
}

// scanProject 扫一个项目目录。
//
// **空项目目录也要产出条目**（用户迟早会建一个还没产生会话的项目）。
func scanProject(dirName, dirPath string) (Project, []Session) {
	proj := Project{ID: ProjectID(dirName)}
	sessions := []Session{}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return proj, sessions
	}

	cwdCount := map[string]int{}
	for _, e := range entries {
		if e.IsDir() {
			continue // 附属目录 <session-id>/ 与 memory/ 都不是会话记录
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(name, ".jsonl")
		if !ValidSessionID(id) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sess := Session{
			ID:      id,
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Project: proj.ID,
		}
		readMetadata(filepath.Join(dirPath, name), &sess)
		if sess.Cwd != "" {
			cwdCount[sess.Cwd]++
		}
		sessions = append(sessions, sess)
	}

	// cwd 取**众数**；同数时按字典序取小的（保证结果稳定，不受 map 迭代顺序影响）。
	keys := make([]string, 0, len(cwdCount))
	for cwd := range cwdCount {
		keys = append(keys, cwd)
	}
	sort.Strings(keys)
	best, bestN := "", 0
	for _, cwd := range keys {
		if cwdCount[cwd] > bestN {
			best, bestN = cwd, cwdCount[cwd]
		}
	}
	proj.Cwd = best
	proj.DistinctCwds = len(cwdCount)
	proj.SessionCount = len(sessions)
	for _, s := range sessions {
		proj.TotalSize += s.Size
	}
	proj.MemoryFiles = countFiles(filepath.Join(dirPath, "memory"))
	return proj, sessions
}

// countFiles 数目录下的普通文件数（递归）。
//
// 数不到就当 0 —— memory 目录不存在是常态。
func countFiles(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

// ProjectID 返回项目目录名对应的不透明 ID。
//
// ID = 目录名的 sha256 前 8 位（十六进制）：
//
//   - **稳定**：目录名不变 → ID 不变
//   - **不可推**：拿到 ID 反推不出目录名
//   - **可反查**：服务端扫项目目录、逐个算哈希即可定位（见 [ResolveProjectDir]）
//
// **为什么不用序号**：序号依赖扫描顺序（目录增删会重排，用户刷新一次页面
// 同一个项目的 ID 就变了）；而且序号可枚举（1,2,3… → 遍历所有项目）。
func ProjectID(dirName string) string {
	sum := sha256.Sum256([]byte(dirName))
	return hex.EncodeToString(sum[:])[:8]
}

// ValidProjectID 判断项目 ID 的形态对不对。
//
// **必须是 8 位小写十六进制**——形态不对直接拒。这比"拒绝路径分隔符"更严：
// 客户端压根不能构造出别的形态。
func ValidProjectID(id string) bool {
	if len(id) != 8 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ValidSessionID 判断 session id 的形态对不对。
//
// session id 是 Claude Code 生成的 uuid。校验它是为了**杜绝路径穿越**：
//
//   - 路径分隔符（`/` `\`）——拼路径时会变成子目录
//   - 父目录引用（`..`）
//   - Windows 卷名（`C:`）——drive-relative 路径
//   - 绝对路径前缀（`/` `\` 已覆盖）
//
// 上限 255 是常规的文件名长度上限（NAME_MAX）。
func ValidSessionID(id string) bool {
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

// ResolveProjectDir 把项目 ID 反查成项目目录路径。
//
// 反查方式：遍历 projectsDir 下的子目录，逐个算哈希比对。目录数是个位数到
// 几十，代价可忽略——**不值得为它做缓存**（缓存会带来"目录增删后映射过期"
// 的新问题）。
//
// 找不到或形态不对时返回 ok=false。
func ResolveProjectDir(projectsDir, id string) (string, bool) {
	if projectsDir == "" || !ValidProjectID(id) {
		return "", false
	}
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if ProjectID(e.Name()) != id {
			continue
		}
		dir := filepath.Join(projectsDir, e.Name())
		// 项目目录**必须是真目录**：符号链接直接拒。
		//
		// 词法前缀检查挡不住指向外部的 symlink——那才是真正的穿越路径。
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		return dir, true
	}
	return "", false
}
