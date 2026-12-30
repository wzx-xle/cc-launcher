package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cc-launcher/internal/provider"
	"cc-launcher/internal/quota"
	"cc-launcher/internal/sessionindex"
	"cc-launcher/internal/stats"
	"cc-launcher/internal/trash"
)

// Options 配置看板 server。
type Options struct {
	// DBPath 是 telemetry.db 路径（只读打开）。
	DBPath string
	// TokenPath 是 token 文件路径（~/.cc-launcher/web-token）。
	TokenPath string
	// Now 是时钟注入点（测试用）；nil = time.Now。
	Now func() time.Time

	// Providers 是 provider 管理器。
	//
	// nil 是合法的：provider 目录不可用时，看板的用量部分照常工作，
	// 只是 provider / Claude 两个视图的接口返回 503。
	Providers *provider.Manager
	// ClaudeSettingsPath 是 ~/.claude/settings.json 路径（空 = 不提供该文件）。
	ClaudeSettingsPath string
	// ClaudeMemoryPath 是 ~/.claude/CLAUDE.md 路径（空 = 不提供该文件）。
	ClaudeMemoryPath string
	// BackupDir 是配置备份目录（~/.cc-launcher/backups）。
	BackupDir string
	// QuotaStore 是额度数据文件（nil = 额度接口返回 503）。
	QuotaStore *quota.Store

	// ProjectsDir 是 Claude Code 的会话目录（~/.claude/projects）。
	//
	// 空 = 不提供会话视图（列表返回空、删除返回 404）。
	ProjectsDir string
	// TrashDir 是 ccl 的回收站目录（~/.cc-launcher/trash）。
	//
	// 空 = 不提供删除能力（写接口返回 503）。
	TrashDir string

	// Version 是 ccl 的版本号，显示在页头（主题开关前面）。
	//
	// 由 cmd 层把 main.Version（ldflags 注入的 `git describe --tags`）传进来
	// —— web 包不能反向依赖 cmd 包。空 = 按 "dev" 显示。
	Version string
}

// Server 是看板的 HTTP handler 集合。
//
// 由 cmd 层挂到 daemon 的 mux 上（collector.ServerOptions.Mount）——
// collector 不反向依赖 web，依赖方向单向。
type Server struct {
	opts  Options
	token string // 启动时读到的 token（兜底用）

	// sessions 是会话索引器（带缓存）。
	sessions *sessionindex.Indexer
	// trashBox 是回收站（删除的会话先进这里，可以恢复）。
	trashBox *trash.Trash
}

// NewServer 构造 Server：加载（或首次生成）token。
func NewServer(opts Options) (*Server, error) {
	tok, err := LoadOrCreateToken(opts.TokenPath)
	if err != nil {
		return nil, err
	}
	return &Server{
		opts:     opts,
		token:    tok,
		sessions: sessionindex.New(opts.ProjectsDir),
		trashBox: trash.New(opts.TrashDir, opts.ProjectsDir),
	}, nil
}

// sessionIndex 返回会话索引器（不会为 nil）。
func (s *Server) sessionIndex() *sessionindex.Indexer {
	if s.sessions == nil {
		s.sessions = sessionindex.New(s.opts.ProjectsDir)
	}
	return s.sessions
}

// trash 返回回收站（不会为 nil）。
func (s *Server) trash() *trash.Trash {
	if s.trashBox == nil {
		s.trashBox = trash.New(s.opts.TrashDir, s.opts.ProjectsDir)
	}
	return s.trashBox
}

// trashEnabled 断言回收站可用。
func (s *Server) trashEnabled() bool { return s.opts.TrashDir != "" }

// Token 返回当前 token（`ccl web` 打印 URL 用）。
func (s *Server) Token() string { return s.token }

// currentToken 返回**磁盘上**当前的 token。
//
// 每次请求都重读：`ccl web --rotate` 覆盖 token 文件后，daemon 必须立刻
// 用新 token 校验——否则"轮换即吊销"要等 daemon 重启才生效。
// 读失败时退回启动时缓存的值（token 文件短暂不可读不该把看板全锁死）。
func (s *Server) currentToken() string {
	if s.opts.TokenPath != "" {
		if data, err := os.ReadFile(s.opts.TokenPath); err == nil {
			if tok := strings.TrimSpace(string(data)); tok != "" {
				return tok
			}
		}
	}
	return s.token
}

func (s *Server) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

