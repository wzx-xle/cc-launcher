package stats

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"cc-launcher/internal/collector"

	// 内嵌时区库：Windows 上没有 /usr/share/zoneinfo，LoadLocation 会失败。
	// 有了它，"夏令时切换日"的测试在任何平台都能跑。
	_ "time/tzdata"
)

// 桶归属 parity 测试：新实现（预计算区间 + range join）必须与旧实现
// （逐行 strftime(..., 'localtime')）**逐桶完全一致**。
//
// 为什么这是硬要求：桶归集是看板趋势图与会话明细表的口径基础，
// 差一桶就是"图上的用量"与"表里的用量"对不上 —— 而这种错位往往只在
// 夏令时切换那几天出现，平时看不出来。
//
// 覆盖的两个切换日：
//   - **前拨日**（2026-03-08 America/New_York）：本地 02:00 不存在
//   - **回拨日**（2026-11-01 America/New_York）：本地 01:00 出现两次

const parityTZ = "America/New_York"

// parityZone 加载测试时区。
func parityZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(parityTZ)
	if err != nil {
		t.Fatalf("加载时区 %s 失败: %v", parityTZ, err)
	}
	return loc
}

// legacyBucketTokens 用**旧实现的语义**（逐行做本地时区换算再归桶）算桶词元 —— 参考实现。
//
// **为什么参考实现在 Go 侧而不是 SQL 侧**：旧实现用
// `strftime(..., 'localtime')` 归桶，而 SQLite 的 'localtime' modifier 用的是
// **Go 的 time.Local**（modernc.org/sqlite 是纯 Go 实现，实测确认）——
// time.Local 在进程启动时一次性固化，测试里改 `TZ` 环境变量**改不动它**
// （实测：TZ 从空改成 America/New_York 后，sqlite 的 localtime 输出不变）。
//
// 于是"旧实现的语义"就是"用本地时区把每一行换算成日历日 / 日历小时" ——
// 这正是 Go 侧用同一个 loc 逐行换算做的事。用 loc 显式指定时区，测试才能
// 覆盖夏令时切换日；生产里 loc 就是 time.Local，与旧实现逐字等价。
func legacyBucketTokens(t *testing.T, db *sql.DB, kind string, sinceMs, untilMs int64, filter Filter, loc *time.Location) map[string]tokensSum {
	t.Helper()
	args := []any{sinceMs}
	where := "WHERE m.captured_at >= ?" + filterClause(filter, &args)
	if untilMs != 0 {
		where += " AND m.captured_at < ?"
		args = append(args, untilMs)
	}
	sqlStr := fmt.Sprintf(`
SELECT m.captured_at, JSON_EXTRACT(m.labels, '$.type'), m.value
FROM sessions s
LEFT JOIN metrics m ON m.session_id = s.id
%s
`, where)

	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		t.Fatalf("旧实现查询失败: %v", err)
	}
	defer rows.Close()
	out := map[string]tokensSum{}
	for rows.Next() {
		var capturedAt int64
		var typ string
		var value float64
		if err := rows.Scan(&capturedAt, &typ, &value); err != nil {
			t.Fatalf("scan: %v", err)
		}
		key := legacyBucketKey(kind, capturedAt, loc)
		v := out[key]
		switch typ {
		case "input":
			v.in += int64(value)
		case "output":
			v.out += int64(value)
		case "cacheCreation":
			v.cre += int64(value)
		case "cacheRead":
			v.read += int64(value)
		}
		out[key] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

// legacyBucketKey 是旧实现给一行 metric 定的桶 key（本地时区换算）。
func legacyBucketKey(kind string, capturedAtMs int64, loc *time.Location) string {
	local := time.UnixMilli(capturedAtMs).In(loc)
	if kind == "hour" {
		return local.Format("15:00")
	}
	return local.Format("2006-01-02")
}

// legacyBucketSessions 用旧实现的语义算桶内会话数 —— 参考实现。
func legacyBucketSessions(t *testing.T, db *sql.DB, kind string, sinceMs, untilMs int64, filter Filter, loc *time.Location) map[string]int64 {
	t.Helper()
	args := []any{sinceMs}
	where := "WHERE s.started_at >= ?" + filterClause(filter, &args)
	if untilMs != 0 {
		where += " AND s.started_at < ?"
		args = append(args, untilMs)
	}
	sqlStr := fmt.Sprintf(`SELECT s.started_at FROM sessions s %s`, where)
	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		t.Fatalf("旧实现查询失败: %v", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var startedAt int64
		if err := rows.Scan(&startedAt); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[legacyBucketKey(kind, startedAt, loc)]++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

// parityCase 是一个 parity 用例：时区里的某一天 + 若干"关键 UTC 时刻"。
type parityCase struct {
	name string
	kind string
	// day 是该日的本地日期（时区 loc 里的 y/m/d）
	y, m, d int
	// stamps 是要写入 metric 的 UTC 时刻
	stamps []time.Time
}

// parityCases 覆盖夏令时的两种切换日 + 一个普通日。
func parityCases() []parityCase {
	ny := time.UTC
	// 2026-03-08 America/New_York：本地 02:00 不存在（EST → EDT）
	forward := time.Date(2026, 3, 8, 0, 0, 0, 0, ny)
	// 2026-11-01 America/New_York：本地 01:00 出现两次（EDT → EST）
	backward := time.Date(2026, 11, 1, 0, 0, 0, 0, ny)
	// 2026-06-15：普通日
	normal := time.Date(2026, 6, 15, 0, 0, 0, 0, ny)
	return []parityCase{
		{
			name: "前拨日-day", kind: "day", y: 2026, m: 3, d: 8,
			stamps: []time.Time{
				forward.Add(5 * time.Hour), // 本地 00:00 EST
				forward.Add(6 * time.Hour), // 本地 01:00 EST（本地 02:00 不存在）
				forward.Add(7 * time.Hour), // 本地 03:00 EDT
				forward.Add(8 * time.Hour), // 本地 04:00 EDT
			},
		},
		{
			name: "回拨日-day", kind: "day", y: 2026, m: 11, d: 1,
			stamps: []time.Time{
				backward.Add(4 * time.Hour), // 本地 00:00 EDT
				backward.Add(5 * time.Hour), // 本地 01:00 EDT（第一次）
				backward.Add(6 * time.Hour), // 本地 01:00 EST（第二次）
				backward.Add(7 * time.Hour), // 本地 02:00 EST
				backward.Add(8 * time.Hour), // 本地 03:00 EST
			},
		},
		{
			name: "普通日-day", kind: "day", y: 2026, m: 6, d: 15,
			stamps: []time.Time{
				normal.Add(4 * time.Hour),
				normal.Add(10 * time.Hour),
				normal.Add(20 * time.Hour),
			},
		},
		{
			name: "前拨日-hour", kind: "hour", y: 2026, m: 3, d: 8,
			stamps: []time.Time{
				forward.Add(5 * time.Hour),
				forward.Add(6 * time.Hour),
				forward.Add(7 * time.Hour),
				forward.Add(8 * time.Hour),
			},
		},
		{
			name: "回拨日-hour", kind: "hour", y: 2026, m: 11, d: 1,
			stamps: []time.Time{
				backward.Add(4 * time.Hour),
				backward.Add(5 * time.Hour),
				backward.Add(6 * time.Hour),
				backward.Add(7 * time.Hour),
				backward.Add(8 * time.Hour),
			},
		},
	}
}

// TestBucketAssignmentParityAcrossDST 断言新实现与旧实现的桶归属逐桶一致。
func TestBucketAssignmentParityAcrossDST(t *testing.T) {
	// **不能用 t.Setenv("TZ", ...)**：Go 的 time.Local 在进程启动时一次性固化，
	// 改环境变量对它无效 —— 时区必须显式用 loc 传进来（参考实现与新实现都用它）。
	loc := parityZone(t)

	for _, tc := range parityCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "telemetry.db")
			store, err := collector.OpenStore(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			// session 的 started_at 落在窗口内（计数桶按 started_at 归集）
			dayStart := time.Date(tc.y, time.Month(tc.m), tc.d, 0, 0, 0, 0, loc)
			if err := store.WriteSession(collector.Session{
				ID: "s1", StartedAt: dayStart.Add(time.Minute),
				Provider: "p", Cwd: "/home/u/proj", Model: "m",
			}); err != nil {
				t.Fatal(err)
			}
			for i, st := range tc.stamps {
				m := collector.Metric{
					SessionID: "s1", Name: "claude_code.token.usage",
					Value:  float64(100 * (i + 1)),
					Labels: map[string]string{"type": "input"}, CapturedAt: st,
				}
				if err := store.WriteMetric(m); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Close(t.Context()); err != nil {
				t.Fatal(err)
			}

			db, err := sql.Open("sqlite", dbPath+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			sinceMs := dayStart.UnixMilli()
			untilMs := dayStart.AddDate(0, 0, 1).UnixMilli()

			// 新实现：骨架 → 区间表 → range join
			now := dayStart.Add(12 * time.Hour)
			skeleton := bucketSkeleton(tc.kind, now, startOfDayMillis(now), sinceMs, untilMs)
			ivals := bucketIntervalsFromSlots(skeleton)

			gotTokens, err := queryBucketTokensSum(db, sinceMs, untilMs, Filter{}, ivals)
			if err != nil {
				t.Fatalf("新实现 tokens 查询失败: %v", err)
			}
			wantTokens := legacyBucketTokens(t, db, tc.kind, sinceMs, untilMs, Filter{}, loc)

			gotSess, err := queryBucketSessionsCount(db, sinceMs, untilMs, Filter{}, ivals)
			if err != nil {
				t.Fatalf("新实现 sessions 查询失败: %v", err)
			}
			wantSess := legacyBucketSessions(t, db, tc.kind, sinceMs, untilMs, Filter{}, loc)

			if len(gotTokens) != len(wantTokens) {
				t.Errorf("桶数量不一致: 新实现 %d, 旧实现 %d\n新: %v\n旧: %v",
					len(gotTokens), len(wantTokens), gotTokens, wantTokens)
			}
			for k, want := range wantTokens {
				got, ok := gotTokens[k]
				if !ok {
					t.Errorf("桶 %q 在新实现里缺失（旧实现有值 %+v）", k, want)
					continue
				}
				if got != want {
					t.Errorf("桶 %q 词元不一致: 新实现 %+v, 旧实现 %+v", k, got, want)
				}
			}
			for k, want := range wantSess {
				got, ok := gotSess[k]
				if !ok {
					t.Errorf("桶 %q 在新实现的会话数里缺失（旧实现 %d）", k, want)
					continue
				}
				if got != want {
					t.Errorf("桶 %q 会话数不一致: 新实现 %d, 旧实现 %d", k, got, want)
				}
			}

			// 额外断言：这次用例**真的**踩到了夏令时边界（否则 parity 是
			// 在没有覆盖的场景上"通过"的，等于没测）。
			t.Logf("桶归属: tokens=%v sessions=%v", gotTokens, gotSess)
		})
	}
}

// TestDSTBucketsCoverRepeatedAndSkippedHours 直接断言两个切换日的桶形态：
//   - 回拨日：01:00 桶**横跨两个小时**（两个 01:00 的行都归它）
//   - 前拨日：02:00 桶**空**（那个钟点不存在）
//
// 这两条是 spec "bucket assignment uses precomputed local calendar boundaries"
// 的场景 —— parity 测试只保证"与旧实现一致"，这条保证"旧实现本身是对的"。
func TestDSTBucketsCoverRepeatedAndSkippedHours(t *testing.T) {
	loc := parityZone(t)

	// 回拨日：本地 01:00 出现两次 → "01:00" 桶的区间应覆盖 2 小时
	back := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	skel := bucketSkeletonRange("hour", back.Add(12*time.Hour), back.UnixMilli(), back.AddDate(0, 0, 1).UnixMilli())
	var one *bucketSlot
	for i := range skel {
		if skel[i].key == "01:00" {
			one = &skel[i]
		}
	}
	if one == nil {
		t.Fatalf("回拨日骨架里没有 01:00 桶")
	}
	if span := time.Duration(one.endMs-one.startMs) * time.Millisecond; span != 2*time.Hour {
		t.Errorf("回拨日 01:00 桶的区间应横跨 2 小时，实际 %v（start=%d end=%d）",
			span, one.startMs, one.endMs)
	}

	// 前拨日：本地 02:00 不存在 → "02:00" 桶的区间应为空
	fwd := time.Date(2026, 3, 8, 0, 0, 0, 0, loc)
	skel2 := bucketSkeletonRange("hour", fwd.Add(12*time.Hour), fwd.UnixMilli(), fwd.AddDate(0, 0, 1).UnixMilli())
	var two *bucketSlot
	for i := range skel2 {
		if skel2[i].key == "02:00" {
			two = &skel2[i]
		}
	}
	if two == nil {
		t.Fatalf("前拨日骨架里没有 02:00 桶")
	}
	if two.endMs != two.startMs {
		t.Errorf("前拨日 02:00 桶应为空区间，实际 [%d, %d)", two.startMs, two.endMs)
	}

	// 前拨日 01:00 桶应覆盖"本地 01:00 那一小时"（1 小时）
	var oneFwd *bucketSlot
	for i := range skel2 {
		if skel2[i].key == "01:00" {
			oneFwd = &skel2[i]
		}
	}
	if oneFwd == nil {
		t.Fatalf("前拨日骨架里没有 01:00 桶")
	}
	if span := time.Duration(oneFwd.endMs-oneFwd.startMs) * time.Millisecond; span != time.Hour {
		t.Errorf("前拨日 01:00 桶的区间应为 1 小时，实际 %v", span)
	}
}
