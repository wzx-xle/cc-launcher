## 1. 渲染改动（有量的段至少 1px）

- [x] 1.1 `internal/web/assets/usage.js`：新增 `MIN_SEG = 1` 常量
- [x] 1.2 `renderTrend`：**去掉段间的缝**（`GAP` 常量整个删掉，各段严丝合缝、靠颜色分界）
- [x] 1.3 每段的绘制高度改成 `max(真高, MIN_SEG)`；**补齐的增量从最大段借回来**（柱高仍 = 该桶总词元的真高，轴不失准）
- [x] 1.4 改掉那句不准确的注释（"段高不失真" → 实际是失真的）；把"为什么"写清楚（大盘子压小盘子 → 输出段真高 0.34px → 细到看不见 → 读者以为那天没有输出）

## 2. 种子数据的 bug（不修就测不到）

- [x] 2.1 `cmd/dbinspect/seed.go`：type 标签改成 Claude Code 实报的 camelCase（`cacheRead` / `cacheCreation`）—— 原来写的是 `cache_read` / `cache_creation`，查询侧按 `JSON_EXTRACT(labels,'$.type') = 'cacheRead'` 精确匹配 → **那些 metric 一条都统计不到**
- [x] 2.2 注释写清"type 的取值必须与 Claude Code 实报完全一致"，并记下 2026-12-07 的实测
- [x] 2.3 核对修完后的种子形状：缓存读取占大头、输出段真高 ≈ 0.72px（= 本次要救的场景）

## 3. 测试

- [x] 3.1 `internal/web/e2e/console.test.mjs`：新增「用量趋势：有量的段至少 1px 高，且段间不留缝」—— 每根柱子的段数 == 该桶非零分项数、每段高度 ≥ 1px、相邻两段之间无缝隙
- [x] 3.2 **变异测试**（两个方向都验过）：① 去掉 1px 下限 + 缝改回固定 2px → **变红**（"第 0 桶（12-02）有一段只有 0px 高"）；② 只给高段留 2px 缝（各段仍 ≥1px）→ **变红**（"第 0 桶（12-02）的段间还有 2px 的缝"）→ 还原后变绿
- [x] 3.3 全量 e2e（`bin/verify-console-e2e.sh`，容器里跑）39/39 通过 —— 种子数据形状变了，其他用例不能因此红

## 4. 验收

- [x] 4.1 `go build ./... && go vet ./... && go test ./...` 全绿
- [x] 4.2 `gofmt -l .` 无输出
- [x] 4.3 真实数据只读验证：柱高 = 230px（= 绘图区高，说明增量借回来后轴不失准）、输出段 = 1px

## 5. 收尾

- [x] 5.1 `CHANGELOG.md` 的 `[Unreleased]` 段补记（**与代码同一个 commit**）：写清"有量的段至少 1px"+ 根因（共享单轴 + 缝吃掉段）+ 顺带修的种子 bug
- [x] 5.2 `openspec archive` 归档（用户确认后再执行）
- [x] 5.3 归档后 diff 主 spec：逐条比场景数（`web-usage-stats` 的 "the dashboard page renders the usage overview" 场景数 13 → 14），少了的就是被吞掉的，补回主 spec 与归档 delta 两处
