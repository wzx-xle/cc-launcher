package stats

// 区间窗口（usage-custom-range-tooltip）的桶生成与上界单测。
//
// 三条底线：
//   - 显式区间 `[since, until)` 的桶骨架**不再一路长到今天**（老实现必然长到今天）
//   - 末桶由 `until-1ms` 定位（半开区间的最后一刻仍属于某个桶）
//   - `Until` 零值 = **无上界**，CLI 的 `ccl stats --day N` 逐字不变

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cc-launcher/internal/collector"
)

// dayStartMs 返回本地时区某天的 00:00（UnixMilli）。
func dayStartMs(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local).UnixMilli()
}

// TestBucketSkeletonRange_YesterdayHourly 断言「昨日」窗口出 24 个小时桶、
// 且**没有属于今天的桶**（老实现没有上界，骨架必然长到今天）。
func TestBucketSkeletonRange_YesterdayHourly(t *testing.T) {
	now := fixedNow() // 2026-09-30 17:30
	todayStart := dayStartMs(2026, 9, 30)
	yesterdayStart := dayStartMs(2026, 9, 29)

	rows := bucketSkeleton("hour", now, startOfDayMillis(now), yesterdayStart, todayStart)
	if len(rows) != 24 {
		t.Fatalf("昨日应出 24 个小时桶, got %d", len(rows))
	}
	if rows[0].label != "00:00" {
		t.Errorf("首桶 label: want %q, got %q", "00:00", rows[0].label)
	}
	if last := rows[len(rows)-1]; last.label != "23:00" {
		t.Errorf("末桶 label: want %q, got %q", "23:00", last.label)
	}
	for i, r := range rows {
		if !strings.HasPrefix(r.iso, "2026-09-29") {
			t.Errorf("row[%d] iso %q 不属于昨天（昨日窗口不得含今天的桶）", i, r.iso)
		}
		if r.isCurrent {
			t.Errorf("row[%d] (%s) 不该是 current —— 昨日窗口没有「当前小时」", i, r.label)
		}
	}
}

// TestBucketSkeletonRange_CustomDaily 断言自定义区间出**区间内**的日桶，
// 末桶是 until-1ms 所在日（to=6/30 → 末桶 6/30，而不是今天）。
func TestBucketSkeletonRange_CustomDaily(t *testing.T) {
	now := fixedNow()
	since := dayStartMs(2026, 6, 1)
	until := dayStartMs(2026, 7, 1) // to=6/30 含端点 → until = 7/1 00:00

	rows := bucketSkeleton("day", now, startOfDayMillis(now), since, until)
	if len(rows) != 30 {
		t.Fatalf("6/1~6/30 应出 30 个日桶, got %d", len(rows))
	}
	if rows[0].label != "06-01" {
		t.Errorf("首桶 label: want %q, got %q", "06-01", rows[0].label)
	}
	if last := rows[len(rows)-1]; last.label != "06-30" {
		t.Errorf("末桶 label: want %q, got %q", "06-30", last.label)
	}
	for i, r := range rows {
		if r.iso > "2026-06-30" {
			t.Errorf("row[%d] iso %q 越出区间（骨架不该长到今天）", i, r.iso)
		}
	}
}

// TestBucketSkeletonRange_SingleDayHourly 断言单日区间出小时桶（粒度由
// resolveWindow 显式指定为 hour，不再由桶数反推）。
func TestBucketSkeletonRange_SingleDayHourly(t *testing.T) {
	now := fixedNow()
	since := dayStartMs(2026, 6, 30)
	until := dayStartMs(2026, 7, 1)

	rows := bucketSkeleton("hour", now, startOfDayMillis(now), since, until)
	if len(rows) != 24 {
		t.Fatalf("单日区间应出 24 个小时桶, got %d", len(rows))
	}
	for i, r := range rows {
		if !strings.HasPrefix(r.iso, "2026-06-30") {
			t.Errorf("row[%d] iso %q 不属于 6/30", i, r.iso)
		}
	}
}

// TestBucketSkeletonRange_TodayEndsAtCurrentHour 断言「今日」窗口（until = 当天
// 24:00）的末桶是 23:00、且含 now 的那个桶标 isCurrent + "*"。
func TestBucketSkeletonRange_TodayEndsAtCurrentHour(t *testing.T) {
	now := fixedNow() // 17:30
	since := dayStartMs(2026, 9, 30)
	until := dayStartMs(2026, 10, 1)

	rows := bucketSkeleton("hour", now, startOfDayMillis(now), since, until)
	if len(rows) != 24 {
		t.Fatalf("今日应出 24 个小时桶, got %d", len(rows))
	}
	if last := rows[len(rows)-1]; last.label != "23:00" {
		t.Errorf("末桶 label: want %q, got %q", "23:00", last.label)
	}
	var current int
	for _, r := range rows {
		if r.isCurrent {
			current++
			if r.label != "17:00*" {
				t.Errorf("current 桶 label: want %q, got %q", "17:00*", r.label)
			}
		}
	}
	if current != 1 {
		t.Errorf("应恰好 1 个 current 桶, got %d", current)
	}
}

