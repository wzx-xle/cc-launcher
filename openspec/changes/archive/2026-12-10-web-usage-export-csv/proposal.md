## Why

web 控制台「会话明细」表只能**看**，不能带走。想把某段时间的用量贴进表格 / 文档 / 脚本时，只能手抄或截图 —— 而一行是四类词元（输入 / 输出 / 缓存写入 / 缓存读取）四个大数字加一个占比，手抄必错；自己查库导出又得复刻一遍窗口与筛选口径，口径一旦对不上，导出的数字就和屏幕上的对不了账。

## What Changes

- **新增 CSV 导出接口** `GET /api/stats/export?by=bucket|session`：窗口与筛选参数与 `/api/stats` **完全一致**（同一份解析代码，不另起一套口径）。
  - `by=bucket` —— 导趋势图的那批时间桶（小时桶 / 日桶），与趋势「表格视图」逐行对应。
  - `by=session` —— 导会话明细，每行一个会话。
- **「会话明细」卡右上角两个导出按钮**：按桶导出 / 按会话导出。按钮是下载链接（`<a href>`），可以直接右键复制地址、可以被脚本调用。
- **按会话导出时忽略「模型未知且用量为 0」的会话**：这些会话启动了却没消耗任何词元（model 属性是跟着 token.usage 上报的 —— 没有 token 就永远没有 model），导出去是纯噪音行。
- **导出链接钉死具体日期**（`window=custom&from=&to=`）而不是相对窗口：页面开着跨过午夜再点导出，区间会整个平移一天，**屏幕上的数字和文件里的数字对不上**；钉死日期还让同一个链接永远出同一份文件（可复现、可脚本化）。
- 非 BREAKING：`/api/stats` 的响应**逐字不变**（不新增字段）；CLI 输出不变；数据库不变。

## Capabilities

### New Capabilities
（无 —— 导出接口挂在已有的 `web-usage-stats` 能力下，不另立门户）

### Modified Capabilities
- `web-usage-stats`: 新增「用量数据的 CSV 导出」一条 requirement —— 现有 spec 约束的是 JSON 接口的响应与页面渲染，导出这条链路（接口、忽略规则、两个按钮）目前**一条约束都没有**。

## Impact

- `internal/web/server.go`：加路由；把窗口 / 筛选解析抽成 `/api/stats` 与导出共用的函数。
- `internal/web/export.go`（新）：CSV 写出（UTF-8 BOM、RFC 4180 转义、比率格式、文件名）。
- `internal/web/assets/index.html`：「会话明细」卡加 `card-head` + 两个下载链接。
- `internal/web/assets/usage.js`：`render()` 里刷新两个链接的 href（用当前生效的具体日期 + 筛选）。
- `internal/web/assets/style.css`：`a.btn` 的样式（`<a>` 默认带下划线，`<button>` 没有）。
- 测试：Go 单测（转义 / BOM / 表头 / 忽略规则 / 比率空值 / 与 `/api/stats` 逐行一致）+ e2e（点按钮 → 抓下载 → 验内容）。
- 前端资源是 `go:embed` 进二进制的 → **必须重新构建并重启 daemon 才生效**。
