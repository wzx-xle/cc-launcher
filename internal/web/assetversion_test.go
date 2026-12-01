package web

import (
	"testing"
	"testing/fstest"
)

// TestAssetVersionOf_ChangesWithAnyAsset 断言**任一**前端资源变化 → 版本号变化。
//
// 这是旧实现的 bug：assetVersion() 只取 assets/app.js 的字节长度 → 只改
// sessions.js 时版本号不变 → 浏览器拿旧文件 → "改了没生效"。
//
// embed 的资源运行时不可变，所以用 fstest.MapFS 造用例。
func TestAssetVersionOf_ChangesWithAnyAsset(t *testing.T) {
	base := fstest.MapFS{
		"assets/app.js":      {Data: []byte("app")},
		"assets/sessions.js": {Data: []byte("sessions")},
		"assets/style.css":   {Data: []byte("style")},
	}
	before := assetVersionOf(base)
	if len(before) != 8 {
		t.Fatalf("版本号长度 = %d，期望 8: %q", len(before), before)
	}

	// 改 sessions.js（**不是** app.js）→ 版本号必须变
	changed := fstest.MapFS{
		"assets/app.js":      {Data: []byte("app")},
		"assets/sessions.js": {Data: []byte("sessions-v2")},
		"assets/style.css":   {Data: []byte("style")},
	}
	if assetVersionOf(changed) == before {
		t.Error("改了 sessions.js 之后版本号应当变化")
	}

	// 改 style.css → 版本号也必须变
	changed2 := fstest.MapFS{
		"assets/app.js":      {Data: []byte("app")},
		"assets/sessions.js": {Data: []byte("sessions")},
		"assets/style.css":   {Data: []byte("style-v2")},
	}
	if assetVersionOf(changed2) == before {
		t.Error("改了 style.css 之后版本号应当变化")
	}

	// 新增资源 → 版本号必须变（不然页面引用新文件还拿旧版本号）
	added := fstest.MapFS{
		"assets/app.js":      {Data: []byte("app")},
		"assets/sessions.js": {Data: []byte("sessions")},
		"assets/style.css":   {Data: []byte("style")},
		"assets/extra.js":    {Data: []byte("extra")},
	}
	if assetVersionOf(added) == before {
		t.Error("新增资源之后版本号应当变化")
	}
}

// TestAssetVersionOf_Stable 断言同样的内容算出同样的版本号。
func TestAssetVersionOf_Stable(t *testing.T) {
	fsys := fstest.MapFS{
		"assets/app.js": {Data: []byte("app")},
		"assets/b.js":   {Data: []byte("b")},
	}
	first := assetVersionOf(fsys)
	for i := 0; i < 5; i++ {
		if got := assetVersionOf(fsys); got != first {
			t.Fatalf("版本号不稳定: %q != %q", got, first)
		}
	}
}

// TestAssetVersion_EmbeddedAssetsNonEmpty 断言 embed 资源的版本号可用。
func TestAssetVersion_EmbeddedAssetsNonEmpty(t *testing.T) {
	v := assetVersion()
	if len(v) != 8 {
		t.Errorf("版本号 = %q，期望 8 位十六进制", v)
	}
	if v == "00000000" {
		t.Error("版本号不该是全零")
	}
}
