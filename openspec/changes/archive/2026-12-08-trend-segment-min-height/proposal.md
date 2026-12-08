## Why

用量趋势图是**堆叠柱**：一根柱子里按 输入 / 输出 / 缓存写入 / 缓存读取 分四段。段与段之间原来留了 2px 的"表面缝"，而**缝是从段自己的高度里扣的** —— 于是**真高不足 2px 的段会被缝整个吃掉，渲染成 0 高度，等于没画**。

实测（本机真实遥测库，7 天窗口）：

```
maxTok = 2.32 亿（缓存读取 1.46 亿那根柱子）

桶        输入        输出      缓存读取   |  输出段真高   渲染后
12-01   5380690     339754   145643278  |    0.34px      0px  ← 消失
12-03   2121165     778188   228846553  |    0.77px      0px  ← 消失
12-07   3336882     829927   146591253  |    0.82px      0px  ← 消失
```

**每一根柱子的「输出」段都不见了。** 数据没丢（悬停的气泡里四个分项都在），但读者扫一眼趋势图会得出"那天没有输出 token"的结论 —— 而实际上有 82 万。

根因不是缝本身，是**共享的单轴刻度**：轴上限由最大的桶决定（2.3 亿），小桶里非缓存的部分自然不到 1px。缝只是把"发丝细"变成了"彻底没有"。

代码里那句注释写的是"形成段间表面缝，**段高不失真**" —— 不准确：渲染高度 = `真高 - GAP`，段高**就是**失真的。

## What Changes

- **段与段之间不再留缝**：各段严丝合缝地摞上去，靠颜色分界（`GAP` 常量整个删掉）
- **有量的段至少 1px**：真高不足 1px 的段（以及本来会被缝扣到不足 1px 的段）**照样画**，高度取 1px
- **补齐的增量从最大段借回来**：否则柱子的总高会超过真值（柱子比轴高、顶出绘图区）。借走后柱高仍严格等于该桶的总词元 → 轴不失准（实测：柱高 230px = 绘图区高，分毫不差）
- **顺手修一个种子数据的 bug**（`cmd/dbinspect/seed.go`）：它写的 type 标签是 `cache_read` / `cache_creation`，而 Claude Code 实报的是 **`cacheRead` / `cacheCreation`**（查询侧按 `JSON_EXTRACT(labels,'$.type') = 'cacheRead'` 精确匹配）→ **那些 metric 一条都统计不到**：e2e 合成数据里缓存读取整项从看板上消失，趋势图也不是"缓存占大头"的真实形状。这条不修，e2e 就**测不到**本次要修的场景
- **spec 变更**：`web-usage-stats` 的 "the dashboard page renders the usage overview" 改写，补上"非零的 token 类型 MUST 被画成一段且至少 1px 高""段与段 MUST 连续不留缝""柱高 MUST 仍与总词元成正比"三条规则 + 1 个场景

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `web-usage-stats`: 改写 "the dashboard page renders the usage overview" —— 桶里**任何非零**的 token 类型 MUST 被画成该柱的一段，且该段 MUST 至少 1px 高；各段 MUST 连续不留缝；柱子的总高 MUST 仍与该桶的总词元成正比

## Impact

**前端（`internal/web/assets/`）**

- `usage.js`：`renderTrend` 的堆叠段**不留缝**；段高改成「真高 + 1px 下限 + 从最大段借增量」（`GAP` 常量删除）

**测试工具（`cmd/dbinspect/`）**

- `seed.go`：type 标签改成 Claude Code 实报的 camelCase（`cacheRead` / `cacheCreation`）—— 否则 e2e 合成数据里缓存读取整项统计不到，趋势图形状不对，本次要修的场景也测不到

**测试（`internal/web/e2e/`）**

- `console.test.mjs`：新增「用量趋势：有量的段至少 1px 高，且段间不留缝」—— 断言每根柱子里渲染出的段数 == 该桶非零分项数、**每段高度 ≥ 1px**、**相邻两段之间无缝隙**

**spec**

- `openspec/specs/web-usage-stats/spec.md`：改写 1 条 requirement（"the dashboard page renders the usage overview"），补 1 个场景

**文档**

- `CHANGELOG.md` 的 `[Unreleased]` 段补记（与代码同一个 commit）
