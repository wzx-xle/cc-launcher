# Proposal

## Why

Web 控制台的会话列表和侧栏项目列表在 Windows 上把整条工作目录原样显示成 `.../D:\WuhuTech\...\spark_industry_master`：前端的路径省略函数只按 `/` 切段，Windows 的反斜杠路径被当成单段，省略逻辑完全失效，还会在整条路径前无条件加一个 `.../` 前缀。结果既没有缩短路径（尾部被 CSS 截掉、项目名可能看不全），又让用户误以为路径被省略过。

## What Changes

- 前端路径省略函数（`ellipsisPath` / `ellipsisPathToWidth`）同时识别 `/` 和 `\` 作为路径分隔符。
- 省略后的输出保持原路径风格：反斜杠路径用 `...\` 前缀和 `\` 拼接各段，正斜杠路径仍用 `.../` 与 `/`。
- 补齐前端单测覆盖 Windows 路径（含短路径原样返回、按字符数与按像素两条省略路径、降级路径）。

## Capabilities

### New Capabilities

无。

### Modified Capabilities

- `web-session-console`: 新增一条 UI 展示需求 —— 会话视图在侧栏和项目列里把过长的工作目录从开头省略、保留最后一段，并按原路径分隔符风格展示（含 Windows 反斜杠路径）。

## Impact

- 前端资源：`internal/web/assets/sessions.js`
- 前端单测：`internal/web/jstest/sessions.test.mjs`
- 不改动后端 API、数据格式与隐私脱敏逻辑
