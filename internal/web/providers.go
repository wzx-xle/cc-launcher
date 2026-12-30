package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"cc-launcher/internal/provider"
	"cc-launcher/internal/templates"
)

// fileEnvelope 是"读一个可编辑文件"的统一响应体。
//
// 为什么用信封而不是直接把文件内容当响应体：
//   - provider 是 JSON、CLAUDE.md 是 Markdown —— 响应体的类型没法统一
//   - etag 必须一起给客户端（乐观锁的令牌），塞进信封最省事
//
// Content 是**原文**（逐字节），不是解析后再序列化的结果 —— 用户手写的
// 缩进、字段顺序都要原样保留。
type fileEnvelope struct {
	Content string `json:"content"`
	ETag    string `json:"etag"`
}

// writeEnvelope 是写接口的请求体。
//
// 写接口的 body 一律是 JSON 信封（哪怕写的是 Markdown 文件）：这样
// Content-Type: application/json 才是诚实的，CSRF 闸也才站得住。
type writeEnvelope struct {
	Content string `json:"content"`
}

// conflictBody 是 409（乐观锁冲突）的响应体。
//
// 把**当前文件内容**一起带回去：客户端可以据此提示"文件已被其他程序修改"，
// 也可以让用户手动合并，而不是只能干瞪眼。
type conflictBody struct {
	Error   string `json:"error"`
	Content string `json:"content"`
	ETag    string `json:"etag"`
}

// validationBody 是 400（配置校验不过）的响应体。
type validationBody struct {
	Error  string   `json:"error"`
	Errors []string `json:"errors"`
}

// providerItem 是 GET /api/providers 的列表项。
//
// archived 字段不加 omitempty：与 note 同约定——字段始终存在，前端可以
// 直接读 p.archived 判断状态。
type providerItem struct {
	Name             string   `json:"name"`
	Note             string   `json:"note"`
	Order            int      `json:"order"`
	HasQuota         bool     `json:"has_quota"`
	HasCredential    bool     `json:"has_credential"`
	Archived         bool     `json:"archived"`
	Error            string   `json:"error,omitempty"`
	ValidationErrors []string `json:"validation_errors,omitempty"`
}

// createProviderRequest 是 POST /api/providers 的请求体。
//
// 两种建法：
//   - {"template": "deepseek", "name": "x"} —— 用模板的 JSON 起头
//   - {"name": "x", "content": "{...}"} —— 直接给原文
type createProviderRequest struct {
	Name     string `json:"name"`
	Template string `json:"template"`
	Content  string `json:"content"`
}

// handleAPIProviders 处理 GET /api/providers：列出 provider。
//
// 默认只返回活跃项（保持既有消费方语义）；带 ?include_archived=1（或 true）
// 时返回活跃 + 归档（活跃在前、归档在后）。
func (s *Server) handleAPIProviders(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	includeArchived := r.URL.Query().Get("include_archived") == "1" ||
		r.URL.Query().Get("include_archived") == "true"
	var (
		infos []provider.Info
		err   error
	)
	if includeArchived {
		infos, err = pm.ListAll()
		if err != nil {
			// 归档目录不可读 / 不是目录时降级为活跃列表：提供商视图不能因为
			// archived/ 坏了就整页 500（活跃配置其实完好）。
			infos, err = pm.List()
		}
	} else {
		infos, err = pm.List()
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]providerItem, 0, len(infos))
	for _, info := range infos {
		items = append(items, providerItem{
			Name:             info.Name,
			Note:             info.Note,
			Order:            info.Order,
			HasQuota:         info.HasQuota,
			HasCredential:    info.HasCredential,
			Archived:         info.Archived,
			Error:            info.Error,
			ValidationErrors: info.ValidationErrors,
		})
	}
	writeJSON(w, http.StatusOK, items)
}

// resolveProviderPath 按名字解析 provider 路径（活跃或归档），并做 web 侧
// 路径白名单复核（落在 providers 目录 / archived 目录内）。
func resolveProviderPath(pm *provider.Manager, name string) (path string, archived bool, ok bool) {
	if pm == nil {
		return "", false, false
	}
	path, archived, ok = pm.Resolve(name)
	if !ok {
		return "", false, false
	}
	if archived {
		want, wok := archivedProviderPath(pm.ProvidersDir(), name)
		if !wok || want != path {
			return "", false, false
		}
	} else {
		want, wok := providerPath(pm.ProvidersDir(), name)
		if !wok || want != path {
			return "", false, false
		}
	}
	return path, archived, true
}

