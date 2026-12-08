## Context

页头结构（`internal/web/assets/index.html`）：

```html
<header class="topbar">
  <h1>ccl 控制台</h1>
  <nav class="nav" id="nav">…四个视图按钮…</nav>
  <span style="flex:1"></span>          <!-- 撑开，把后面的推到右边 -->
  <button class="btn ghost" id="theme-toggle">◐ 主题</button>
</header>
```

版本号的来源已经有了：`main.Version`（`cmd/cc-launcher/version.go`），由 build.sh / release workflow 用 `-X main.Version=$(git describe --tags)` 注入，取值形如：

- release 构建 → `v0.28.3`
- 领先于 tag → `v0.28.3-6-g2f479e9`
- 脏工作区 → `v0.28.3-6-g2f479e9-dirty`
- 没注入（`go build` 直接编译）→ `dev`

## Decisions

### Decision 1：版本号由 cmd 层传进 web 包，不让 web 包自己找

`internal/web` 是被 `cmd/cc-launcher` 依赖的（方向单向：cmd → web）。web 包不能 import cmd 包（那是 main 包），也不该自己去跑 `git describe`（安装后的二进制不在仓库里）。

所以走既有的 `web.Options` 通道：`cmd/cc-launcher/serve.go` 把 `main.Version` 传进来。

**传的是 daemon 那个二进制的版本**，不是用户手里 `ccl` 的版本 —— 这正是要显示的那个：daemon 常驻，用户升级了 ccl 但没重启 daemon 时，两者不同。页面上写清楚是哪个在服务。

### Decision 2：服务端替换占位符，不走 API

`index.html` 里写 `__APP_VERSION__`，`indexHTML()` 返回前替换 —— 与既有的 `__ASSET_VERSION__` 同一套机制（资源版本号也是这么进的）。

不走 API 的理由：版本是**静态**的（进程生命周期内不变），走 API 只会多一次请求 + 前端多一段取数逻辑；而这个值只需要在页面加载时出现一次。

### Decision 3：显示时去掉前导 "v"

`main.Version` 带 "v"（tag 的原样），但本仓的 CHANGELOG 段（`## [0.28.3]`）与 `internal/release` 的 release notes 都是**不带 "v"** 的写法。页头跟着后者走 → `Version: 0.28.3`。

后面的部分**原样保留**：`git describe` 在领先于 tag / 脏工作区时会带 `-6-g2f479e9` / `-dirty`，那正是排障时最需要的信息（"你跑的不是发布版"）。

### Decision 4：没注入版本号时显示 "dev" 而不是留空

空字符串会让页头出现一个孤零零的 "Version:"，看起来像坏了。`main.Version` 的默认值本来就是 "dev"，web 包再兜一层（`Options.Version` 为空 → "dev"）—— 两层兜底覆盖两种情况：没注入 ldflags 的构建，和压根没走 cmd 层的调用方（测试）。

### Decision 5：样式弱化成次要信息

`--text-muted` / 12px / `font-variant-numeric: tabular-nums` / `white-space: nowrap`。

- 不用 `--text-secondary`（比 muted 深一档）：版本号不是要读的内容，是要**能看见但不会抢注意力**的内容
- `tabular-nums`：版本号里的数字对齐（虽然只有一段，但 `dev` 与 `0.28.3` 宽度不同时不会抖）
- `nowrap`：不换行 —— 顶栏本来就有 `flex-wrap: wrap`，窄屏时它自己会整体换行

## Risks

| 风险 | 缓解 |
|---|---|
| 版本号漏出去（不该有的敏感信息） | 版本号就是 `git describe --tags`，无凭证；且只显示 tag，不含路径 |
| 占位符漏到页面上 | Go 单测断言 `__APP_VERSION__` 不出现在 HTML 里 |
| 窄屏时顶栏挤爆 | 顶栏已有 `flex-wrap: wrap`；`.app-version` 是 `nowrap` 的短文本 |
| 忘了传 Version → 页头空着 | `displayVersion` 空 → "dev"；单测覆盖 |

## Migration Plan

无数据迁移。纯展示改动，不改库、不改采集、不改 API。
