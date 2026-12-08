package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"cc-launcher/internal/collector"
)

// seedTelemetry 往 telemetry.db 里灌一批**合成**的 sessions + metrics。
//
// 干什么：
//
//	给 e2e（浏览器端）测试准备**有用量**的数据 —— 容器里只挂了 Claude Code
//	的会话记录，没有遥测，趋势图是空的，"悬停柱子出全部明细"这种 DOM 事件链
//	根本无从验证（Go 侧单测验不到 DOM）。
//
// 用法：
//
//	dbinspect seed [--db <路径>] [--days 7]
//
// 不做什么：
//   - 不碰用户真实数据：默认路径仍是 ~/.cc-launcher/telemetry.db，但这个
//     子命令只**新增**带 "seed-" 前缀的 session id，不删不改已有行。
//   - 不进 ccl 的用户功能面：dbinspect 是独立的排查工具，不是 `ccl` 子命令。
func seedTelemetry(dbPath string, days int) {
	store, err := collector.OpenStore(dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(1)
	}
	defer store.Close(context.Background())

	now := time.Now()
	// 三个项目 × 两个 provider × 若干天 —— 覆盖"多网卡多项目多提供商"的形状，
	// 顺便给"精确匹配"留可分辨的取值（cc-launcher / community-management /
	// system-manage，provider minimax / minimax-m3 / anthropic）。
	projects := []string{
		"/home/test/code/cc-launcher",
		"/home/test/code/community-management",
		"/home/test/code/system-manage",
	}
	providers := []string{"minimax", "minimax-m3", "anthropic"}
	models := []string{"MiniMax-M3", "MiniMax-M3.1-Flash", "claude-opus-5-5"}

	written := 0
	for d := 0; d < days; d++ {
		day := now.AddDate(0, 0, -d)
		for pi, proj := range projects {
			// 每天只给一部分项目造用量（否则图上每根柱都一样，看不出差异）
			if (d+pi)%3 == 2 {
				continue
			}
			prov := providers[(d+pi)%len(providers)]
			model := models[(d+pi)%len(models)]
			sid := fmt.Sprintf("seed-%02d-%d", d, pi)

			sess := collector.Session{
				ID:        sid,
				StartedAt: day.Add(-2 * time.Hour),
				Provider:  prov,
				Cwd:       proj,
				Model:     model,
			}
			if err := store.WriteSession(sess); err != nil {
				fmt.Fprintln(os.Stderr, "write session:", err)
				os.Exit(1)
			}

			// 一根柱子里四种 token 分量都出现（缓存读取占大头 —— 与真实数据同形，
			// 这样"输入段被压成细缝"的场景才测得到）
			ms := []struct {
				name  string
				typ   string
				value float64
			}{
				{"claude_code.token.usage", "input", 1200 + float64(pi*100)},
				{"claude_code.token.usage", "output", 300 + float64(pi*10)},
				{"claude_code.token.usage", "cacheCreation", 0},
				{"claude_code.token.usage", "cacheRead", 90000 + float64(d*1000)},
			}
			// **type 的取值必须与 Claude Code 实际上报的完全一致**（camelCase 的
			// cacheRead / cacheCreation）—— 查询侧是按 JSON_EXTRACT(labels,
			// '$.type') = 'cacheRead' 精确匹配的（internal/stats/query.go）。
			// 写成 snake_case 的 cache_read 时那些 metric **一条都统计不到**：
			// 缓存读取整项从看板上消失，趋势图也不再是"缓存占大头"的真实形状。
			// 2026-12-07 实测：种子原本写的是 cache_read / cache_creation。
			for _, m := range ms {
				if m.value <= 0 {
					continue
				}
				metric := collector.Metric{
					SessionID:  sid,
					Name:       m.name,
					Value:      m.value,
					Labels:     map[string]string{"type": m.typ},
					CapturedAt: day.Add(-time.Hour),
				}
				if err := store.WriteMetric(metric); err != nil {
					fmt.Fprintln(os.Stderr, "write metric:", err)
					os.Exit(1)
				}
				written++
			}
			cost := collector.Metric{
				SessionID:  sid,
				Name:       "claude_code.cost.usage",
				Value:      0.25 + float64(pi)/10,
				Labels:     map[string]string{},
				CapturedAt: day.Add(-time.Hour),
			}
			if err := store.WriteMetric(cost); err != nil {
				fmt.Fprintln(os.Stderr, "write cost:", err)
				os.Exit(1)
			}
			written++
		}
	}
	fmt.Printf("seeded %d metrics into %s（%d 天 × %d 项目）\n", written, dbPath, days, len(projects))
}
