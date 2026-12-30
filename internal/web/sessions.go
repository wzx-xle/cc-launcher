package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cc-launcher/internal/pathutil"
	"cc-launcher/internal/sessionindex"
	"cc-launcher/internal/stats"
	"cc-launcher/internal/trash"
)

// 会话视图的 HTTP 接口。
//
// # 脱敏是这一层的硬约束
//
// 控制台挂在 :4318，**只看 token 就能从局域网访问**。所以响应里：
//
//   - cwd 一律过 [pathutil.Shorten] → `~/...`
//   - 项目**目录名**一个字节都不能出现（它是编码后的绝对路径，含用户名）
//     → 改用不透明项目 ID
//   - 回收站条目的原路径同样脱敏
//
// 详见 openspec/changes/web-session-console/design.md §D12。
//
// # 路径白名单
//
// **客户端永远不提供路径**：只提供项目 ID 与 session id，服务端自己反查目录、
// 自己拼路径、再复核路径落在会话目录之内。照抄 paths.go 的 providerPath 写法
// （Abs + 前缀 + 分隔符），不用 filepath.Rel 的"不以 .. 开头"。

// sessionItem 是 GET /api/sessions 里的一个会话项。
type sessionItem struct {
	// ID 是 session id。
	ID string `json:"id"`
	// Cwd 是工作目录（**已脱敏**成 `~/...`）。
	Cwd string `json:"cwd"`
	// Title 是标题（没有时为空串）。
	Title string `json:"title"`
	// Size 是记录文件的字节数。
	Size int64 `json:"size"`
	// ModTime 是最后修改时间（RFC 3339）。
	ModTime string `json:"mod_time"`
	// StartTime 是会话的开始时间（RFC 3339）；没有则为空串。
	StartTime string `json:"start_time"`
	// Project 是**不透明**的项目 ID（不是目录名）。
	Project string `json:"project"`
	// Usage 是会话的累计词元用量；没有 `cost-state` 记录时为 null（字段始终存在）。
	Usage *sessionUsage `json:"usage"`
}

// sessionUsage 是会话项的词元用量。
//
// 字段名与 [usageWindow]（`GET /api/providers/{name}/usage`）对齐；
// `cache_ratio` 在总量为零时为 null（不是 0）——与 usage.go 的约定一致。
type sessionUsage struct {
	// Total 是四类词元之和。
	Total int64 `json:"total"`
	// Input 是输入词元数。
	Input int64 `json:"input"`
	// Output 是输出词元数。
	Output int64 `json:"output"`
	// CacheRead 是缓存读词元数。
	CacheRead int64 `json:"cache_read"`
	// CacheCreation 是缓存写词元数。
	CacheCreation int64 `json:"cache_creation"`
	// CacheRatio 是缓存词元占总词元的比例（0~1）；总量为零时为 null。
	CacheRatio *float64 `json:"cache_ratio"`
}

// sessionUsageOf 把索引里的用量转成响应结构。
//
// total 与 cache_ratio 直接复用 [stats.SessionStats] 的 TotalTokens / CacheRatio
// —— 与用量视图、ccl stats 同一套口径，不另写公式。
func sessionUsageOf(u *sessionindex.Usage) *sessionUsage {
	if u == nil {
		return nil
	}
	ss := stats.SessionStats{
		InputTokens:  u.Input,
		OutputTokens: u.Output,
		CacheCreate:  u.CacheCreation,
		CacheRead:    u.CacheRead,
	}
	out := &sessionUsage{
		Total:         ss.TotalTokens(),
		Input:         u.Input,
		Output:        u.Output,
		CacheRead:     u.CacheRead,
		CacheCreation: u.CacheCreation,
	}
	if r, ok := ss.CacheRatio(); ok {
		out.CacheRatio = &r
	}
	return out
}

