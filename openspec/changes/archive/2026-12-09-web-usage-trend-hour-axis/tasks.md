## 1. 前端改动（internal/web/assets/usage.js）

- [x] 1.1 `renderTrend` 的 x 轴刻度改为：小时桶（label 形如 `HH:00` / `HH:00*`）**逐小时全量刻度**，日桶维持原抽稀步长
- [x] 1.2 新增 `hourTick(label)`：去掉 `:00`、保留当前小时的 `*`（`17:00*` → `17*`）
- [x] 1.3 窄屏保护：每桶可用宽度 < 20px 时小时轴退回 `step = 2`（避免相邻标签压字）

## 2. 验证

- [x] 2.1 `go build ./...` + `go test ./internal/web/ -count=1` 通过
- [x] 2.2 `bin/verify-console-e2e.sh`（容器内 Playwright）43/43 通过 —— 该测试断言的是**左右轴**的刻度数（`text-anchor` 为 `end` / `start`），x 轴刻度用 `middle`，不受影响
- [x] 2.3 重新构建二进制并重启 daemon（前端资源是 `go:embed` 的，不重建看不到变化），在浏览器里确认今日 / 昨日窗口的 x 轴是 24 个 `00`…`23` 刻度、7d/30d 仍是抽稀
- [x] 2.4 `CHANGELOG.md` 的 `[Unreleased]` 段记入本次改动

## 3. 收尾

- [x] 3.1 `openspec archive` 归档，归档后核对主 spec 的场景数（ADDED 是追加，不会吞旧场景，但**要核一遍**）