// Mount 把看板路由挂到 mux 上。
//
//	/ui        → 页面
//	/ui/<asset> → 静态资源
//	/api/stats → JSON 数据
//
// 控制台的其余接口（provider / Claude 配置 / 额度）：
//
//	GET    /api/providers                     列出 provider（?include_archived=1 含归档）
//	GET    /api/providers/{name}              读 provider 原文 + etag
//	PUT    /api/providers/{name}              覆盖 provider（乐观锁）
//	POST   /api/providers                     新建 provider
//	POST   /api/providers/{name}/copy         复制 provider
//	DELETE /api/providers/{name}              删除 provider
//	POST   /api/providers/{name}/archive      归档 provider（移入 archived/）
//	POST   /api/providers/{name}/restore      恢复归档 provider
//	GET    /api/providers/{name}/quota        读额度（零网络）
//	POST   /api/providers/{name}/quota/refresh 手动刷新额度（联网）
//	GET    /api/providers/{name}/usage        读用量摘要（零网络）
//	GET    /api/claude/files                  列出可编辑的 Claude 配置文件
//	GET    /api/claude/file/{id}              读文件原文 + etag
//	PUT    /api/claude/file/{id}              写文件（乐观锁）
//
// 会话视图（web-session-console）：
//
//	GET    /api/sessions                      列出会话索引（?refresh=1 强制重扫）
//	DELETE /api/sessions/p/{projectID}/{id}   删单个会话（进回收站）
//	DELETE /api/sessions/p/{projectID}        删整个项目（进回收站）
//	POST   /api/sessions/prune                按天数批量删（days ≥ 1）
//	GET    /api/sessions/trash                列出回收站
//	POST   /api/sessions/trash/{entry}/restore 恢复一个条目
//	DELETE /api/sessions/trash                立即清空回收站
//
// **会话接口的路由参数是不透明项目 ID，不是目录名** —— 目录名是编码后的绝对
// 路径（含用户名），由客户端提交等于把绝对路径再漏一次。
//
// 写接口额外过 writeGuard（Content-Type + 同源）。
func (s *Server) Mount(mux *http.ServeMux) {
	mux.Handle("/ui", s.protect(http.HandlerFunc(s.handleUI), false))
	mux.Handle("/ui/", s.protect(http.HandlerFunc(s.handleAsset), false))
	mux.Handle("/api/stats", s.protect(http.HandlerFunc(s.handleAPIStats), true))
	// 导出：与 /api/stats 同口径的 CSV 下载（窗口与筛选走同一份解析）。
	mux.Handle("GET /api/stats/export", s.protect(http.HandlerFunc(s.handleAPIStatsExport), true))

	mux.Handle("GET /api/providers", s.protect(http.HandlerFunc(s.handleAPIProviders), true))
	mux.Handle("GET /api/providers/{name}", s.protect(http.HandlerFunc(s.handleAPIProvider), true))
	mux.Handle("PUT /api/providers/{name}", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderPut)), true))
	mux.Handle("POST /api/providers", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderCreate)), true))
	mux.Handle("POST /api/providers/{name}/copy", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderCopy)), true))
	mux.Handle("DELETE /api/providers/{name}", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderDelete)), true))
	mux.Handle("POST /api/providers/{name}/archive", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderArchive)), true))
	mux.Handle("POST /api/providers/{name}/restore", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderRestore)), true))
	mux.Handle("GET /api/providers/{name}/quota", s.protect(http.HandlerFunc(s.handleAPIProviderQuota), true))
	mux.Handle("POST /api/providers/{name}/quota/refresh", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProviderQuotaRefresh)), true))
	mux.Handle("GET /api/providers/{name}/usage", s.protect(http.HandlerFunc(s.handleAPIProviderUsage), true))

	mux.Handle("GET /api/claude/files", s.protect(http.HandlerFunc(s.handleAPIClaudeFiles), true))
	mux.Handle("GET /api/claude/file/{id}", s.protect(http.HandlerFunc(s.handleAPIClaudeFile), true))
	mux.Handle("PUT /api/claude/file/{id}", s.protect(writeGuard(http.HandlerFunc(s.handleAPIClaudeFilePut)), true))

	mux.Handle("GET /api/sessions", s.protect(http.HandlerFunc(s.handleAPISessions), true))
	mux.Handle("DELETE /api/sessions/p/{projectID}/{id}", s.protect(writeGuard(http.HandlerFunc(s.handleAPISessionDelete)), true))
	mux.Handle("DELETE /api/sessions/p/{projectID}", s.protect(writeGuard(http.HandlerFunc(s.handleAPIProjectDelete)), true))
	mux.Handle("POST /api/sessions/prune", s.protect(writeGuard(http.HandlerFunc(s.handleAPISessionsPrune)), true))
	mux.Handle("GET /api/sessions/trash", s.protect(http.HandlerFunc(s.handleAPISessionsTrash), true))
	mux.Handle("POST /api/sessions/trash/{entry}/restore", s.protect(writeGuard(http.HandlerFunc(s.handleAPISessionsTrashRestore)), true))
	mux.Handle("DELETE /api/sessions/trash", s.protect(writeGuard(http.HandlerFunc(s.handleAPISessionsTrashEmpty)), true))
}