// projectItem 是 GET /api/sessions 里的一个项目项。
type projectItem struct {
	// ID 是不透明项目 ID。
	ID string `json:"id"`
	// Cwd 是工作目录（**已脱敏**）。
	Cwd string `json:"cwd"`
	// DistinctCwds 是出现过的不同工作目录数（>1 说明编码有歧义）。
	DistinctCwds int `json:"distinct_cwds"`
	// SessionCount 是会话数。
	SessionCount int `json:"session_count"`
	// TotalSize 是总体积（字节）。
	TotalSize int64 `json:"total_size"`
	// MemoryFiles 是项目 memory/ 里的文件数（整项目删除会连带删掉它们）。
	MemoryFiles int `json:"memory_files"`
}

// sessionsResponse 是 GET /api/sessions 的响应体。
type sessionsResponse struct {
	// Sessions 是全部会话。
	Sessions []sessionItem `json:"sessions"`
	// Projects 是全部项目（含没有会话的空项目）。
	Projects []projectItem `json:"projects"`
	// ProjectsDirAvailable 为 false 表示会话目录不可用（还没被 Claude Code
	// 用过、或路径配错了）。
	ProjectsDirAvailable bool `json:"projects_dir_available"`
}

// deleteResponse 是删除接口的响应体。
type deleteResponse struct {
	// Deleted 是删除的会话数。
	Deleted int `json:"deleted"`
	// Bytes 是搬进回收站的字节数。
	Bytes int64 `json:"bytes"`
}

// pruneResponse 是 POST /api/sessions/prune 的响应体。
type pruneResponse struct {
	// Deleted 是成功进回收站的会话数。
	Deleted int `json:"deleted"`
	// Failed 是没搬成的会话数（部分失败要看得见）。
	Failed int `json:"failed"`
	// Bytes 是搬进回收站的字节数。
	Bytes int64 `json:"bytes"`
}

// pruneMaxDays 是阈值删除允许的最大天数（10 年）。
//
// **上限不只是防溢出**，更是堵死「一个请求删光全部历史」—— 阈值删除是控制台上
// 唯一一个没有逐条确认的批量入口。真要清空，逐个项目走「删除整个项目」：那条路
// 有确认框、会报出连带删掉几个 memory 文件、每一步都可见。
//
// 3650 × 24 × 3600 × 1e9 ns = 3.15e17 ns，远小于 int64 上限 9.22e18 → 不会溢出。
const pruneMaxDays = 3650

// pruneTarget 是待删的一个会话（**服务端内部**，路径绝不进响应）。
type pruneTarget struct {
	// Sess 是索引里的会话元数据。
	Sess sessionindex.Session
	// RecordPath 是会话记录文件的路径。
	RecordPath string
	// CompanionPath 是附属目录的路径。
	CompanionPath string
	// Bytes 是「记录文件 + 附属目录」的字节数。
	Bytes int64
}

// prunePlan 是一次阈值删除的**计划**。
type prunePlan struct {
	// Days 是请求的天数。
	Days int
	// Cutoff 是判定「够旧」的界限。
	Cutoff time.Time
	// Targets 是待删的会话。
	Targets []pruneTarget
	// Failed 是**数得出来但搬不了**的会话数（项目目录反查不到等）。
	Failed int
	// Bytes 是待搬走的总字节数。
	Bytes int64
}

// prunePreviewResponse 是**预演**（dry_run）的响应体。
type prunePreviewResponse struct {
	// DryRun 恒为 true —— 让客户端能确认这是预演、不是结果。
	DryRun bool `json:"dry_run"`
	// WouldDelete 是**将会**进回收站的会话数。
	WouldDelete int `json:"would_delete"`
	// WouldFail 是**数得出来但搬不了**的会话数。
	WouldFail int `json:"would_fail"`
	// Bytes 是**将会**搬走的字节数。
	Bytes int64 `json:"bytes"`
	// Sessions 是待删的会话清单。
	Sessions []prunePreviewItem `json:"sessions"`
}

