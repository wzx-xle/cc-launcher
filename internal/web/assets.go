package web

import (
	"embed"
	"strings"
)

// assetFS 内嵌前端资源（HTML / CSS / JS）。
//
// 零外部依赖：页面不 fetch 任何互联网资源，离线可用；无前端框架、无 CDN
// 图表库——图表是手写 SVG（web-usage-stats-ui §D12）。
//
// 资源按视图拆成多个文件（web-config-console 决策 1）：外壳 + 四个视图 +
// 编辑器 + 高亮。**仍然没有构建步骤**——全是手写的原生 JS。
//
//go:embed assets/index.html assets/app.js assets/usage.js assets/usageformat.js assets/rangedate.js assets/providers.js assets/claude.js assets/sessions.js assets/editor.js assets/highlight.js assets/jsonc.js assets/style.css
var assetFS embed.FS

// indexHTML 返回看板页面，内容里的资源版本占位符已替换成当前版本号，
// 版本号占位符已替换成 ccl 的版本号。
//
// 版本号进 query（?v=）→ 浏览器不会拿旧资源（design.md §D12「静态资源带
// 版本化 query」）。
//
// version 是 ccl 的版本（cmd 层传 main.Version 进来）—— 显示在页头。
func indexHTML(version string) ([]byte, error) {
	data, err := assetFS.ReadFile("assets/index.html")
	if err != nil {
		return nil, err
	}
	s := strings.ReplaceAll(string(data), "__ASSET_VERSION__", assetVersion())
	s = strings.ReplaceAll(s, "__APP_VERSION__", displayVersion(version))
	return []byte(s), nil
}

// displayVersion 归一版本号，给页头显示。
//
// **去掉前导 "v"**：本仓的 CHANGELOG 段与 release notes 用的都是不带 "v" 的
// 写法（`## [0.28.3]`），页头跟着走。空 = "dev"（没注入 ldflags 的构建）。
//
// 后面的部分原样保留：`git describe --tags` 在"领先于 tag"时会给出
// `v0.28.3-6-g2f479e9`，在脏工作区还会带 `-dirty` —— 那正是排障时要看的信息。
func displayVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "dev"
	}
	return strings.TrimPrefix(v, "v")
}