// handleAPIProvider 处理 GET /api/providers/{name}：读一个 provider 的原文。
func (s *Server) handleAPIProvider(w http.ResponseWriter, r *http.Request) {
	data, archived, ok := s.readProviderFile(w, r.PathValue("name"))
	if !ok {
		return
	}
	etag := providerETag(data, archived)
	w.Header().Set("ETag", etag)
	writeJSON(w, http.StatusOK, fileEnvelope{Content: string(data), ETag: etag})
}

// handleAPIProviderPut 处理 PUT /api/providers/{name}：覆盖一个 provider。
//
// 顺序：乐观锁 → 解析请求体 → 写前复核位置 → 校验 → 备份 → 原子写（校验与
// 备份在 provider.Manager.SaveRawAt 里）。
//
// 写前复核位置：读 ETag 之后如果 provider 被归档 / 恢复 / 删除（Resolve
// 结果变了），返回 409 且不往旧路径写——否则会把文件写回旧位置，造出活跃 +
// 归档同名并存。
func (s *Server) handleAPIProviderPut(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	name := r.PathValue("name")
	path, archived, ok := resolveProviderPath(pm, name)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSONError(w, http.StatusNotFound, "provider 不存在")
		} else {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if !etagMatches(r.Header.Get("If-Match"), providerETag(cur, archived)) {
		writeJSON(w, http.StatusConflict, conflictBody{
			Error:   "文件已被其他程序修改，请重新加载后再保存",
			Content: string(cur),
			ETag:    providerETag(cur, archived),
		})
		return
	}

	body, ok := s.decodeWriteEnvelope(w, r)
	if !ok {
		return
	}

	// 写前在 Manager 的同一把锁内复核位置并写入：期间被归档 / 恢复 / 删除
	// → ErrLocationChanged → 409，不往旧路径写。
	if err := pm.SaveRawResolved(name, archived, []byte(body.Content)); err != nil {
		if errors.Is(err, provider.ErrLocationChanged) {
			writeJSONError(w, http.StatusConflict, "文件位置已变化（可能已被归档、恢复或删除），请重新加载后再保存")
			return
		}
		var ve *provider.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusBadRequest, validationBody{
				Error:  "配置校验失败，改动没有写入",
				Errors: ve.Errors,
			})
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	newData, err := os.ReadFile(path)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	etag := providerETag(newData, archived)
	w.Header().Set("ETag", etag)
	writeJSON(w, http.StatusOK, fileEnvelope{Content: string(newData), ETag: etag})
}

// handleAPIProviderCreate 处理 POST /api/providers：新建一个 provider。
func (s *Server) handleAPIProviderCreate(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}

	var body createProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if !validProviderName(name) {
		writeJSONError(w, http.StatusBadRequest, "provider 名不合法（只允许字母、数字、点、下划线、连字符）")
		return
	}
	if _, archived, exists := resolveProviderPath(pm, name); exists {
		if archived {
			writeJSONError(w, http.StatusConflict, "存在同名归档 provider（请先恢复或删除归档项）")
		} else {
			writeJSONError(w, http.StatusConflict, "provider 已存在")
		}
		return
	}

	content := body.Content
	if strings.TrimSpace(content) == "" {
		tpl, ok := templates.ByName(body.Template)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "未知模板或没有提供内容")
			return
		}
		content = tpl.Body
	}
	if err := pm.SaveRaw(name, []byte(content)); err != nil {
		var ve *provider.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusBadRequest, validationBody{
				Error:  "配置校验失败，没有创建",
				Errors: ve.Errors,
			})
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	path, _ := providerPath(pm.ProvidersDir(), name)
	data, _ := os.ReadFile(path)
	etag := providerETag(data, false)
	w.Header().Set("ETag", etag)
	writeJSON(w, http.StatusOK, fileEnvelope{Content: string(data), ETag: etag})
}