// protect 是鉴权中间件。
//
// 流程：
//  1. 请求带 ?token=<tok> → 常量时间比对；命中则种 cookie 并 302 重定向到
//     去掉 query 的地址（token 不留在地址栏 / 浏览器历史 / Referer 里）
//  2. 否则校验 session cookie；有效则放行
//  3. 都没通过 → 401：页面返 HTML 提示，API 返 JSON {"error":"unauthorized"}
//
// jsonMode 决定未鉴权时的响应形态。
func (s *Server) protect(next http.Handler, jsonMode bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.currentToken()

		// 1) URL 换 cookie
		//
		// token 前后空白先 trim：从终端复制"纯 token 行"常带换行/空格，
		// 粘贴进输入框或拼进 URL 后不该因为空白而校验失败（token 是 hex，
		// 合法值本身不含空白）。
		if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
			if !tokenEqual(tok, token) {
				s.unauthorizedWith(w, jsonMode, true)
				return
			}
			if jsonMode {
				// API 不做重定向（重定向会把 fetch 变成 HTML）。直接放行。
				next.ServeHTTP(w, r)
				return
			}
			http.SetCookie(w, s.newSessionCookie(token))
			target := r.URL.Path
			http.Redirect(w, r, target, http.StatusFound)
			return
		}

		// 2) cookie 放行
		if c, err := r.Cookie(SessionCookieName); err == nil {
			if VerifySession(token, c.Value, s.now()) {
				next.ServeHTTP(w, r)
				return
			}
		}

		// 3) 未鉴权
		s.unauthorized(w, jsonMode)
	})
}

// newSessionCookie 造一个 session cookie。
func (s *Server) newSessionCookie(token string) *http.Cookie {
	issued := s.now()
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    SignSession(token, issued),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// 不设 Secure——多数局域网场景走 http，设了 cookie 会被浏览器丢弃。
		MaxAge: int(SessionTTL / time.Second),
	}
}

// unauthorized 返回 401（没有提交过 token 的未鉴权访问）。
func (s *Server) unauthorized(w http.ResponseWriter, jsonMode bool) {
	s.unauthorizedWith(w, jsonMode, false)
}

// unauthorizedWith 返回 401；wrongToken 表示请求里带了 token 但不匹配 ——
// 页面侧据此多显示一行"token 不正确"的提示。
func (s *Server) unauthorizedWith(w http.ResponseWriter, jsonMode, wrongToken bool) {
	if jsonMode {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(unauthorizedHTML(wrongToken)))
}

// unauthorizedHTML 是未鉴权时页面侧的提示 + token 输入表单。
//
// 页面带一个纯 HTML 表单（GET /ui?token=<输入>）：提交后走与 `ccl web` URL
// 相同的换 cookie 流程 —— 会话过期后用户不必回终端重新复制整条 URL。
// 表单提交的错误 token 会短暂进入地址栏；页面脚本用 history.replaceState
// 把它清掉（刷新不重复提交、token 不留浏览器历史）。
func unauthorizedHTML(wrongToken bool) string {
	errLine := ""
	if wrongToken {
		errLine = `<p class="err">token 不正确，请检查后重试。</p>`
	}
	return strings.Replace(unauthorizedHTMLTemplate, "{{ERR}}", errLine, 1)
}

const unauthorizedHTMLTemplate = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>需要访问 token</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;margin:0;padding:3rem 1.5rem;
     background:#fbfbfd;color:#1c1c1e;line-height:1.6}