// prunePreviewItem 是预演清单里的一个会话。
//
// # 脱敏口径与 GET /api/sessions 完全一致
//
// cwd 过 [pathutil.Shorten]、project 是不透明 ID、**没有路径字段** —— 预演
// 清单不能比列表接口多泄露任何东西。
type prunePreviewItem struct {
	// ID 是 session id。
	ID string `json:"id"`
	// Project 是**不透明**的项目 ID（不是目录名）。
	Project string `json:"project"`
	// Cwd 是工作目录（**已脱敏**成 `~/...`）。
	Cwd string `json:"cwd"`
	// Title 是标题（没有时为空串）。
	Title string `json:"title"`
	// Size 是记录文件的字节数。
	Size int64 `json:"size"`
	// ModTime 是最后修改时间（RFC 3339）。
	ModTime string `json:"mod_time"`
}

// trashItem 是 GET /api/sessions/trash 里的一个条目。
//
// # 为什么报 cwd 而不是原路径
//
// **原路径绝不能出现在响应里**（spec：the original path MUST NOT appear in a
// response）：它是编码后的绝对路径
// （`~/.claude/projects/-home-user-workspace-proj/S1.jsonl`），**里面含项目
// 目录名 → 含用户名**。而 `pathutil.Shorten` 只去掉 home 前缀，**挡不住
// 目录名**——只脱敏原路径是**不够**的。
//
// 所以响应里报**工作目录**（脱敏成 `~/...`）：它不含编码目录名，用户也能
// 认出"删的是哪个项目下的会话"。原路径只留在 meta.json 里（恢复要用）。
type trashItem struct {
	// ID 是条目标识（恢复时用它）。
	ID string `json:"id"`
	// Kind 是条目类型（session / project）。
	Kind string `json:"kind"`
	// Cwd 是会话/项目的工作目录（**已脱敏**成 `~/...`）。
	Cwd string `json:"cwd"`
	// Title 是会话的标题（kind=session 时有值；项目条目为空）。
	Title string `json:"title,omitempty"`
	// SessionID 是会话 id（kind=session 时有值）。
	SessionID string `json:"session_id,omitempty"`
	// ProjectID 是项目的**不透明** ID。
	ProjectID string `json:"project_id,omitempty"`
	// MTime 是原内容的最后修改时间（RFC 3339）—— **文件系统的 mtime**。
	MTime string `json:"mod_time,omitempty"`
	// StartTime 是原内容的开始时间（RFC 3339）—— **内容里的第一条 timestamp**。
	StartTime string `json:"start_time,omitempty"`
	// Size 是占用字节数。
	Size int64 `json:"size"`
	// CreatedAt 是进回收站的时间（RFC 3339）。
	CreatedAt string `json:"created_at,omitempty"`
	// Valid 为 false 表示条目缺 meta.json → 不可恢复。
	Valid bool `json:"valid"`
}

// trashResponse 是 GET /api/sessions/trash 的响应体。
type trashResponse struct {
	// Entries 是全部条目。
	Entries []trashItem `json:"entries"`
	// Count 是条目总数。
	Count int `json:"count"`
	// TotalSize 是总占用字节数。
	TotalSize int64 `json:"total_size"`
}

// handleAPISessions 处理 GET /api/sessions：列出会话索引。
//
// 参数：
//
//   - `refresh=1` → 强制重扫
//   - `sort=mod_time|size|title` → 排序（默认 mod_time 倒序）
//
// **会话目录不存在 → 空列表 + projects_dir_available=false**（不是错误）。
func (s *Server) handleAPISessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	refresh := q.Get("refresh") == "1"

	idx := s.sessionIndex().Index(refresh)

	// 排序在**副本**上做 —— 索引是缓存里的共享数据，不能就地改。
	sessions := make([]sessionindex.Session, len(idx.Sessions))
	copy(sessions, idx.Sessions)
	sortSessions(sessions, q.Get("sort"))

	items := make([]sessionItem, 0, len(sessions))
	for _, sess := range sessions {
		item := sessionItem{
			ID:      sess.ID,
			Cwd:     pathutil.Shorten(sess.Cwd),
			Title:   sess.Title,
			Size:    sess.Size,
			ModTime: sess.ModTime.Format(time.RFC3339),
			Project: sess.Project,
			Usage:   sessionUsageOf(sess.Usage),
		}
		if !sess.StartTime.IsZero() {
			item.StartTime = sess.StartTime.Format(time.RFC3339)
		}
		items = append(items, item)
	}

	projects := make([]projectItem, 0, len(idx.Projects))
	for _, p := range idx.Projects {
		projects = append(projects, projectItem{
			ID:           p.ID,
			Cwd:          pathutil.Shorten(p.Cwd),
			DistinctCwds: p.DistinctCwds,
			SessionCount: p.SessionCount,
			TotalSize:    p.TotalSize,
			MemoryFiles:  p.MemoryFiles,
		})
	}

	writeJSON(w, http.StatusOK, sessionsResponse{
		Sessions:             items,
		Projects:             projects,
		ProjectsDirAvailable: idx.ProjectsDirAvailable,
	})
}

