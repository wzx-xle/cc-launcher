// Package sessiondir 提供「session id → 工作目录」的反查能力。
//
// 背景（web-usage-stats-ui design.md §D6）：Claude Code 把每个会话的完整记录
// 写进 `~/.claude/projects/<编码cwd>/<session-id>.jsonl`，文件名就是 session id
// （与 telemetry.db 的 sessions.id 同一套 uuid），每条记录里带真实 `cwd` 字段。
//
// 纪律（spec/session-cwd-enrichment §"session cwd falls back to Claude Code
// session records"）：
//   - 只取顶层 `cwd` 字段；取到即停止解析
//   - **prompt / message 内容绝不落盘、落库或进内存**——本实现用
//     jsonlscan 的 token 流逐个跳过非 cwd 的值，不把整条记录反序列化进 map
//   - 目录名是编码后的 cwd，编码规则不唯一（`-` 与路径分隔符歧义），
//     **禁止**用目录名反推 cwd
//   - best-effort：文件缺失 / 读不到 / 无 cwd 字段 → 返回空串，不报错
//
// # 与 sessionindex 的分工（别把纪律推广错了）
//
// 本包的 resolver 是**字段级**读取：它只认顶层 `cwd`，**不看记录的 type**。
//
// 而 internal/sessionindex 用的是**记录类型黑名单**（"只有 ai-title 记录才
// 取 aiTitle"这类规则）——那是**它**的策略，**不适用**于本包：本包的 resolver
// 必须按原样读 cwd，**任何记录类型**（含 `user` / `assistant`）里出现的
// cwd 都算数。两侧互相指认，免得后来人把黑名单当通用纪律推广、把 resolver
// 弄坏（`cwd` 在真实数据里第一条就出现在 `attachment` 记录里——按类型
// 黑名单过滤会让 cwd **永远取不到**）。
package sessiondir

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"cc-launcher/internal/jsonlscan"
)

// Resolver 按 session id 反查工作目录。
//
// 零值不可用——必须用 NewResolver 构造。
type Resolver struct {
	projectsDir string
}

// NewResolver 构造 Resolver，projectsDir 是 Claude Code 的会话目录
// （通常是 ~/.claude/projects）。
func NewResolver(projectsDir string) *Resolver {
	return &Resolver{projectsDir: projectsDir}
}

// DefaultProjectsDir 返回默认的 Claude Code 会话目录 ~/.claude/projects。
func DefaultProjectsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "projects"), nil
}

// ProjectsDir 返回 resolver 使用的会话目录。
func (r *Resolver) ProjectsDir() string { return r.projectsDir }

// ResolveCwd 返回 sessionID 对应的工作目录；查不到返回空串。
//
// 定位方式：遍历 projectsDir 下的每个子目录，找 `<subdir>/<sessionID>.jsonl`。
// 命中后逐条解析该文件，**在第一个带顶层 `cwd` 字段的记录处停止**。
func (r *Resolver) ResolveCwd(sessionID string) string {
	if sessionID == "" || r == nil || r.projectsDir == "" {
		return ""
	}
	// session id 是 uuid；含路径分隔符 / 点号的一律拒绝（防目录穿越）。
	if strings.ContainsAny(sessionID, `/\`) || sessionID == "." || sessionID == ".." {
		return ""
	}

	entries, err := os.ReadDir(r.projectsDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(r.projectsDir, e.Name(), sessionID+".jsonl")
		cwd, ok := readCwdFromSessionFile(path)
		if ok {
			return cwd
		}
	}
	return ""
}

// readCwdFromSessionFile 从会话记录文件里取第一条含顶层 cwd 的记录。
//
// 返回 (cwd, true) 表示命中；("", false) 表示文件缺失 / 解析失败 / 无 cwd。
func readCwdFromSessionFile(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	for {
		cwd, found, err := decodeObjectCwd(dec)
		if err != nil {
			// 文件读完（io.EOF）/ 损坏 / 非 JSON 行 → 到此为止。
			return "", false
		}
		if found {
			return cwd, true
		}
	}
}

// decodeObjectCwd 从 decoder 里读下一个顶层 JSON 对象，取其顶层 "cwd" 字段。
//
// 返回 (cwd, true, nil) 命中；("", false, nil) 该对象无 cwd 字段；
// (", false, err) 解析失败或已到 EOF。
//
// 关键点：非 cwd 的字段交给 jsonlscan.ScanObject **跳过**，不把值反序列化进
// 内存——prompt 内容因此不会驻留在进程里。
func decodeObjectCwd(dec *json.Decoder) (string, bool, error) {
	var field cwdField
	err := jsonlscan.ScanObject(dec, func(key string) (any, error) {
		if key != "cwd" {
			// 不想要的字段 → token 流跳过，**不物化**。
			return nil, nil
		}
		return &field, nil
	})
	if err != nil {
		return "", false, err
	}
	if !field.valid {
		return "", false, nil
	}
	return field.value, true, nil
}

// cwdField 是 `cwd` 字段的接收器。
//
// 为什么不用裸 `*string`：要区分「**没有** cwd 字段」与「cwd 字段在、但类型
// 不对（不是字符串）」——后者按「没有 cwd」处理（继续看下一条记录）。
// 裸 `*string` 分不清这两种情况，也分不清「cwd 是空字符串」。
type cwdField struct {
	value string
	valid bool // 字段存在且是字符串
}

// UnmarshalJSON 把 cwd 的值解出来。
//
// 类型不对时返回 json.UnmarshalTypeError —— jsonlscan 会**跳过该字段**、
// 继续遍历（字段级白名单的语义：只丢这一个字段，不影响同对象里其它字段）。
func (c *cwdField) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	c.value = s
	c.valid = true
	return nil
}