// handleAPIProviderCopy 处理 POST /api/providers/{name}/copy：复制一份。
//
// 源名字解析活跃或归档（归档项也可复制成新的活跃 provider）；新名字不得在
// 活跃或归档任一处存在。
func (s *Server) handleAPIProviderCopy(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	var body createProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	newName := strings.TrimSpace(body.Name)
	if !validProviderName(newName) {
		writeJSONError(w, http.StatusBadRequest, "provider 名不合法")
		return
	}
	if _, archived, exists := resolveProviderPath(pm, newName); exists {
		if archived {
			writeJSONError(w, http.StatusConflict, "存在同名归档 provider（请先恢复或删除归档项）")
		} else {
			writeJSONError(w, http.StatusConflict, "provider 已存在")
		}
		return
	}

	src, _, ok := s.readProviderFile(w, r.PathValue("name"))
	if !ok {
		return
	}
	if err := pm.SaveRaw(newName, src); err != nil {
		var ve *provider.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusBadRequest, validationBody{
				Error:  "配置校验失败，没有创建",
				Errors: ve.Errors,
			})
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	path, _ := providerPath(pm.ProvidersDir(), newName)
	data, _ := os.ReadFile(path)
	etag := providerETag(data, false)
	w.Header().Set("ETag", etag)
	writeJSON(w, http.StatusOK, fileEnvelope{Content: string(data), ETag: etag})
}

// handleAPIProviderDelete 处理 DELETE /api/providers/{name}：删一个 provider
// （活跃或归档，按名字解析）。
//
// 连带清掉额度数据文件里它的条目 —— 不然删掉的 provider 还留着额度数据，
// 看着像"这个 provider 还在用"。
func (s *Server) handleAPIProviderDelete(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	name := r.PathValue("name")
	// 名字先过白名单；解析与删除在 Manager 锁内一次完成（避免解析后文件被
	// 归档 / 恢复挪走的竞态）。
	if !validProviderName(name) {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}
	if err := pm.DeleteResolved(name); err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "provider 不存在")
		} else {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.pruneQuotaEntries()
	writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

// handleAPIProviderArchive 处理 POST /api/providers/{name}/archive：把活跃
// provider 移入 archived/ 子目录。
func (s *Server) handleAPIProviderArchive(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	name := r.PathValue("name")
	if !validProviderName(name) {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}
	if err := pm.Archive(name); err != nil {
		switch {
		case errors.Is(err, provider.ErrNotFound):
			writeJSONError(w, http.StatusNotFound, "provider 不存在或已在归档中")
		case errors.Is(err, provider.ErrConflict):
			writeJSONError(w, http.StatusConflict, "归档目录中已存在同名 provider")
		default:
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"archived": name})
}

// handleAPIProviderRestore 处理 POST /api/providers/{name}/restore：把归档
// provider 移回活跃目录。
func (s *Server) handleAPIProviderRestore(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	name := r.PathValue("name")
	if !validProviderName(name) {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}
	if err := pm.Restore(name); err != nil {
		switch {
		case errors.Is(err, provider.ErrNotFound):
			writeJSONError(w, http.StatusNotFound, "provider 不存在或不在归档中")
		case errors.Is(err, provider.ErrConflict):
			writeJSONError(w, http.StatusConflict, "活跃目录中已存在同名 provider")
		default:
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": name})
}

// pruneQuotaEntries 清掉额度数据文件里"配置已不存在"的 provider 条目。
//
// live 集合 = **当前存在的全部 provider**（活跃 + 归档）——
// "这轮没刷它" ≠ "它被删了"，两件事不能混；归档项也必须算 live，否则删除
// 别的 provider 会把归档项的额度条目误清。
func (s *Server) pruneQuotaEntries() {
	if s.opts.QuotaStore == nil || s.opts.Providers == nil {
		return
	}
	infos, err := s.opts.Providers.ListAll()
	if err != nil {
		return
	}
	live := make(map[string]bool, len(infos))
	for _, info := range infos {
		live[info.Name] = true
	}
	_ = s.opts.QuotaStore.Prune(live)
}

// readProviderFile 读一个 provider 的原文（活跃或归档）；出错时自己写响应并
// 返回 false。
func (s *Server) readProviderFile(w http.ResponseWriter, name string) (data []byte, archived bool, ok bool) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return nil, false, false
	}
	path, archived, ok := resolveProviderPath(pm, name)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return nil, false, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSONError(w, http.StatusNotFound, "provider 不存在")
		} else {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return nil, false, false
	}
	return data, archived, true
}

// decodeWriteEnvelope 解析写接口的请求体。
func (s *Server) decodeWriteEnvelope(w http.ResponseWriter, r *http.Request) (writeEnvelope, bool) {
	var body writeEnvelope
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return writeEnvelope{}, false
	}
	return body, true
}
