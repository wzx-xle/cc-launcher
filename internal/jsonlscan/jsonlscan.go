// Package jsonlscan 提供 JSON 的 token 流原语：跳过一个值、遍历顶层对象的字段。
//
// # 为什么需要它
//
// Claude Code 的会话记录（jsonl）里混着 prompt、message、tool 输出等**大体积
// 内容**。读它们做元数据提取时，**那些内容绝不能进内存**——既有 spec
// `session-cwd-enrichment` 明文禁止（"prompt / message 内容绝不落盘、落库或进
// 内存"）。
//
// 标准库的 `json.Unmarshal(data, &v)` 会把**整个值**物化；即便用
// `json.RawMessage` 中转，也已经把它读进内存了。**只有 token 流**能做到
// "看一眼结构、不看内容"。
//
// # 两个原语
//
//   - [SkipValue]：跳过 decoder 当前位置的一个 JSON 值（流式，不物化）
//   - [ScanObject]：遍历顶层对象的字段，**调用方不要的字段一律跳过**
//
// # 硬约束：永不返回 RawMessage
//
// 原语只提供"跳过"与"按字段名解码进调用方给的结构体"两种能力，**不提供
// "把这个值原样交给你"**。这是刻意的：一旦有了返回原始字节的出口，调用方
// 迟早会顺手把 `message` 整个读进内存——那正是这个包要防的事。
package jsonlscan

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrNonObject 表示当前位置不是一个 JSON 对象。
var ErrNonObject = errors.New("顶层不是 JSON 对象")

// SkipValue 跳过 decoder 当前位置的一个 JSON 值（不解码其内容）。
//
// 用 token 流实现：标量读一个 token 即可；对象 / 按嵌套深度读到配对的闭合符
// 为止——**全程不构造任何中间字符串或字节切片**。
//
// 这是本包最关键的原语：跳过 `message` 这种大字段时，它的内容一个字节都
// 不进内存。
func SkipValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil // 标量：读一个 token 就过去了
	}
	switch delim {
	case '{', '[':
		depth := 1
		for depth > 0 {
			t, err := dec.Token()
			if err != nil {
				return err
			}
			if d, ok := t.(json.Delim); ok {
				switch d {
				case '{', '[':
					depth++
				case '}', ']':
					depth--
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("意外的定界符 %q", delim)
	}
}

// ScanObject 遍历 decoder 处的 JSON 对象的顶层字段。
//
// 对每个顶层字段，fn 被调用一次：
//
//   - fn 返回 (nil, nil)    → 该字段的值被**跳过**（token 流前进，**不物化**）
//   - fn 返回 (target, nil) → 该字段的值被解码进 target
//   - fn 返回 (nil, err)    → 立即停止遍历并返回该错误
//
// target 必须是**非 nil 的指针**（指向调用方要的强类型目标，如 `*string`）。
// **调用方不要的字段一律返回 nil** —— 它们被 token 流跳过，不进内存。
//
// # 为什么回调返回目标指针，而不是"要不要"的布尔
//
// 若回调只回答"要不要"，解码器就得自己决定把值放到哪——要么解成一个
// `any`（那会把对象字段整个物化，**正是本包要防的事**），要么解进一个固定
// 结构体（那字段顺序与类型都对不上）。**由调用方给出目标指针**，解码器只做
// "把这个值填进去"，物化范围完全由调用方掌控。
//
// # 类型不匹配不会中断遍历
//
// 字段的值与 target 的类型不符时（`json.UnmarshalTypeError`），该字段被视为
// **没有取到**，遍历继续。这让"字段级白名单"的语义成立：白名单里的字段类型
// 不对时，只丢那一个字段，不影响同一对象里的其它字段。
//
// # 字段顺序无关
//
// fn 拿到的只有字段名，**看不到已经解码的值**——所以"按已解码的值决定要不要
// 取"是做不到的。需要"解码完再判断"时，让调用方在 ScanObject 返回后判断
// （例如 `type == "ai-title"` 才认 `aiTitle`）。
func ScanObject(dec *json.Decoder, fn func(key string) (target any, err error)) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return ErrNonObject
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return ErrNonObject
		}
		target, err := fn(key)
		if err != nil {
			return err
		}
		if target == nil {
			if err := SkipValue(dec); err != nil {
				return err
			}
			continue
		}
		// 解码进 target。**类型不匹配 → 跳过该字段、继续遍历**。
		//
		// json.Decoder 在类型不匹配时**已经消费了那个值**（它先解析完整值再
		// 赋值），所以后续遍历能正常继续。
		if err := dec.Decode(target); err != nil {
			var typeErr *json.UnmarshalTypeError
			if errors.As(err, &typeErr) {
				continue
			}
			return err
		}
	}
	// 消费结尾的 '}'
	_, err = dec.Token()
	return err
}
