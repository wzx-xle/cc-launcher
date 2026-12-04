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

/* ---- 夏令时：小时骨架必须按**日历小时**推进 ---- */

// dstLoc 拿一个真的有夏令时的时区（本机无 tzdata 时跳过）。
func dstLoc(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("本机无 tzdata，跳过夏令时场景: %v", err)
	}
	return loc
}

// TestBucketSkeletonRange_HourDST_FallBack 断言**回拨日**（01:00 出现两次）
// 仍出 24 个 key 唯一的桶。
//
// 回归背景：小时骨架最初用 `Add(time.Hour)`（绝对时长）推进，回拨日会依次产出
// 两个 "01:00" → 趋势图两根同名柱、数值重复一遍（SQL 侧 `strftime('%H:00')`
// 本来就把两个 1 点合并成一个 key）。legacy 分支的 key 由索引生成，天然唯一。
func TestBucketSkeletonRange_HourDST_FallBack(t *testing.T) {
	loc := dstLoc(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, loc)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, loc).UnixMilli()
	until := time.Date(2026, 11, 2, 0, 0, 0, 0, loc).UnixMilli()

	rows := bucketSkeletonRange("hour", now, since, until)
	if len(rows) != 24 {
		t.Fatalf("回拨日应出 24 个小时桶, got %d", len(rows))
	}
	seen := map[string]int{}
	for _, r := range rows {
		seen[r.key]++
	}
	if seen["01:00"] != 1 {
		t.Errorf("回拨日的 01:00 只能出现一次（SQL 把两个 1 点合并成一个 key）, got %d 次", seen["01:00"])
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("桶 key %q 重复 %d 次", k, n)
		}
	}
	if last := rows[len(rows)-1]; last.key != "23:00" {
		t.Errorf("末桶: want 23:00, got %q", last.key)
	}
}

// TestBucketSkeletonRange_HourDST_SpringForward 断言**前拨日**（02:00 不存在）
// 仍出满 24 个槽，且 key 唯一。
//
// 回归背景：绝对时长推进会跳过 02:00（只剩 23 个桶），而 web 的
// `padHourlyBuckets` 见 len < 24 就按 first.BucketISO + i 小时补齐，补出来的
// 第 24 个桶是 "23:00" —— 与已有末桶撞名。改按日历小时推进后骨架自己就是 24 个。
func TestBucketSkeletonRange_HourDST_SpringForward(t *testing.T) {
	loc := dstLoc(t)
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, loc)
	since := time.Date(2026, 3, 8, 0, 0, 0, 0, loc).UnixMilli()
	until := time.Date(2026, 3, 9, 0, 0, 0, 0, loc).UnixMilli()

	rows := bucketSkeletonRange("hour", now, since, until)
	if len(rows) != 24 {
		t.Fatalf("前拨日应出 24 个小时槽（含不存在的 02:00 幽灵槽）, got %d", len(rows))
	}
	seen := map[string]int{}
	for _, r := range rows {
		seen[r.key]++
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("桶 key %q 重复 %d 次（前拨日归一化会把 02:00 撞成 01:00）", k, n)
		}
	}
	if seen["02:00"] != 1 {
		t.Errorf("前拨日仍应有 02:00 这个幽灵槽（恒为 0）, got %d 次", seen["02:00"])
	}
	// key / iso 必须是**日历字段**拼的，不能是 time.Date 归一化后的值
	if rows[2].key != "02:00" || rows[2].iso != "2026-03-08T02:00" {
		t.Errorf("第 3 个槽应是 02:00（不能被归一化成 01:00）, got key=%q iso=%q", rows[2].key, rows[2].iso)
	}
}

// TestBucketSkeletonRange_HourMultiDay_Nil 断言跨天的小时区间不生成骨架
// （key 只有钟点，跨天会互相覆盖）。
func TestBucketSkeletonRange_HourMultiDay_Nil(t *testing.T) {
	now := fixedNow()
	since := dayStartMs(2026, 9, 29)
	until := dayStartMs(2026, 10, 1)

	if rows := bucketSkeletonRange("hour", now, since, until); rows != nil {
		t.Errorf("跨天的小时区间不该生成骨架, got %d 个桶", len(rows))
	}
}

// TestQueryBucketSummary_HourMultiDay_Errors 断言跨天 + hour 在**导出层**就报错，
// 而不是静默产出 48 个桶 / 24 个唯一 key 的错数据。
func TestQueryBucketSummary_HourMultiDay_Errors(t *testing.T) {
	dbPath := setupBucketTestDB(t)
	since := dayStartMs(2026, 9, 29)
	until := dayStartMs(2026, 10, 1)

	_, err := queryBucketSummaryAt(dbPath, "hour", since, until, fixedNow(), Filter{})
	if err == nil {
		t.Fatal("跨天 + hour 应报错")
	}
	if !strings.Contains(err.Error(), "跨天") {
		t.Errorf("错误信息应点明跨天不支持: %v", err)
	}
	// 同样的区间用 day 是合法的
	if _, err := queryBucketSummaryAt(dbPath, "day", since, until, fixedNow(), Filter{}); err != nil {
		t.Errorf("跨天 + day 应合法, got %v", err)
	}
	// legacy（untilMs = 0）不受影响：CLI 的 --day 1 路径
	if _, err := queryBucketSummaryAt(dbPath, "hour", fixedTodayStartMs(), 0, fixedNow(), Filter{}); err != nil {
		t.Errorf("legacy 路径（untilMs=0）不该被这条校验拦下, got %v", err)
	}
}