.card{max-width:32rem;margin:0 auto;background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:1.5rem}
code{background:#f4f4f5;padding:.15em .4em;border-radius:4px}
form{display:flex;gap:.5rem;margin-top:1rem;flex-wrap:wrap}
input[type=text]{flex:1;min-width:12rem;font:inherit;padding:.5rem .6rem;border:1px solid #d4d4d8;
     border-radius:8px;background:#fff;color:inherit}
button{font:inherit;padding:.5rem 1rem;border:0;border-radius:8px;background:#2a78d6;color:#fff;cursor:pointer}
button:hover{background:#2469bd}
.err{color:#c92a2a;margin:.75rem 0 0}
@media (prefers-color-scheme:dark){
  body{background:#111113;color:#f4f4f5}
  .card{background:#1c1c1e;border-color:#2e2e31}
  code{background:#2e2e31}
  input[type=text]{background:#111113;border-color:#3a3a3e}
  .err{color:#ff8787}
}
</style></head>
<body><div class="card">
<h1 style="font-size:1.15rem;margin:0 0 .75rem">需要访问 token</h1>
<p>看板受 token 保护。请在终端运行 <code>ccl web</code> 获取 token 或带 token 的访问 URL。</p>
{{ERR}}
<form method="get" action="/ui">
<input type="text" name="token" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus placeholder="粘贴 ccl web 输出的 token">
<button type="submit">进入控制台</button>
</form>
</div>
<script>
/* 错误提交会把 ?token=... 留在地址栏/历史里——清掉（刷新不重复提交、token 不留历史） */
if (location.search) { history.replaceState(null, '', location.pathname); }
</script>
</body></html>
`

// ---------------------------------------------------------------------------
// 数据接口
// ---------------------------------------------------------------------------

// apiResponse 是 /api/stats 的响应体。
//
// 字段白名单（web-usage-stats-ui §D11 / spec R6）：**不透传 extra_labels**——
// 那里含 user.id（主机指纹哈希）/ host.arch / os.version，直接 marshal 到
// 局域网可访问的 API 等于泄露主机指纹。
type apiResponse struct {
	Window      string       `json:"window"`
	Since       time.Time    `json:"since"`
	GroupBy     string       `json:"group_by"`
	GeneratedAt time.Time    `json:"generated_at"`
	Totals      apiTotals    `json:"totals"`
	Sessions    []apiSession `json:"sessions"`
	Buckets     []apiBucket  `json:"buckets"`
	Projects    []apiShare   `json:"projects"`
	Providers   []apiShare   `json:"providers"`
	Models      []apiShare   `json:"models"`
}

// apiTotals 是窗口内的汇总。
type apiTotals struct {
	Input         int64    `json:"input"`
	Output        int64    `json:"output"`
	CacheCreation int64    `json:"cache_creation"`
	CacheRead     int64    `json:"cache_read"`
	CacheRatio    *float64 `json:"cache_ratio"`
	Sessions      int      `json:"sessions"`
}

// apiSession 是明细表的一行（与终端表列一一对应）。
type apiSession struct {
	StartedAt     time.Time `json:"started_at"`
	Project       string    `json:"project"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	Input         int64     `json:"input"`
	Output        int64     `json:"output"`
	CacheCreation int64     `json:"cache_creation"`
	CacheRead     int64     `json:"cache_read"`
	CacheRatio    *float64  `json:"cache_ratio"`
}

// apiBucket 是趋势图的一个时间桶。
type apiBucket struct {
	Label         string   `json:"label"`
	BucketISO     string   `json:"bucket_iso"`
	IsCurrent     bool     `json:"is_current"`
	Sessions      int64    `json:"sessions"`
	Input         int64    `json:"input"`
	Output        int64    `json:"output"`
	CacheCreation int64    `json:"cache_creation"`
	CacheRead     int64    `json:"cache_read"`
	CacheRatio    *float64 `json:"cache_ratio"`
}

// apiShare 是占比表的一项。
type apiShare struct {
	Name       string  `json:"name"`
	Tokens     int64   `json:"tokens"`
	TokenShare float64 `json:"token_share"`
}

// unknownLabel 是"未知维度"的显示名。
//
// 空字符串不是合法维度名：直接 `claude` 启动的会话（没走 ccl）provider /
// cwd 为空，看板要显示"未知"，而不是显示一个空的维度桶
// （spec/session-context-attrs §"the launch context is absent for sessions
// started without ccl"）。
const unknownLabel = "未知"

// retentionDays 是遥测数据的保留期（天）。
//
// **必须与 cmd/cc-launcher/serve.go 的 retentionDays 保持一致**：daemon 每天清理
// 早于 now - retentionDays×24h 的数据，自定义区间超出保留期的前半段本就没有
// 数据（选了也是空壳）。cmd 包不能被 internal/web 反向依赖，所以两边各存一份。
const retentionDays = 90

// windowSpec 是一个窗口的语义定义。
//
// 自 usage-custom-range-tooltip 起不再有 days / hourly：web 层直接算显式区间
// 三元组 (since, until, kind)（见 resolveWindow），不再借 stats.Query.Buckets
// 那条"从今天往回推 N 天"的中间量 —— 「昨日」这种不是"今天往回推"的口径也
// 才好自然表达。CLI 的 `--day N` 仍走 Buckets 路径，不受影响。
type windowSpec struct {
	label string // 响应里的 window 字段；24h 与 today 同窗口，但各自保留原值
	from  string // "YYYY-MM-DD"，仅 custom 非空
	to    string // "YYYY-MM-DD"（**含**端点），仅 custom 非空
}

// parseWindow 解析 window 参数；未知值返回 ok=false（→ 400）。
//
// `24h` 保留为 `today` 的同窗口别名（/api/stats 是对外接口，老消费者可能还在
// 用）；`90d` 同样保留合法（等价于整个保留期），只是 UI 不再暴露按钮。
func parseWindow(v string) (windowSpec, bool) {
	switch v {
	case "":
		return windowSpec{label: "7d"}, true
	case "24h", "today", "yesterday", "7d", "30d", "90d", "custom":
		return windowSpec{label: v}, true
	}
	return windowSpec{}, false
}

// resolveWindow 把窗口解析成显式区间三元组 (since, until, kind)。
//
// 区间一律是**半开**的 `[since, until)`。预设窗口的 until 取**当天 24:00** 而
// 不是 now，三条理由：
//   - spec 要求 7d/30d/90d 的语义与 `ccl stats --day N` **完全一致**，而 CLI
//     没有上界；until=now 会把 captured_at 略晚于请求时刻的行（时钟漂移 /
//     未来时间戳的 metric）悄悄剔掉
//   - 「今日」因此天然出 24 个小时桶（0..23），含 now 的那个桶仍标 isCurrent
//   - 避免"数据与请求落在同一毫秒"时被 `captured_at < now` 误排除的边界抖动
//
// custom 的 `to` 对用户是**含**端点的日期 → until = to + 1 天 00:00。
func resolveWindow(win windowSpec, now time.Time) (since, until time.Time, kind string, err error) {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrow := today.AddDate(0, 0, 1)

	switch win.label {
	case "24h", "today":
		return today, tomorrow, "hour", nil
	case "yesterday":
		return today.AddDate(0, 0, -1), today, "hour", nil
	case "7d":
		return today.AddDate(0, 0, -6), tomorrow, "day", nil
	case "30d":
		return today.AddDate(0, 0, -29), tomorrow, "day", nil
	case "90d":
		// 保留期 90 天 → 区间含首尾两天，最早一天 = 今天 - 89 天。
		return today.AddDate(0, 0, -(retentionDays - 1)), tomorrow, "day", nil
	case "custom":
		from, to, err := parseCustomRange(win.from, win.to, now)
		if err != nil {
			return time.Time{}, time.Time{}, "", err
		}
		// 跨度 1 天 → 小时桶（单日区间要看小时分布）；多日 → 日桶。
		kind = "day"
		if from.Equal(to) {
			kind = "hour"
		}
		return from, to.AddDate(0, 0, 1), kind, nil
	}
	return time.Time{}, time.Time{}, "", fmt.Errorf("unknown window: %s", win.label)
}

// parseCustomRange 解析并校验自定义区间的 from / to（本地日历日，to 含端点）。
//
// 五种拒绝情形，错误信息都点明是哪一条（design §D5）：
// 缺参 / 格式非法（含 2026-02-30 这种不存在的日期）/ 起止颠倒 / to 在未来 /
// 区间超出保留期（to 早于"今天 - 89 天"）。
//
// 前端也做一遍同样的校验（为即时提示），但**后端校验才是契约边界**。
func parseCustomRange(fromStr, toStr string, now time.Time) (from, to time.Time, err error) {
	if fromStr == "" || toStr == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("window=custom 需要同时给 from 和 to（YYYY-MM-DD）")
	}
	loc := now.Location()
	from, err = time.ParseInLocation("2006-01-02", fromStr, loc)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("from 不是合法的 YYYY-MM-DD 日期: %q", fromStr)
	}
	to, err = time.ParseInLocation("2006-01-02", toStr, loc)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("to 不是合法的 YYYY-MM-DD 日期: %q", toStr)
	}
	if from.After(to) {
		return time.Time{}, time.Time{}, fmt.Errorf("from（%s）晚于 to（%s），区间起止颠倒", fromStr, toStr)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if to.After(today) {
		return time.Time{}, time.Time{}, fmt.Errorf("to（%s）在未来（今天是 %s）", toStr, today.Format("2006-01-02"))
	}
	earliest := today.AddDate(0, 0, -(retentionDays - 1))
	if to.Before(earliest) {
		return time.Time{}, time.Time{}, fmt.Errorf(
			"to（%s）早于保留期覆盖的最早一天（%s）—— 遥测数据只保留 %d 天",
			toStr, earliest.Format("2006-01-02"), retentionDays)
	}
	return from, to, nil
}

// parseGroup 解析 group 参数；未知值返回 ok=false（→ 400）。
func parseGroup(v string) (string, bool) {
	switch v {
	case "":
		return "session", true
	case "session", "project", "provider", "model":
		return v, true
	}
	return "", false
}

// statsWindow 是 /api/stats 与 /api/stats/export 共用的窗口解析结果。
type statsWindow struct {
	spec  windowSpec  // 窗口规格（label / from / to）
	since time.Time   // 区间下界（含）
	until time.Time   // 区间上界（**不含**）
	kind  string      // 桶粒度："hour" / "day"
	query stats.Query // 已填好窗口 + 筛选的查询
}

// parseStatsWindow 解析窗口与筛选参数，产出共用的查询对象。
//
// **/api/stats 与 /api/stats/export 必须走这一个函数**：窗口是相对的还是
// 绝对的、custom 的 to 含不含端点、保留期边界怎么拒 —— 这些规则只在这里写
// 一次。导出与屏幕的数字一旦对不上，十有八九是解析出了两套（design D2）。
func (s *Server) parseStatsWindow(q url.Values) (*statsWindow, error) {
	spec, ok := parseWindow(q.Get("window"))
	if !ok {
		return nil, fmt.Errorf("unknown window: %s", q.Get("window"))
	}
	// from / to 只在 custom 下有意义，其它窗口一律忽略（spec 明写 MUST be ignored）。
	if spec.label == "custom" {
		spec.from, spec.to = q.Get("from"), q.Get("to")
	}
	since, until, kind, err := resolveWindow(spec, s.now())
	if err != nil {
		return nil, err
	}
	return &statsWindow{
		spec:  spec,
		since: since,
		until: until,
		kind:  kind,
		// 显式区间三元组写进 Query（不再走 Buckets 路径）：main / 占比 / 会话计数
		// 四次查询**共用同一窗口**，否则数字对不上。
		query: stats.Query{
			Project:    q.Get("project"),
			Provider:   q.Get("provider"),
			Model:      q.Get("model"),
			Since:      since,
			Until:      until,
			BucketKind: kind,
			// 时钟与 resolveWindow 用同一个 now —— 否则"窗口的今天"按 s.now() 算、
			// 桶骨架的 isCurrent 按 time.Now() 算，两者在跨午夜/测试注入时会错位。
			Clock: s.opts.Now,
		},
	}, nil
}

// handleAPIStats 处理 GET /api/stats。
func (s *Server) handleAPIStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()

	// 窗口先解析、group 后解析：两个都非法时先报窗口（与既有行为一致）。
	sw, err := s.parseStatsWindow(q)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	group, ok := parseGroup(q.Get("group"))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "unknown group: "+q.Get("group"))
		return
	}

	filter := sw.query

	// 主查询：用户选的 group + 桶聚合
	main := filter
	switch group {
	case "project":
		main.ByProject = true
	case "provider":
		main.ByProvider = true
	case "model":
		main.ByModel = true
	}

	// 占比要哪几个维度，取决于分组 —— **每个分组只需要两个维度**，
	// 剩下的那个由主查询自己提供（主查询的行就是该维度的聚合结果）。
	//
	//   group=session  → 需要 project、model（provider 由主查询的 session 行给出）
	//   group=project  → 需要 model、provider（project 由主查询给出）
	//   group=provider → 需要 project、model（provider 由主查询给出）
	//   group=model    → 需要 project、provider（model 由主查询给出）
	//
	// 这次改动之前是**每个维度各跑一次 QueryStats**（3~4 次），每次都自带一次
	// 桶聚合 —— 而占比根本不用桶，桶结果被直接丢弃。实测那是本接口最大的
	// 一笔浪费（桶聚合要按 metric 的 captured_at 归集，是这个包里最贵的一段）。
	needProject, needModel, needProvider := false, false, false
	switch group {
	case "session":
		needProject, needModel = true, true
	case "project":
		needModel, needProvider = true, true
	case "provider":
		needProject, needModel = true, true
	case "model":
		needProject, needProvider = true, true
	}
	var dims []string
	if needProject {
		dims = append(dims, stats.DimProject)
	}
	if needModel {
		dims = append(dims, stats.DimModel)
	}
	if needProvider {
		dims = append(dims, stats.DimProvider)
	}

	t0 := time.Now()
	mainRes, err := stats.QueryStats(s.opts.DBPath, main)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t1 := time.Now()

	// 占比查询：一次 UNION ALL 把需要的维度一起查回来（各段 GROUP BY 与
	// 逐个单独查询逐字相同 → 数值与行数零变化）。
	shares, err := stats.QueryDimensionShares(s.opts.DBPath, filter, dims)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t2 := time.Now()

	// provider 占比的口径必须与 CLI 的 --by-provider 一致（按 provider 真聚合）。
	//
	// 主查询的 provider 列能不能直接复用，取决于分组：
	//   - group=session：每行一个 session，按 provider 在内存里分组 == 真聚合
	//     （同一批 metric，只是切分方式不同）→ 直接复用，省一次查询
	//   - group=provider：主查询本身就是 provider 聚合 → 直接复用
	//   - group=project / model：每行是一个分组（一个 project / model），
	//     行的 provider 列只是该分组里**任意一个** provider → 直接复用会
	//     把多 provider 的分组错误归到其中一个 → 必须单独查一次
	//
	// 注意 group=session 这一路复用主查询时，provider 名走的是 session 粒度
	// 的 **labels 兜底**（sessions.provider 为空时取 labels 里的 ccl.provider）；
	// 而单独查 byProvider 时**没有**兜底。两者口径本来就不同，本次改动
	// **原样保留**（不为了"统一"而改变任何一个数字）。
	providerRows := mainRes.Sessions
	if needProvider {
		providerRows = shares[stats.DimProvider]
	}

	projectRows := mainRes.Sessions
	if needProject {
		projectRows = shares[stats.DimProject]
	}
	modelRows := mainRes.Sessions
	if needModel {
		modelRows = shares[stats.DimModel]
	}

	// 会话数：**不能**用 len(mainRes.Sessions)——分组查询下那是"分组数"
	//（group=provider 时是 provider 个数），不是会话数。单独数一次窗口内
	// 有活动的 session（口径与 detail 行一致；窗口与主查询同一份 Since/Until）。
	countQ := filter
	sessionCount, err := stats.CountSessionsInWindow(s.opts.DBPath, countQ)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t3 := time.Now()

	// 分段耗时：写进 daemon 日志。
	//
	// 为什么要有这个：30d 窗口的慢查询曾经查不出慢在哪 —— 只能看到"整个请求
	// 2.5 秒"，分不清是明细、占比、桶聚合还是开库慢。分段打点让下一次再看
	// 慢请求时能直接读出是哪一段。
	logStatsPhases(sw.spec.label, group, t0, t1, t2, t3, mainRes.Timings)

	// 缓存占比：总量为零时是 **null**（比例无定义）—— 字段仍然在，
	// 「无定义」是**展示层**的事（前端拿 total==0 决定显示占位符还是 0%）。
	resp := apiResponse{
		Window:      sw.spec.label,
		Since:       mainRes.Since,
		GroupBy:     group,
		GeneratedAt: s.now(),
		Totals: apiTotals{
			Input:         mainRes.Totals.InputTokens,
			Output:        mainRes.Totals.OutputTokens,
			CacheCreation: mainRes.Totals.CacheCreate,
			CacheRead:     mainRes.Totals.CacheRead,
			CacheRatio:    stats.RatioPtr(mainRes.Totals.CacheRatio()),
			Sessions:      int(sessionCount),
		},
		Sessions:  toAPISessions(mainRes.Sessions),
		Buckets:   toAPIBuckets(mainRes.BucketRows, sw.kind),
		Projects:  sharesFrom(projectRows, "project", mainRes.Totals),
		Providers: sharesFrom(providerRows, "provider", mainRes.Totals),
		Models:    sharesFrom(modelRows, "model", mainRes.Totals),
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(resp)
}

// writeJSONError 返回 JSON 错误响应。
func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// logStatsPhases 把一次 /api/stats 请求的分段耗时写进 daemon 日志。
//
// **为什么要有这个**：30d 窗口慢的时候，光看"整个请求 2.5 秒"根本不知道慢
// 在哪 —— 是明细聚合、是占比查询、是桶聚合，还是开库本身慢？打点之后，
// 下一次看到慢请求就能直接读出是哪一段，不必再靠猜。
//
// 输出示例：
//
//	stats window=30d group=session detail=35ms buckets=120ms shares=80ms count=1ms total=236ms
//
// 写到 stderr（daemon 的日志出口就是 stderr → ~/.cc-launcher/serve.log）。
func logStatsPhases(window, group string, t0, tMain, tShares, tCount time.Time, timings stats.Timings) {
	fmt.Fprintf(os.Stderr,
		"stats window=%s group=%s detail=%dms buckets=%dms shares=%dms count=%dms total=%dms\n",
		window, group,
		timings.DetailMs, timings.BucketsMs,
		tShares.Sub(tMain).Milliseconds(),
		tCount.Sub(tShares).Milliseconds(),
		tCount.Sub(t0).Milliseconds(),
	)
}

// writeJSON 返回 JSON 响应。
//
// 不转义 HTML（SetEscapeHTML(false)）：provider 的 base_url、note 里可能有
// `<`、`&`，转义成 < 会让前端显示出来的东西变形。
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// toAPISessions 把 stats.SessionStats 转成 web DTO（字段白名单）。
func toAPISessions(rows []stats.SessionStats) []apiSession {
	out := make([]apiSession, 0, len(rows))
	for _, r := range rows {
		started := time.Time{}
		if r.StartedAt != nil {
			started = *r.StartedAt
		}
		// 缓存占比：总量为零时是 **null**（比例无定义）—— 字段仍然在，
		// 「无定义」是**展示层**的事（前端拿 total==0 决定显示占位符还是 0%）。
		out = append(out, apiSession{
			StartedAt:     started,
			Project:       orUnknown(r.Project),
			Provider:      orUnknown(r.Provider),
			Model:         orUnknown(r.Model),
			Input:         r.InputTokens,
			Output:        r.OutputTokens,
			CacheCreation: r.CacheCreate,
			CacheRead:     r.CacheRead,
			CacheRatio:    stats.RatioPtr(r.CacheRatio()),
		})
	}
	return out
}

// orUnknown 把空维度映射成"未知"。
func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return unknownLabel
	}
	return s
}

// toAPIBuckets 把桶行转成 web DTO。
//
// 小时桶（kind == "hour"）补齐到 24 个槽：看板要画完整的一天，未来的槽补零。
// 自 usage-custom-range-tooltip 起「今日」窗口的 until 是当天 24:00，骨架本身就
// 出满 24 桶，这里的补齐退化成安全网（历史区间同样已满 24 桶）。
func toAPIBuckets(rows []stats.BucketRow, kind string) []apiBucket {
	out := make([]apiBucket, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiBucket{
			Label:         r.Label,
			BucketISO:     r.BucketISO,
			IsCurrent:     r.IsCurrent,
			Sessions:      r.Sessions,
			Input:         r.InputTokens,
			Output:        r.OutputTokens,
			CacheCreation: r.CacheCreate,
			CacheRead:     r.CacheRead,
			CacheRatio:    stats.RatioPtr(r.CacheRatio()),
		})
	}
	if kind == "hour" {
		out = padHourlyBuckets(out)
	}
	return out
}

// padHourlyBuckets 把 hourly 桶补齐到 24 个（0..23 点）。
func padHourlyBuckets(rows []apiBucket) []apiBucket {
	if len(rows) >= 24 || len(rows) == 0 {
		return rows
	}
	// 已有桶从 00:00 起连续；以第一桶的 ISO 推算缺失的尾部桶。
	first := rows[0]
	base, err := time.Parse("2006-01-02T15:04", first.BucketISO)
	if err != nil {
		return rows
	}
	out := make([]apiBucket, 0, 24)
	out = append(out, rows...)
	for i := len(rows); i < 24; i++ {
		t := base.Add(time.Duration(i) * time.Hour)
		out = append(out, apiBucket{
			Label:     t.Format("15:00"),
			BucketISO: t.Format("2006-01-02T15:04"),
		})
	}
	return out
}

// sharesFrom 把聚合行转成占比表。
//
// dim ∈ {"project","provider","model"}：决定取哪一列做分组名。
// 口径与 CLI 一致——CLI 的 --by-provider 也是按该列分组的。
//
// **「未知」且词元数为 0 的项被丢掉**（share-unknown-zero-row change）。
//
// 「未知」是 orUnknown 给"归因不出来"的会话准备的**占位符**，不是维度值。
// 实测（~/.cc-launcher/telemetry.db）：
//
//   - model 为空的 session 只有 claude_code.session.count 一条 metric、零词元
//     —— 它们启动了但没消耗任何词元；model 属性是跟着 token.usage 上报的，
//     没有 token 就永远没有 model → 「未知」在这里是**诚实的标签**
//   - 但 0 词元的分组对占比的分子分母都贡献 0，在"占比"这个语境下信息量为零
//     → 画出来只是占一行版面 + 一个前 8 名的名额（renderShare 只画前 8 行）
//
// **为什么不是"按名字隐藏「未知」"**：实测 90 天窗口的 provider 维度里，
// 「未知」带着 **25.88%（7.4 亿词元）** —— 那是没走 ccl 启动的会话的用量，
// 全落进了占位符桶。按名字隐藏 → 可见占比之和从 100% 掉到 74%。
//
// **为什么不是"丢掉所有零词元的项"**：具名的零词元项（实测 90 天窗口的
// `test-prov` / `minimax-m3-stliu14`）说的是"这个 provider 在窗口内出现过、
// 只是没消耗词元"，是真信息，要留。
//
// 丢的是**聚合之后**的一项：多个空名 session 会聚成同一个「未知」桶；只要
// 桶里有任何一个 session 带词元，它就不是零词元，必须留着。逐行丢会把同名
// 桶碎成两行「未知」。
func sharesFrom(rows []stats.SessionStats, dim string, totals stats.SessionStats) []apiShare {
	type agg struct {
		tokens int64
	}
	byName := map[string]*agg{}
	for _, r := range rows {
		name := ""
		switch dim {
		case "project":
			name = r.Project
		case "provider":
			name = r.Provider
		case "model":
			name = r.Model
		}
		name = orUnknown(name)
		a := byName[name]
		if a == nil {
			a = &agg{}
			byName[name] = a
		}
		a.tokens += r.InputTokens + r.OutputTokens + r.CacheCreate + r.CacheRead
	}

	totalTokens := totals.InputTokens + totals.OutputTokens + totals.CacheCreate + totals.CacheRead
	out := make([]apiShare, 0, len(byName))
	for name, a := range byName {
		// 「未知」+ 零词元 = 占位符没有可归因的用量 → 丢掉（理由见函数注释）。
		// 具名的零词元项、以及带词元的「未知」都保留。
		if name == unknownLabel && a.tokens == 0 {
			continue
		}
		s := apiShare{Name: name, Tokens: a.tokens}
		if totalTokens > 0 {
			s.TokenShare = float64(a.tokens) / float64(totalTokens)
		}
		out = append(out, s)
	}
	// tokens 降序；同 tokens 按名字排（稳定）
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tokens != out[j].Tokens {
			return out[i].Tokens > out[j].Tokens
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ---------------------------------------------------------------------------
// 页面与静态资源
// ---------------------------------------------------------------------------

// handleUI 返回看板页面。
func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := indexHTML(s.opts.Version)
	if err != nil {
		http.Error(w, "read asset: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// 页面本身不缓存（资源带版本号 query）
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// handleAsset 返回静态资源（app.js / usage.js / … / style.css）。
func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/ui/")
	// 只允许 assets 目录下的**单层**文件名（不允许子目录、不允许 ..）。
	if name == "" || strings.ContainsAny(name, "/\\") || name == ".." {
		http.NotFound(w, r)
		return
	}
	switch filepath.Ext(name) {
	case ".js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	data, err := assetFS.ReadFile("assets/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// assetVersion 是静态资源的版本号（用于 ?v= query 防缓存）。
//
// **对全部 embed 资源算内容哈希**（design.md §D10）。
//
// 旧实现只取 assets/app.js 的字节长度 → 只改其它资源（如 sessions.js）时
// 版本号不变 → 浏览器从缓存拿旧文件 → "改了没生效"。这个坑对 usage.js /
// providers.js / claude.js / jsonc.js 同样存在。
//
// embed 的资源运行时不变 → **算一次即可**（sync.Once）。
var (
	assetVersionOnce  sync.Once
	assetVersionValue string
)

func assetVersion() string {
	assetVersionOnce.Do(func() {
		assetVersionValue = assetVersionOf(assetFS)
	})
	return assetVersionValue
}

// assetVersionOf 对 fsys 里的全部文件算内容哈希，取前 8 位十六进制。
//
// **文件名也进哈希**：新增/删除资源同样要 bump 版本（不然页面引用了新文件、
// 旧页面还拿着旧版本号）。
//
// 遍历顺序固定（自己排一遍）——同样的内容必须算出同样的版本号。
//
// 抽成独立函数是为了可测：embed 的资源运行时不可变，没法在测试里改真文件。
func assetVersionOf(fsys fs.FS) string {
	var files []string
	_ = fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 读不到就跳过
		}
		if d.IsDir() {
			return nil
		}
		files = append(files, path)
		return nil
	})
	sort.Strings(files)

	h := sha256.New()
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			continue
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}