// TestQueryBucketSummaryRange_ExcludesOutside 断言上界真的进了 SQL：
// 区间内外的活动都有时，只有区间内的落进桶里。
func TestQueryBucketSummaryRange_ExcludesOutside(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	now := fixedNow()

	store, err := collector.OpenStore(dbPath, collector.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteSession(collector.Session{
		ID: "x", StartedAt: time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local),
		Provider: "anthropic", Cwd: "/tmp", Model: "claude-opus",
	}); err != nil {
		t.Fatal(err)
	}
	// 区间内 6/15、区间外 7/05 各一条 input metric
	for _, m := range []collector.Metric{
		{SessionID: "x", Name: "claude_code.token.usage", Value: 100,
			Labels:     map[string]string{"type": "input"},
			CapturedAt: time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)},
		{SessionID: "x", Name: "claude_code.token.usage", Value: 900,
			Labels:     map[string]string{"type": "input"},
			CapturedAt: time.Date(2026, 7, 5, 12, 0, 0, 0, time.Local)},
	} {
		if err := store.WriteMetric(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	since := dayStartMs(2026, 6, 1)
	until := dayStartMs(2026, 7, 1)
	rows, err := queryBucketSummaryAt(dbPath, "day", since, until, now, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 30 {
		t.Fatalf("want 30 daily rows, got %d", len(rows))
	}
	var sum int64
	for _, r := range rows {
		sum += r.InputTokens
		if r.BucketISO > "2026-06-30" {
			t.Errorf("桶 %q 越出区间", r.BucketISO)
		}
	}
	if sum != 100 {
		t.Errorf("区间外（7/05）的 900 不该计入: 桶词元合计 want 100, got %d", sum)
	}
}

// TestQueryStats_UntilZero_HasNoUpperBound 覆盖"Until 零值 = 无上界（CLI 路径
// 逐字不变）"：一条 captured_at 在**未来**的 metric，CLI 路径（Buckets=1、
// Until 零值）照样计入 totals；显式给 Until=now 时被上界排除。
//
// 这条是"别把零值悄悄解释成 now"的回归网 —— 一旦有人把零值当成 now，
// CLI 的数字就会变，而这种变化不会有任何编译错误。
func TestQueryStats_UntilZero_HasNoUpperBound(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	now := fixedNow()

	store, err := collector.OpenStore(dbPath, collector.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteSession(collector.Session{
		ID: "future", StartedAt: now,
		Provider: "anthropic", Cwd: "/tmp", Model: "claude-opus",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteMetric(collector.Metric{
		SessionID: "future", Name: "claude_code.token.usage", Value: 500,
		Labels: map[string]string{"type": "input"},
		// 时钟漂移 / 未来时间戳：captured_at 晚于 now 两小时
		CapturedAt: now.Add(2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	// CLI 路径：Buckets=1，Since/Until 都是零值 → 无上界 → 未来那条计入
	days := 1
	cli, err := QueryStats(dbPath, Query{Buckets: &days, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if cli.Totals.InputTokens != 500 {
		t.Errorf("CLI 路径（无上界）应计入未来时间戳的 metric: want 500, got %d", cli.Totals.InputTokens)
	}

	// 显式区间：Since = 今天 00:00，Until = now → 上界排除未来那条
	rng, err := QueryStats(dbPath, Query{
		Since:      time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local),
		Until:      now,
		BucketKind: "hour",
		Clock:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if rng.Totals.InputTokens != 0 {
		t.Errorf("显式 Until=now 应排除未来时间戳的 metric: want 0, got %d", rng.Totals.InputTokens)
	}
}

// TestQueryStats_ExplicitRange_BucketsCoverInterval 断言显式区间下 detail 与桶
// 共用同一窗口：桶数 = 区间天数，totals 不含区间外数据。
func TestQueryStats_ExplicitRange_BucketsCoverInterval(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	now := fixedNow()

	store, err := collector.OpenStore(dbPath, collector.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteSession(collector.Session{
		ID: "x", StartedAt: time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local),
		Provider: "anthropic", Cwd: "/tmp", Model: "claude-opus",
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []collector.Metric{
		{SessionID: "x", Name: "claude_code.token.usage", Value: 100,
			Labels:     map[string]string{"type": "input"},
			CapturedAt: time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)},
		{SessionID: "x", Name: "claude_code.token.usage", Value: 900,
			Labels:     map[string]string{"type": "input"},
			CapturedAt: time.Date(2026, 7, 5, 12, 0, 0, 0, time.Local)},
	} {
		if err := store.WriteMetric(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	res, err := QueryStats(dbPath, Query{
		Since:      time.Date(2026, 6, 1, 0, 0, 0, 0, time.Local),
		Until:      time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local),
		BucketKind: "day",
		Clock:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.BucketRows) != 30 {
		t.Fatalf("want 30 daily buckets, got %d", len(res.BucketRows))
	}
	if res.Totals.InputTokens != 100 {
		t.Errorf("totals 不该含区间外数据: want 100, got %d", res.Totals.InputTokens)
	}
	if len(res.Sessions) != 1 {
		t.Errorf("区间内 1 条 session, got %d", len(res.Sessions))
	}
}