// sortSessions 按请求的键排序会话。
//
// 默认 mod_time 倒序（最近修改的在前）。
func sortSessions(sessions []sessionindex.Session, key string) {
	switch key {
	case "size":
		sort.SliceStable(sessions, func(i, j int) bool {
			return sessions[i].Size > sessions[j].Size
		})
	case "title":
		sort.SliceStable(sessions, func(i, j int) bool {
			return sessions[i].Title < sessions[j].Title
		})
	default: // "mod_time" 与未知值
		sort.SliceStable(sessions, func(i, j int) bool {
			return sessions[i].ModTime.After(sessions[j].ModTime)
		})
	}
}

// handleAPISessionDelete 处理 DELETE /api/sessions/p/{projectID}/{id}：
// 删掉单个会话。
//
// **附属目录先搬**：它失败就整体放弃（会话原封不动）。
//
// **内容确实进回收站之后**才失效索引缓存 —— 删除失败时索引不变。
func (s *Server) handleAPISessionDelete(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站不可用")
		return
	}
	projectID := r.PathValue("projectID")
	id := r.PathValue("id")

	// 形态校验 —— 不合法直接 404，**不碰文件系统**。
	if !sessionindex.ValidProjectID(projectID) || !sessionindex.ValidSessionID(id) {
		writeJSONError(w, http.StatusNotFound, "会话不存在")
		return
	}
	projDir, ok := sessionindex.ResolveProjectDir(s.opts.ProjectsDir, projectID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "会话不存在")
		return
	}
	recordPath := filepath.Join(projDir, id+".jsonl")
	companionPath := filepath.Join(projDir, id)
	// 再验一次拼出的路径落在会话目录内（照抄 providerPath 的写法）。
	if !withinDir(s.opts.ProjectsDir, recordPath) || !withinDir(s.opts.ProjectsDir, companionPath) {
		writeJSONError(w, http.StatusNotFound, "会话不存在")
		return
	}
	// 会话已经被人删掉了 → 404（前端显示"该会话已不存在"）。
	if _, err := os.Stat(recordPath); err != nil {
		writeJSONError(w, http.StatusNotFound, "会话不存在")
		return
	}

	// cwd 从索引里取（回收站列表要报它，而**原路径不能进响应**）。
	cwd := s.sessionCwd(projectID, id)

	entry, err := s.trash().MoveSession(trash.MoveSpec{
		Path:      recordPath,
		Companion: companionPath,
		SessionID: id,
		ProjectID: projectID,
		Title:     s.sessionTitle(projectID, id),
		StartTime: s.sessionStartTime(projectID, id),
		Cwd:       cwd,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 内容确实进回收站了 → 这时才让索引失效。
	s.sessionIndex().Invalidate()
	writeJSON(w, http.StatusOK, deleteResponse{Deleted: 1, Bytes: entry.Size})
}

// sessionCwd 从索引里取某个会话的工作目录。
//
// 取不到（索引过期 / 会话没有 cwd 字段）→ 空串。调用方负责脱敏。
func (s *Server) sessionCwd(projectID, id string) string {
	idx := s.sessionIndex().Index(false)
	for _, sess := range idx.Sessions {
		if sess.Project == projectID && sess.ID == id {
			return sess.Cwd
		}
	}
	return ""
}

// sessionTitle 从索引里取某个会话的标题（取不到返回空串）。
func (s *Server) sessionTitle(projectID, id string) string {
	idx := s.sessionIndex().Index(false)
	for _, sess := range idx.Sessions {
		if sess.Project == projectID && sess.ID == id {
			return sess.Title
		}
	}
	return ""
}

// sessionStartTime 从索引里取某个会话的开始时间（取不到返回零值）。
func (s *Server) sessionStartTime(projectID, id string) time.Time {
	idx := s.sessionIndex().Index(false)
	for _, sess := range idx.Sessions {
		if sess.Project == projectID && sess.ID == id {
			return sess.StartTime
		}
	}
	return time.Time{}
}

// projectStartTime 取一个项目里**最早**的会话的开始时间。
func (s *Server) projectStartTime(projectID string) time.Time {
	idx := s.sessionIndex().Index(false)
	var out time.Time
	for _, sess := range idx.Sessions {
		if sess.Project != projectID || sess.StartTime.IsZero() {
			continue
		}
		if out.IsZero() || sess.StartTime.Before(out) {
			out = sess.StartTime
		}
	}
	return out
}

// projectCwd 从索引里取某个项目的工作目录。
func (s *Server) projectCwd(projectID string) string {
	idx := s.sessionIndex().Index(false)
	for _, p := range idx.Projects {
		if p.ID == projectID {
			return p.Cwd
		}
	}
	return ""
}

// handleAPIProjectDelete 处理 DELETE /api/sessions/p/{projectID}：
// 整项目删除（含附属目录与 `memory/`；项目目录本身在清空后移除）。
func (s *Server) handleAPIProjectDelete(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站不可用")
		return
	}
	projectID := r.PathValue("projectID")
	if !sessionindex.ValidProjectID(projectID) {
		writeJSONError(w, http.StatusNotFound, "项目不存在")
		return
	}
	projDir, ok := sessionindex.ResolveProjectDir(s.opts.ProjectsDir, projectID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "项目不存在")
		return
	}

	// 会话数要**删之前**数（删完就没了）。
	sessionCount := countSessionFiles(projDir)
	// cwd 从索引里取（回收站列表要报它，而**原路径不能进响应**）。
	cwd := s.projectCwd(projectID)
	// 开始时间：项目里**最早**的那个会话（整项目只有一条记录，取有代表性的）。
	start := s.projectStartTime(projectID)

	entry, err := s.trash().MoveProject(trash.MoveSpec{
		Path:      projDir,
		ProjectID: projectID,
		StartTime: start,
		Cwd:       cwd,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.sessionIndex().Invalidate()
	writeJSON(w, http.StatusOK, deleteResponse{Deleted: sessionCount, Bytes: entry.Size})
}

// countSessionFiles 数项目目录下的会话记录文件数。
func countSessionFiles(projDir string) int {
	entries, err := os.ReadDir(projDir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if sessionindex.ValidSessionID(strings.TrimSuffix(e.Name(), ".jsonl")) {
			n++
		}
	}
	return n
}

// handleAPISessionsPrune 处理 POST /api/sessions/prune：
// 按天数批量删除（mtime 早于阈值的会话）。
//
// `days` 必须落在 1..pruneMaxDays —— 越界 400、什么都不删。
//
// `dry_run: true` → **预演**：算出待删集合并返回，**什么都不删**。
//
// **逐个尽力**：单个失败不影响其它，响应同时报删除数与失败数。
func (s *Server) handleAPISessionsPrune(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站不可用")
		return
	}
	var body struct {
		Days   int  `json:"days"`
		DryRun bool `json:"dry_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	// **范围校验必须在算 cutoff 之前** —— days 越大越容易溢出，
	// 而且「一个请求删光全部历史」这条路必须堵死（见 pruneMaxDays）。
	if body.Days < 1 || body.Days > pruneMaxDays {
		writeJSONError(w, http.StatusBadRequest,
			fmt.Sprintf("days 必须在 1 到 %d 之间", pruneMaxDays))
		return
	}

	plan := s.planPrune(body.Days)

	if body.DryRun {
		// **预演：什么都不删** —— 不碰回收站、不失效索引缓存、不写任何东西。
		writeJSON(w, http.StatusOK, s.previewPrune(plan))
		return
	}

	resp := s.executePrune(plan)
	// 内容确实进回收站了 → 这时才让索引失效。
	// 没删任何东西时索引仍然准确 → 不必失效（多扫一次磁盘而已）。
	if resp.Deleted > 0 {
		s.sessionIndex().Invalidate()
	}
	writeJSON(w, http.StatusOK, resp)
}

// planPrune 算出阈值删除的**计划** —— 纯计算，**零副作用**。
//
// # 三条禁令（别改）
//
//  1. 绝不调 trash.MoveSession（不碰回收站）
//  2. 绝不调 Indexer.Invalidate（不动索引缓存）
//  3. 绝不写任何东西
//
// 强制重扫（Index(true)）：阈值删的是"当前"的会话，缓存里的旧 mtime 会误判。
// **预演与实际删除都走这里** → 两者用的是同一份重扫结果、同一套规则。
func (s *Server) planPrune(days int) prunePlan {
	// AddDate 是**日历日**（"30 天前" = 30 个日历日），不依赖 int64 纳秒的
	// 表示范围。
	//
	// **但上限校验才是主防线** —— AddDate 本身在 days 极大时同样会绕回
	// （int64max → 未来、1e9 → 几千年前）。别以为换了写法就安全。
	cutoff := time.Now().AddDate(0, 0, -days)
	idx := s.sessionIndex().Index(true)

	plan := prunePlan{Days: days, Cutoff: cutoff}
	for _, sess := range idx.Sessions {
		if !sess.ModTime.Before(cutoff) {
			continue
		}
		projDir, ok := sessionindex.ResolveProjectDir(s.opts.ProjectsDir, sess.Project)
		if !ok {
			plan.Failed++
			continue
		}
		recordPath := filepath.Join(projDir, sess.ID+".jsonl")
		companionPath := filepath.Join(projDir, sess.ID)
		if !withinDir(s.opts.ProjectsDir, recordPath) {
			plan.Failed++
			continue
		}
		// 字节数与 MoveSession 报的 Size **同一套算法**（含附属目录）。
		// DirSize 对不存在的路径返回 0 —— 大部分会话没有附属目录。
		bytes := trash.DirSize(recordPath) + trash.DirSize(companionPath)
		plan.Targets = append(plan.Targets, pruneTarget{
			Sess:          sess,
			RecordPath:    recordPath,
			CompanionPath: companionPath,
			Bytes:         bytes,
		})
		plan.Bytes += bytes
	}
	return plan
}

// executePrune 执行计划好的删除。
//
// **逐个尽力**：单个搬不成不影响其它。
func (s *Server) executePrune(plan prunePlan) pruneResponse {
	resp := pruneResponse{Failed: plan.Failed}
	for _, t := range plan.Targets {
		entry, err := s.trash().MoveSession(trash.MoveSpec{
			Path:      t.RecordPath,
			Companion: t.CompanionPath,
			SessionID: t.Sess.ID,
			ProjectID: t.Sess.Project,
			Title:     t.Sess.Title,
			StartTime: t.Sess.StartTime,
			// **不脱敏**：meta.json 里要存绝对路径（恢复要用），回收站目录是 0700。
			Cwd: t.Sess.Cwd,
		})
		if err != nil {
			// **逐个尽力**：这个搬不成，下一个照搬。
			resp.Failed++
			continue
		}
		resp.Deleted++
		resp.Bytes += entry.Size
	}
	return resp
}

// previewPrune 把计划转成预演响应。
//
// **不报任何路径**：cwd 脱敏、project 是不透明 ID、**没有路径字段**。
// 预演清单不能比列表接口多泄露任何东西。
func (s *Server) previewPrune(plan prunePlan) prunePreviewResponse {
	items := make([]prunePreviewItem, 0, len(plan.Targets))
	for _, t := range plan.Targets {
		items = append(items, prunePreviewItem{
			ID:      t.Sess.ID,
			Project: t.Sess.Project,
			Cwd:     pathutil.Shorten(t.Sess.Cwd),
			Title:   t.Sess.Title,
			Size:    t.Sess.Size,
			ModTime: t.Sess.ModTime.Format(time.RFC3339),
		})
	}
	return prunePreviewResponse{
		DryRun:      true,
		WouldDelete: len(plan.Targets),
		WouldFail:   plan.Failed,
		Bytes:       plan.Bytes,
		Sessions:    items,
	}
}

// handleAPISessionsTrash 处理 GET /api/sessions/trash：列出回收站条目。
func (s *Server) handleAPISessionsTrash(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSON(w, http.StatusOK, trashResponse{Entries: []trashItem{}})
		return
	}
	entries, err := s.trash().List()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]trashItem, 0, len(entries))
	var total int64
	for _, e := range entries {
		it := trashItem{
			ID:   e.ID,
			Kind: e.Kind,
			// **报 cwd，不报原路径** —— 见 trashItem 的注释。
			Cwd:       pathutil.Shorten(e.Cwd),
			Title:     e.Title,
			SessionID: e.SessionID,
			ProjectID: e.ProjectID,
			Size:      e.Size,
			Valid:     e.Valid,
		}
		if !e.MTime.IsZero() {
			it.MTime = e.MTime.Format(time.RFC3339)
		}
		if !e.StartTime.IsZero() {
			it.StartTime = e.StartTime.Format(time.RFC3339)
		}
		if !e.CreatedAt.IsZero() {
			it.CreatedAt = e.CreatedAt.Format(time.RFC3339)
		}
		total += e.Size
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, trashResponse{Entries: items, Count: len(items), TotalSize: total})
}

// handleAPISessionsTrashRestore 处理 POST /api/sessions/trash/{entry}/restore：
// 恢复一个条目。
//
// **恢复是服务端行为** —— 客户端不提供任何路径（原路径记在 meta.json 里）。
func (s *Server) handleAPISessionsTrashRestore(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站不可用")
		return
	}
	id := r.PathValue("entry")
	if !trash.ValidEntryID(id) {
		writeJSONError(w, http.StatusNotFound, "条目不存在")
		return
	}
	err := s.trash().Restore(id)
	switch {
	case err == nil:
		s.sessionIndex().Invalidate()
		writeJSON(w, http.StatusOK, map[string]bool{"restored": true})
	case errors.Is(err, os.ErrNotExist):
		writeJSONError(w, http.StatusNotFound, "条目不存在")
	case errors.Is(err, trash.ErrInvalidEntry):
		writeJSONError(w, http.StatusNotFound, "条目不完整，不可恢复")
	case errors.Is(err, trash.ErrTargetOccupied):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, trash.ErrPathOutsideProjects):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}

// handleAPISessionsTrashEmpty 处理 DELETE /api/sessions/trash：立即清空回收站。
func (s *Server) handleAPISessionsTrashEmpty(w http.ResponseWriter, r *http.Request) {
	if !s.trashEnabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站不可用")
		return
	}
	n, err := s.trash().Empty()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": n})
}

// withinDir 判断 p 是否落在 dir 之内。
//
// 照抄 paths.go 的 providerPath 写法：**Abs + 前缀 + 分隔符**。
// 不用 filepath.Rel 的"不以 .. 开头"——`..foo` 这种兄弟目录名会被误拒。
func withinDir(dir, p string) bool {
	if dir == "" || p == "" {
		return false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	return strings.HasPrefix(absPath, absDir+string(os.PathSeparator))
}
