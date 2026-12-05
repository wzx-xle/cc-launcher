package web

import (
	"testing"
	"time"
)

// TestResolveWindow_PresetEqualsSameCustomRange 钉死 usage-range-picker design D5。
//
//	前端改成"区间框是唯一真源、预设由区间**反推**"之后：
//	  - 区间命中某个预设 → 请求发语义参数 window=7d / today / yesterday / 30d
//	  - 其余区间        → 请求发 window=custom&from=…&to=…
//
//	这套反推成立的前提是：**预设窗口与同区间的 custom 窗口完全等价**
//	（since / until / kind 三者全等）。实测它们确实逐条相等：
//
//	| 预设       | 预设窗口的 (since, until, kind)        | 同区间 custom 的 (since, until, kind) |
//	|------------|----------------------------------------|---------------------------------------|
//	| today      | (今天 00:00, 明天 00:00, hour)         | 同上 ✓                                 |
//	| yesterday  | (昨天 00:00, 今天 00:00, hour)         | 同上 ✓                                 |
//	| 7d         | (今天-6 00:00, 明天 00:00, day)        | 同上 ✓                                 |
//	| 30d        | (今天-29 00:00, 明天 00:00, day)       | 同上 ✓                                 |
//
//	为什么值得单独一条测试：一旦有人只改了 resolveWindow 的一个分支（比如把
//	7d 的 until 从「明天 00:00」改成「now」），**两边都不会报错** —— 后端仍然
//	合法地出数，前端仍然反推出 window=7d，但框里显示的日期与图表覆盖的区间
//	就对不上了。这种错只有断言能拦住。
func TestResolveWindow_PresetEqualsSameCustomRange(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 30, 0, 0, time.Local)

	cases := []struct {
		preset string
		from   string
		to     string
		kind   string
	}{
		{preset: "today", from: "2026-12-04", to: "2026-12-04", kind: "hour"},
		{preset: "yesterday", from: "2026-12-03", to: "2026-12-03", kind: "hour"},
		{preset: "7d", from: "2026-11-28", to: "2026-12-04", kind: "day"},
		{preset: "30d", from: "2026-11-05", to: "2026-12-04", kind: "day"},
	}

	for _, c := range cases {
		t.Run(c.preset, func(t *testing.T) {
			pw, ok := parseWindow(c.preset)
			if !ok {
				t.Fatalf("预设 %q 应被 parseWindow 接受", c.preset)
			}
			ps, pu, pk, err := resolveWindow(pw, now)
			if err != nil {
				t.Fatalf("预设窗口 %q 解析失败: %v", c.preset, err)
			}

			cw := windowSpec{label: "custom", from: c.from, to: c.to}
			cs, cu, ck, err := resolveWindow(cw, now)
			if err != nil {
				t.Fatalf("custom %s~%s 解析失败: %v", c.from, c.to, err)
			}

			if !ps.Equal(cs) {
				t.Errorf("since 应相等: 预设 %v vs custom %v", ps, cs)
			}
			if !pu.Equal(cu) {
				t.Errorf("until 应相等: 预设 %v vs custom %v", pu, cu)
			}
			if pk != ck {
				t.Errorf("kind 应相等: 预设 %q vs custom %q", pk, ck)
			}
			if pk != c.kind {
				t.Errorf("kind 应为 %q, got %q", c.kind, pk)
			}
		})
	}
}

// TestResolveWindow_CustomBoundsAreHalfOpen 钉死 custom 区间是**半开**的
// [since, until) —— until = 终点 + 1 天 00:00（终点当天整天算在内）。
//
// 这条是前端"区间含首尾两天"的对端：前端把用户选的终点当成**含端点**的
// 日历日发给后端，后端负责把它展开成整天。两边对"终点含不含"的理解必须
// 一致，否则最后一天的数据会整段丢失或重复计入。
func TestResolveWindow_CustomBoundsAreHalfOpen(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 30, 0, 0, time.Local)

	since, until, kind, err := resolveWindow(
		windowSpec{label: "custom", from: "2026-11-28", to: "2026-12-04"}, now)
	if err != nil {
		t.Fatalf("custom 解析失败: %v", err)
	}
	wantSince := time.Date(2026, 11, 28, 0, 0, 0, 0, time.Local)
	wantUntil := time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local)
	if !since.Equal(wantSince) {
		t.Errorf("since 应为 %v, got %v", wantSince, since)
	}
	if !until.Equal(wantUntil) {
		t.Errorf("until 应为终点+1 天 %v, got %v", wantUntil, until)
	}
	if kind != "day" {
		t.Errorf("跨天区间应为 day 桶, got %q", kind)
	}

	// 单日区间 → 小时桶（跨度 1 天要看小时分布）
	_, _, kind, err = resolveWindow(
		windowSpec{label: "custom", from: "2026-12-04", to: "2026-12-04"}, now)
	if err != nil {
		t.Fatalf("custom 单日解析失败: %v", err)
	}
	if kind != "hour" {
		t.Errorf("单日区间应为 hour 桶, got %q", kind)
	}
}
