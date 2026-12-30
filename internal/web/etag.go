package web

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// etagOf 计算内容的实体标签（sha256 前 8 字节 = 16 个 hex 字符）。
//
// 为什么用内容哈希而不是 mtime+size：
//   - mtime 的精度受文件系统限制（有些平台 1 秒），一秒内两次写会撞
//   - 内容哈希天生"内容相同即同一份"，复制粘贴出来的文件也算同一份
//
// 长度取 16 个 hex 字符（64 bit）：够短（放 header 里不啰嗦），够用。
//
// **这不是安全边界**——它是并发检测用的（"我读到的还是不是这一份"）。
// 安全边界是鉴权（token + cookie）。
func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// providerETag 计算 provider 配置的实体标签：内容 + 所在位置（活跃 / 归档）。
//
// **位置必须进 ETag**：provider 被归档 / 恢复后内容字节不变，如果 ETag 只
// 看内容，客户端拿着归档前读到的 tag 来保存会命中归档后的文件（静默写进
// 另一个位置）——spec 要求此时返回 409。把位置编进哈希后，旧 tag 自然失配，
// 客户端重新加载即可拿到新位置的 tag。
func providerETag(data []byte, archived bool) string {
	prefix := []byte("active\x00")
	if archived {
		prefix = []byte("archived\x00")
	}
	buf := make([]byte, 0, len(prefix)+len(data))
	buf = append(buf, prefix...)
	buf = append(buf, data...)
	return etagOf(buf)
}

// etagMatches 判断客户端带来的 If-Match 是否匹配当前内容。
//
// 比较忽略引号：HTTP 的 etag 语法允许带引号（"abc"），浏览器 fetch 的
// If-Match 头通常带引号，而我们自己算出来的是裸串——两边都得认。
func etagMatches(ifMatch, current string) bool {
	if ifMatch == "" || current == "" {
		return false
	}
	return strings.Trim(ifMatch, `"`) == strings.Trim(current, `"`)
}
