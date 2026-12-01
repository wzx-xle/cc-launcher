package sessionindex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"time"

	"cc-launcher/internal/jsonlscan"
)

// recordTypeAITitle 是"带标题的记录"的 type 值。
const recordTypeAITitle = "ai-title"

// readMetadata 从会话记录文件里取白名单元数据（cwd / 标题），填进 sess。
//
// # 逐行读 + 行级预筛
//
// 文件动辄几十 MB（实测最大 44.9 MB），**不能**整file读进内存，也不能
// "读前 N KB"——`ai-title` 的字节偏移中位是 192 KB、最大 5 MB，读头部拿不到。
//
// 所以：逐行流式读，**只对可能携带白名单字段的行做 JSON 解析**，其余行只做
// 字节匹配就跳过。
//
// # 命中即停
//
// `ai-title` 命中即停（不再往下读）；cwd 几乎第一条就命中（实测每个文件第一
// 条带 cwd 的记录 100% 是 `attachment`），取到就不再为它解析别的行。
func readMetadata(path string, sess *Session) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	// bufio.Reader 而不是 bufio.Scanner：Scanner 有默认 64KB 的单行上限，
	// 而会话记录里**单行可能很大**（一次大 tool 输出就是几 MB）——撞上限会
	// 让整个文件读不下去。
	br := bufio.NewReaderSize(f, 64*1024)
	// needStart：还在找"开始时间"（第一条带 timestamp 的记录）。
	//
	// 实测：会话开头几条是 last-prompt / mode / permission-mode 这类**没有
	// 时间戳**的元信息记录，第一条带 timestamp 的记录在第 5 条左右
	// （那条 attachment）。找到之后就不再找了 —— 否则每条带 timestamp 的记录
	// 都要解析（行级预筛会失效，慢一个数量级）。
	needStart := true
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 {
			extractFields(line, sess, needStart)
			if !sess.StartTime.IsZero() {
				needStart = false
			}
			if sess.Title != "" {
				// ai-title 命中即停。
				return
			}
		}
		if readErr != nil {
			// io.EOF 或读失败 → 到此为止。**已取到的字段保留**。
			return
		}
	}
}

// extractFields 从一行 JSON 里取白名单字段，填进 sess。
//
// # 字段级白名单
//
//   - `cwd` —— **任何**记录类型都允许取（真实数据里第一条带 cwd 的记录
//     100% 是 `attachment`；按记录类型过滤会让 cwd 永远取不到）
//   - `aiTitle` —— **只有** `type == "ai-title"` 的记录才取
//
// 其余字段一律**跳过**（token 流不物化）——`message` / `lastPrompt` /
// `cost-state` 的内容因此从不进内存。
//
// # 两遍扫描的用意
//
// `aiTitle` 的取用**取决于同一对象里的 `type`**，而 jsonlscan 的回调只看得到
// 字段名、看不到已解码的值 → 想"看 type 再决定要不要 aiTitle"只能扫两遍：
//
//  1. 第一遍：取 `cwd` + `type`（`type` 只在**这行可能有 aiTitle** 时才取）
//  2. 第二遍：**只有** type 是 `ai-title` 时才取 `aiTitle`
//
// 代价：ai-title 记录被解析两次（每个文件至多一条），可忽略。
func extractFields(line []byte, sess *Session, wantStart bool) {
	needCwd := sess.Cwd == ""
	needTitle := sess.Title == ""
	needStart := wantStart && sess.StartTime.IsZero()
	if !needCwd && !needTitle && !needStart {
		return
	}

	// 行级预筛：只有可能携带白名单字段的行才做 JSON 解析。
	//
	// 匹配的是**带引号的键名**：`"cwd"` / `"aiTitle"`。合法 JSON 里字符串值中
	// 的引号会被转义成 `\"`，不会凑成 `"cwd"` → 不会误命中。
	// （Claude Code 写出的键名是纯 ASCII，不会转义。）
	hasCwd := needCwd && bytes.Contains(line, []byte(`"cwd"`))
	hasTitle := needTitle && bytes.Contains(line, []byte(`"aiTitle"`))
	// 开始时间：只在**还没找到**时才把带 timestamp 的行纳入解析范围。
	hasStart := needStart && bytes.Contains(line, []byte(`"timestamp"`))
	if !hasCwd && !hasTitle && !hasStart {
		return
	}

	var rec record
	dec := json.NewDecoder(bytes.NewReader(line))
	err := jsonlscan.ScanObject(dec, func(key string) (any, error) {
		switch key {
		case "cwd":
			return &rec.Cwd, nil
		case "type":
			if hasTitle {
				return &rec.Type, nil
			}
		case "timestamp":
			if hasStart {
				return &rec.Timestamp, nil
			}
		}
		return nil, nil
	})
	if err != nil {
		// **单行解析失败只跳过该行**——已取到的字段不受影响。
		return
	}

	// cwd 取**第一条**非空值（与 sessiondir 的 resolver 口径一致）。
	if needCwd && rec.Cwd != "" {
		sess.Cwd = rec.Cwd
	}

	// 开始时间：**第一条**带 timestamp 的记录说了算（后面的不覆盖）。
	if hasStart && rec.Timestamp != "" {
		if ts, err := time.Parse(time.RFC3339, rec.Timestamp); err == nil {
			sess.StartTime = ts
		}
	}

	if !hasTitle || rec.Type != recordTypeAITitle {
		return
	}

	// 第二遍：严格白名单——只有 ai-title 记录的 aiTitle 才被解码。
	dec2 := json.NewDecoder(bytes.NewReader(line))
	if err := jsonlscan.ScanObject(dec2, func(key string) (any, error) {
		if key == "aiTitle" {
			return &rec.Title, nil
		}
		return nil, nil
	}); err != nil {
		return
	}
	sess.Title = rec.Title
}

// record 是一条会话记录的**白名单部分**。
//
// 只有三个字段——其余内容不进内存。
type record struct {
	Type      string
	Cwd       string
	Title     string
	Timestamp string
}
