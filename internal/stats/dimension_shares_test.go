package stats

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cc-launcher/internal/collector"
)

// 占比合并查询（UNION ALL）的口径等价性测试。
//
// **为什么要有这个**：web 层把"三个维度各查一次"改成"一次查完"。合并查询
// 的每一段都是手写 SQL —— 只要有一段的分组口径与原来的单独查询差一点点
// （比如 provider 段漏了 COALESCE），页面的占比分解就会与明细表对不上，
// 而这种错位在数字上不一定显眼。
//
// 这里的"参考实现"是**逐个维度单独查询**（`QueryStats` + `By<维度>`）。
// 它与合并查询共用同一段 detail SQL（`buildSessionStatsSQL`），所以两者
// 逐行相等就说明"合并"没改口径。

// sharesFixture 造一份多维度数据：3 个 provider、3 个项目、3 个模型，
// 外加一条**零词元**的 session（provider/model/cwd 都空）——
// 零词元的维度值也要出现在占比里（那是"这个维度存在但没消耗"的陈述）。
func sharesFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "telemetry.db")
	store, err := collector.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	type sess struct {
		id                 string
		prov, cwd, model   string
		in, out, cre, read int64
	}
	rows := []sess{
		{"s1", "minimax", "/home/u/alpha", "M2", 100, 10, 0, 500},
		{"s2", "minimax", "/home/u/alpha", "M2", 200, 20, 0, 1000},
		{"s3", "deepseek", "/home/u/beta", "ds-chat", 50, 5, 1, 250},
		{"s4", "deepseek", "/home/u/gamma", "ds-chat", 70, 7, 0, 350},
		{"s5", "", "", "", 0, 0, 0, 0},
	}
	for i, r := range rows {
		if err := store.WriteSession(collector.Session{
			ID: r.id, StartedAt: base.Add(time.Duration(i) * time.Minute),
			Provider: r.prov, Cwd: r.cwd, Model: r.model,
		}); err != nil {
			t.Fatal(err)
		}
		for _, tk := range []struct {
			typ string
			val float64
		}{
			{"input", float64(r.in)}, {"output", float64(r.out)},
			{"cacheCreation", float64(r.cre)}, {"cacheRead", float64(r.read)},
		} {
			if tk.val == 0 {
				continue
			}
			if err := store.WriteMetric(collector.Metric{
				SessionID: r.id, Name: "claude_code.token.usage", Value: tk.val,
				Labels: map[string]string{"type": tk.typ}, CapturedAt: base,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

// shareRow 是某个维度下的一行聚合（用于比对）。
type shareRow struct {
	name string
	t    tokensSum
}

// collectShareRows 把一个维度的聚合行转成"名字 → 词元"的集合。
func collectShareRows(rows []SessionStats, dim string) map[string]tokensSum {
	out := map[string]tokensSum{}
	for _, r := range rows {
		name := ""
		switch dim {
		case DimProject:
			name = r.Project
		case DimModel:
			name = r.Model
		case DimProvider:
			name = r.Provider
		}
		out[name] = tokensSum{r.InputTokens, r.OutputTokens, r.CacheCreate, r.CacheRead}
	}
	return out
}

// TestDimensionSharesMatchStandaloneQueries 断言合并查询 ≡ 逐个维度单独查询。
func TestDimensionSharesMatchStandaloneQueries(t *testing.T) {
	dbPath := sharesFixture(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	until := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)

	for _, dim := range []string{DimProject, DimModel, DimProvider} {
		t.Run(dim, func(t *testing.T) {
			// 参考实现：逐个维度单独查（SkipBuckets —— 占比不需要桶）
			standalone := Query{ByProject: false, Since: since, Until: until, SkipBuckets: true}
			switch dim {
			case DimProject:
				standalone.ByProject = true
			case DimModel:
				standalone.ByModel = true
			case DimProvider:
				standalone.ByProvider = true
			}
			wantRes, err := QueryStats(dbPath, standalone)
			if err != nil {
				t.Fatalf("单独查询失败: %v", err)
			}
			want := collectShareRows(wantRes.Sessions, dim)

			// 被测：一次 UNION ALL 查回来
			got, err := QueryDimensionShares(dbPath, Query{Since: since, Until: until}, []string{dim})
			if err != nil {
				t.Fatalf("合并查询失败: %v", err)
			}
			gotRows, ok := got[dim]
			if !ok {
				t.Fatalf("合并查询没有返回维度 %q", dim)
			}
			gotMap := collectShareRows(gotRows, dim)

			if len(gotMap) != len(want) {
				t.Errorf("条目数不一致: 合并查询 %d, 单独查询 %d\n合并: %v\n单独: %v",
					len(gotMap), len(want), gotMap, want)
			}
			for name, w := range want {
				g, ok := gotMap[name]
				if !ok {
					t.Errorf("维度 %q 的条目 %q 在合并查询里缺失（单独查询: %+v）", dim, name, w)
					continue
				}
				if g != w {
					t.Errorf("维度 %q 的条目 %q 词元不一致: 合并查询 %+v, 单独查询 %+v", dim, name, g, w)
				}
			}
			t.Logf("维度 %q: %v", dim, gotMap)
		})
	}
}

// TestDimensionSharesAllDimensionsAtOnce 断言一次查三个维度与分三次查结果一致。
func TestDimensionSharesAllDimensionsAtOnce(t *testing.T) {
	dbPath := sharesFixture(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	until := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)

	all, err := QueryDimensionShares(dbPath, Query{Since: since, Until: until},
		[]string{DimProject, DimModel, DimProvider})
	if err != nil {
		t.Fatalf("合并查询失败: %v", err)
	}
	for _, dim := range []string{DimProject, DimModel, DimProvider} {
		one, err := QueryDimensionShares(dbPath, Query{Since: since, Until: until}, []string{dim})
		if err != nil {
			t.Fatalf("单维度查询失败: %v", err)
		}
		a := collectShareRows(all[dim], dim)
		b := collectShareRows(one[dim], dim)
		if len(a) != len(b) {
			t.Fatalf("维度 %q: 三合一与单查条目数不一致 (%d vs %d)", dim, len(a), len(b))
		}
		for name, av := range a {
			if bv, ok := b[name]; !ok || bv != av {
				t.Errorf("维度 %q 条目 %q 不一致: 三合一 %+v, 单查 %+v", dim, name, av, bv)
			}
		}
	}
}

// TestSkipBucketsKeepsDetail 断言 SkipBuckets 只关掉桶，不动明细与总量。
func TestSkipBucketsKeepsDetail(t *testing.T) {
	dbPath := sharesFixture(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	until := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)

	with, err := QueryStats(dbPath, Query{Since: since, Until: until, BucketKind: "day"})
	if err != nil {
		t.Fatal(err)
	}
	without, err := QueryStats(dbPath, Query{Since: since, Until: until, BucketKind: "day", SkipBuckets: true})
	if err != nil {
		t.Fatal(err)
	}

	if len(without.BucketRows) != 0 || without.BucketTotals != nil {
		t.Errorf("SkipBuckets=true 时不该有桶结果: rows=%d totals=%v",
			len(without.BucketRows), without.BucketTotals)
	}
	if len(with.BucketRows) == 0 {
		t.Errorf("对照组不该没有桶（测试数据有问题）")
	}
	if len(with.Sessions) != len(without.Sessions) {
		t.Errorf("明细行数不一致: %d vs %d", len(with.Sessions), len(without.Sessions))
	}
	if !reflect.DeepEqual(with.Totals, without.Totals) {
		t.Errorf("总量不一致: %+v vs %+v", with.Totals, without.Totals)
	}
	for i := range with.Sessions {
		if !reflect.DeepEqual(with.Sessions[i], without.Sessions[i]) {
			t.Errorf("第 %d 行明细不一致:\n有桶: %+v\n无桶: %+v", i, with.Sessions[i], without.Sessions[i])
			break
		}
	}
}

// TestSkipBucketsDoesNotChangeCLIJSONShape 断言 SkipBuckets 不影响 JSON 输出形状
// （Timings 带 `json:"-"`，不进序列化 —— CLI 的 --json 输出必须逐字节不变）。
func TestSkipBucketsDoesNotChangeCLIJSONShape(t *testing.T) {
	dbPath := sharesFixture(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	res, err := QueryStats(dbPath, Query{Since: since, BucketKind: "day"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "Timings") || strings.Contains(string(b), "detail_ms") {
		t.Errorf("Result 的 JSON 里不应出现 Timings: %s", b)
	}
}
