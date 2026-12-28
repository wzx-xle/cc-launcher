# Tasks

## 1. 先写会失败的测试（TDD 红）

- [x] 1.1 在 `internal/web/e2e/console.test.mjs` 增加用例：写入又宽又长的 `CLAUDE.md`，滚到最右下，断言高亮层与 textarea 的 `scrollTop` / `scrollLeft` 相等；断言滚动条确实占位（防用例空转）
- [x] 1.2 `before()` 的 `chromium.launch` 加 `ignoreDefaultArgs: ['--hide-scrollbars']`，让滚动条真实占位
- [x] 1.3 运行 `bin/verify-console-e2e.sh`，确认新用例因竖向滚动不同步（pre=659 vs textarea=674）失败（红），其余用例全绿

## 2. 实现滚动条占位补偿（TDD 绿）

- [x] 2.1 `internal/web/assets/editor.js` 增加 `syncGutter`：读取 `offsetWidth - clientWidth` / `offsetHeight - clientHeight`，写入 `pre` 的 `--editor-gutter-w` / `--editor-gutter-h`；在 `render()` 与 `ResizeObserver`（退回 `window.resize`）时调用
- [x] 2.2 `internal/web/assets/style.css` 的 `.editor pre.hl` 加 `padding-right: calc(14px + var(--editor-gutter-w, 0px))`、`padding-bottom: calc(12px + var(--editor-gutter-h, 0px))`
- [x] 2.3 运行 `bin/verify-console-e2e.sh` 验证 47 条用例全绿

## 3. 文档与校验

- [x] 3.1 在 `CHANGELOG.md` 的 `[Unreleased]` 段 `Fix` 分类下记录编辑器双向滚动条错位修复
- [x] 3.2 运行 `go test -tags smoke ./internal/web/...` 与 `gofmt -l .` 验证通过
- [x] 3.3 运行 `openspec validate fix-editor-scrollbar-misalignment --strict`

## Workflow follow-up

- 归档 change（`openspec archive`）后 diff 主 spec `openspec/specs/web-config-console/spec.md`，确认新增 requirement 的场景数完整、既有 requirement 未被吞掉。
- 提交与推送前先单独确认；commit message 用简体中文且不写版本号。
