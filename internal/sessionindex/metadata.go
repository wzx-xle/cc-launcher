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

// recordTypeCostState 是"累计用量记录"的 type 值。
const recordTypeCostState = "cost-state"

// readMetadata 从会话记录文件里取白名单元数据（cwd / 标题 / 开始时间 / 用量），填进 sess。
//
// # 逐行读 + 行级预筛
//
// 文件动辄几十 MB（实测最大 44.9 MB），**不能**整file读进内存，也不能
// "读前 N KB"——`ai-title` 的字节偏移中位是 192 KB、最大 5 MB，读头部拿不到；
// `cost-state` 也可能出现在任意位置。
//
// 所以：逐行流式读，**只对可能携带白名单字段的行做 JSON 解析**，其余行只做
// 字节匹配就跳过。
//
// # 必须读到文件尾
//
// `cost-state` 记录可能出现在任意位置（标题之后也要继续扫），所以不再
// "标题命中即停"。元数据字段（cwd / 标题 / 开始时间）各自命中后就不再解析
// 它们，后面的行只找 `cost-state`。
//
// # 用量聚合
//
// `cost-state` 的 `modelUsage` 是累计快照：同一 `startTime` 下的多条记录
// 是同一段会话的更新（取最后一条）；恢复 / 压缩会开启新的 `startTime` 段
// （各段相加）。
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
	acc := &usageAccumulator{byStart: map[int64]Usage{}}
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 {
			extractFields(line, sess, needStart, acc)
			if !sess.StartTime.IsZero() {
				needStart = false
			}
		}
		if readErr != nil {
			// io.EOF 或读失败 → 到此为止。**已取到的字段保留**。
			break
		}
	}

	if !acc.seen {
		return
	}
	total := acc.noStart
	for _, u := range acc.byStart {
		total.Input += u.Input
		total.Output += u.Output
		total.CacheRead += u.CacheRead
		total.CacheCreation += u.CacheCreation
	}
	sess.Usage = &total
}

// usageAccumulator 汇总 `cost-state` 记录的用量。
//
// `byStart` 按 startTime 分段（同段后一条覆盖前一条）；`startTime` 缺失或
// 类型不对的记录没有段键可用，**不能都塞进 key 0**（会互相覆盖、少算），
// 单独累加进 `noStart`。`seen` 区分「没有 cost-state」与「有但全零」。
type usageAccumulator struct {
	byStart map[int64]Usage
	noStart Usage
	seen    bool
}

// add 记入一条 cost-state 记录；start 为 nil 表示 startTime 缺失/类型不对。
func (a *usageAccumulator) add(start *int64, u Usage) {
	a.seen = true
	if start == nil {
		a.noStart.Input += u.Input
		a.noStart.Output += u.Output
		a.noStart.CacheRead += u.CacheRead
		a.noStart.CacheCreation += u.CacheCreation
		return
	}
	a.byStart[*start] = u
}

// modelUsage 是 `cost-state` 的 `modelUsage.<model>` 里**白名单部分**。
//
// 只解码四个词元计数 —— `costUSD` / `thinkingTokens` 等其余字段不读。
type modelUsage struct {
	InputTokens              int64 `json:"inputTokens"`
	OutputTokens             int64 `json:"outputTokens"`
	CacheReadInputTokens     int64 `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64 `json:"cacheCreationInputTokens"`
}

// extractFields 从一行 JSON 里取白名单字段，填进 sess / 累计用量。
//
// # 字段级白名单
//
//   - `cwd` —— **任何**记录类型都允许取（真实数据里第一条带 cwd 的记录
//     100% 是 `attachment`；按记录类型过滤会让 cwd 永远取不到）
//   - `aiTitle` —— **只有** `type == "ai-title"` 的记录才取
//   - `timestamp` —— 只取第一条（作为开始时间）
//   - `cost-state` 的 `startTime` 与 `modelUsage` —— **只有**
//     `type == "cost-state"` 的记录才累计
//
// 其余字段一律**跳过**（token 流不物化）——`message` / `lastPrompt` /
// `costUSD` 的内容因此从不进内存。
//
// # 两遍扫描的用意
//
// `aiTitle` 的取用**取决于同一对象里的 `type`**，而 jsonlscan 的回调只看得到
// 字段名、看不到已解码的值 → 想"看 type 再决定要不要 aiTitle"只能扫两遍：
//
//  1. 第一遍：取 `cwd` + `type`（`type` 只在**这行可能有 aiTitle / cost-state** 时才取）
//  2. 第二遍：**只有** type 是 `ai-title` 时才取 `aiTitle`
//
// 代价：ai-title 记录被解析两次（每个文件至多一条），可忽略。
func extractFields(line []byte, sess *Session, wantStart bool, acc *usageAccumulator) {
	needCwd := sess.Cwd == ""
	needTitle := sess.Title == ""
	needStart := wantStart && sess.StartTime.IsZero()

	// 行级预筛：只有可能携带白名单字段的行才做 JSON 解析。
	//
	// 元数据字段匹配的是**带引号的键名**：`"cwd"` / `"aiTitle"` / `"timestamp"`。
	// 合法 JSON 里字符串值中的引号会被转义成 `\"`，不会凑成这些字节序列
	// → 不会误命中。（Claude Code 写出的键名是纯 ASCII，不会转义。）
	hasCwd := needCwd && bytes.Contains(line, []byte(`"cwd"`))
	hasTitle := needTitle && bytes.Contains(line, []byte(`"aiTitle"`))
	// 开始时间：只在**还没找到**时才把带 timestamp 的行纳入解析范围。
	hasStart := needStart && bytes.Contains(line, []byte(`"timestamp"`))
	// 用量：匹配的是 `"type":"cost-state"` 这个**键值对**，不是单独的
	// `"cost-state"` 字面量 —— 否则内容里引用这个词的大 tool 输出行也会被
	// 完整解析一遍（几 MB 的行每轮索引重建都要走 token 流）。
	hasCostState := bytes.Contains(line, []byte(`"type":"cost-state"`)) ||
		bytes.Contains(line, []byte(`"type": "cost-state"`))
	if !hasCwd && !hasTitle && !hasStart && !hasCostState {
		return
	}

	var rec record
	dec := json.NewDecoder(bytes.NewReader(line))
	err := jsonlscan.ScanObject(dec, func(key string) (any, error) {
		switch key {
		case "cwd":
			if hasCwd {
				return &rec.Cwd, nil
			}
		case "type":
			if hasTitle || hasCostState {
				return &rec.Type, nil
			}
		case "timestamp":
			if hasStart {
				return &rec.Timestamp, nil
			}
		case "startTime":
			if hasCostState {
				return &rec.StartTime, nil
			}
		case "modelUsage":
			if hasCostState {
				return &rec.ModelUsage, nil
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

	// 用量：只认 `type == "cost-state"` 的记录；同一 startTime 后一条覆盖前一条。
	if hasCostState && rec.Type == recordTypeCostState {
		u := Usage{}
		for _, m := range rec.ModelUsage {
			u.Input += m.InputTokens
			u.Output += m.OutputTokens
			u.CacheRead += m.CacheReadInputTokens
			u.CacheCreation += m.CacheCreationInputTokens
		}
		acc.add(rec.StartTime, u)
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
// 只有这些字段——其余内容不进内存。
type record struct {
	Type       string
	Cwd        string
	Title      string
	Timestamp  string
	StartTime  *int64
	ModelUsage map[string]modelUsage
}
