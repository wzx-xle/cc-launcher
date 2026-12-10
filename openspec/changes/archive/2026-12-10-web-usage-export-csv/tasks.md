## 1. 后端：窗口解析共用 + CSV 导出接口

- [x] 1.1 把 `handleAPIStats` 里的窗口 / 筛选解析抽成共用函数（`window`/`from`/`to`/`project`/`provider` → `stats.Query` + `windowSpec`），`/api/stats` 与导出接口都调它 —— 口径只有一份是「导出 == 屏幕」的地基（design D2）
- [x] 1.2 新增 `internal/web/export.go`：CSV 写出（UTF-8 BOM、RFC 4180 转义：含 `,` / `"` / 换行则加引号、引号翻倍）、桶行与会话行 → 列的映射、缓存占比（数值 6 位小数；总量为 0 时留空）、文件名（`ccl-usage-{buckets|sessions}-{YYYYMMDD}-{YYYYMMDD}.csv`）
- [x] 1.3 新增 handler `handleAPIStatsExport`：`by` 只认 `bucket` / `session`（缺失或非法 → 400 并说明接受哪两个）；响应头 `Content-Type: text/csv; charset=utf-8` + `Content-Disposition`
- [x] 1.4 `by=bucket` 只跑桶聚合（`stats.QueryBucketSummaryRange` + `toAPIBuckets`，与 `/api/stats` 同一对函数），**不过滤零桶**
- [x] 1.5 `by=session` 跑明细（`stats.QueryStats` + `SkipBuckets=true`），**忽略原始 model 为空且四类词元全为 0 的会话**（判原始值，不是展示用的「未知」—— design D4/D5）
- [x] 1.6 挂路由 `GET /api/stats/export`（走 `s.protect(..., true)`，未鉴权 → 401 JSON）

## 2. 前端：两个导出按钮

- [x] 2.1 `assets/index.html`：「会话明细」卡加 `card-head`，右侧两个 `<a class="btn ghost">`（按桶导出 / 按会话导出），**初始不带 href**（没有数据时点不动）
- [x] 2.2 `assets/usage.js`：新增 `buildExportQuery()` —— 发 `window=custom` + 当前生效的**具体日期** `from`/`to` + 当前筛选（钉死日期，跨午夜不漂移、链接可复现 —— design D3）；在 `render()` 里给两个链接设 href（保证链接对应屏幕上这一屏 —— design D11）；对应视图无数据时按钮置灰
- [x] 2.3 `assets/style.css`：补 `a.btn` 规则（`<a>` 默认带下划线，`<button>` 没有；并用 inline-flex 对齐行内按钮）

## 3. 测试

- [x] 3.1 Go 单测（`internal/web/export_test.go`）：UTF-8 BOM、中文表头、含逗号 / 引号 / 换行的字段被正确转义、缓存占比是数值且总量为 0 时留空、文件名带区间、`by` 非法 → 400、未鉴权 → 401
- [x] 3.2 一致性单测：**导出的桶与 `/api/stats` 的 `buckets` 逐行相等**、**导出的会话与 `/api/stats` 的 `sessions`（过滤后）逐行相等** —— 这是「导出 == 屏幕」的自动化保证
- [x] 3.3 忽略规则单测：空 model + 0 词元 → 丢；空 model + 有词元 → 留；有名字的 model + 0 词元 → 留；model 名字真叫「未知」→ **不被误丢**
- [x] 3.4 e2e（`internal/web/e2e/console.test.mjs`）：点两个导出按钮 → 抓到下载 → 验文件有 BOM + 中文表头 + 至少一行数据；全程无 console error / 无失败请求
- [x] 3.5 `go build ./...` + `go test -tags smoke ./internal/web/ -count=1` 通过 —— **必须带 `-tags smoke`**（不带会静默跳过 smoke 那一支，「全绿」是假象）

## 4. 收尾

- [x] 4.1 `CHANGELOG.md` 的 `[Unreleased]` 段记入本次改动
- [x] 4.2 重新构建二进制并重启 daemon（前端资源是 `go:embed` 的，不重建看不到按钮），在浏览器里确认两个按钮都能下到文件
- [x] 4.3 `openspec archive` 归档，归档后核对主 spec 的场景数（ADDED 是追加不会吞旧场景，但**要核一遍**）
