/* ccl 控制台 —— 日期区间纯逻辑的单测
 *
 * 为什么单独测：
 *
 *   区间框里显示的日期必须和实际请求的数据区间**一致**，而这件事在界面上
 *   看不出来 —— 框里写着 2026/11/28 - 2026/12/04，图表是不是真按这 7 天画的，
 *   肉眼分辨不出来。反过来，框里写错一天（比如差一月、差一天）同样看不出来，
 *   但用户会照着框里的日期去核账。
 *
 *   更要命的是**预设与区间的等价关系**：命中预设时发 window=7d、否则发
 *   window=custom&from=&to=，两者的数据区间必须完全一样（后端那边由
 *   internal/web 的 Go 单测钉死 since/until/kind 三者全等）。前端这边
 *   matchPreset 反推错了，就会出现"框里显示 7 天、请求发的是另一段"的错配。
 *
 * 只测**纯函数**（无 DOM 依赖）—— rangedate.js 顶层不碰 document，vm 沙箱里
 * 给个空 window 就够。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SRC = path.join(HERE, '..', 'assets', 'rangedate.js');

/* loadRangedate 在 vm 沙箱里加载 rangedate.js，取它导出的纯逻辑。 */
function loadRangedate() {
  const src = fs.readFileSync(SRC, 'utf8');
  const sandbox = { window: {} };
  vm.createContext(sandbox);
  vm.runInContext(src, sandbox, { filename: SRC });
  return sandbox.window.CCL.rangedate;
}

const rd = loadRangedate();

/* 固定的"今天"—— 所有断言都以它为基准，不依赖真实时钟。
 * 选 2026-12-04 是因为它同时覆盖：月末（往前 6 天跨月）、月初（往后跨月）、
 * 以及当年年末（跨年另测）。 */
const TODAY = '2026-12-04';

/* --------------------------------------------------------------------- */
/* 预设表                                                                  */
/* --------------------------------------------------------------------- */

test('resolvePreset 把四个预设解析成具体区间', () => {
  /* 逐字段断言而不是 deepEqual：vm 沙箱里的对象字面量原型来自另一个 realm，
   * deepStrictEqual 会因为"结构相同但原型不同"而失败。 */
  const t = rd.resolvePreset('today', TODAY);
  assert.equal(t.window, 'today');
  assert.equal(t.from, '2026-12-04');
  assert.equal(t.to, '2026-12-04');

  const y = rd.resolvePreset('yesterday', TODAY);
  assert.equal(y.window, 'yesterday');
  assert.equal(y.from, '2026-12-03');
  assert.equal(y.to, '2026-12-03');

  /* 7 天 = 含今天的 7 个日历日（往前推 6 天） */
  const w = rd.resolvePreset('7d', TODAY);
  assert.equal(w.window, '7d');
  assert.equal(w.from, '2026-11-28');
  assert.equal(w.to, '2026-12-04');

  /* 30 天 = 含今天的 30 个日历日（往前推 29 天） */
  const m = rd.resolvePreset('30d', TODAY);
  assert.equal(m.window, '30d');
  assert.equal(m.from, '2026-11-05');
  assert.equal(m.to, '2026-12-04');
});

test('resolvePreset 对未知预设返回 null', () => {
  assert.equal(rd.resolvePreset('90d', TODAY), null);
  assert.equal(rd.resolvePreset('custom', TODAY), null);
  assert.equal(rd.resolvePreset('', TODAY), null);
});

/* --------------------------------------------------------------------- */
/* 预设 ↔ 区间 反推                                                        */
/* --------------------------------------------------------------------- */

test('matchPreset 反查命中的预设', () => {
  assert.equal(rd.matchPreset('2026-12-04', '2026-12-04', TODAY), 'today');
  assert.equal(rd.matchPreset('2026-12-03', '2026-12-03', TODAY), 'yesterday');
  assert.equal(rd.matchPreset('2026-11-28', '2026-12-04', TODAY), '7d');
  assert.equal(rd.matchPreset('2026-11-05', '2026-12-04', TODAY), '30d');
});

test('matchPreset 对不匹配的区间返回 null', () => {
  /* 少一天 */
  assert.equal(rd.matchPreset('2026-11-29', '2026-12-04', TODAY), null);
  /* 多一天 */
  assert.equal(rd.matchPreset('2026-11-27', '2026-12-04', TODAY), null);
  /* 终点不同 */
  assert.equal(rd.matchPreset('2026-11-28', '2026-12-03', TODAY), null);
  /* 反过来（起止颠倒） */
  assert.equal(rd.matchPreset('2026-12-04', '2026-11-28', TODAY), null);
});

test('matchPreset 只认当前 today 下的预设（昨天的"7 天"不是今天的"7 天"）', () => {
  /* 以 2026-12-03 为 today 时，7 天区间是 11-27 ~ 12-03 */
  assert.equal(rd.matchPreset('2026-11-27', '2026-12-03', '2026-12-03'), '7d');
  /* 同一段区间在 12-04 这个 today 下不再是任何预设 */
  assert.equal(rd.matchPreset('2026-11-27', '2026-12-03', TODAY), null);
});

test('presetList 暴露四个预设', () => {
  /* 展开成主 realm 的数组再比（沙箱里的数组原型来自另一个 realm） */
  assert.deepEqual(
    [...rd.presetList().map((p) => p.window)],
    ['today', 'yesterday', '7d', '30d']
  );
});

/* --------------------------------------------------------------------- */
/* 日历日运算                                                              */
/* --------------------------------------------------------------------- */

test('shiftDay 跨月', () => {
  assert.equal(rd.shiftDay('2026-12-04', -6), '2026-11-28');
  assert.equal(rd.shiftDay('2026-11-28', 6), '2026-12-04');
  assert.equal(rd.shiftDay('2026-03-01', -1), '2026-02-28');
  assert.equal(rd.shiftDay('2026-01-31', 1), '2026-02-01');
});

test('shiftDay 跨年', () => {
  assert.equal(rd.shiftDay('2026-01-01', -1), '2025-12-31');
  assert.equal(rd.shiftDay('2025-12-31', 1), '2026-01-01');
  /* 闰年 2 月 */
  assert.equal(rd.shiftDay('2028-03-01', -1), '2028-02-29');
  assert.equal(rd.shiftDay('2026-03-01', -1), '2026-02-28');
});

test('parseDay 拒绝格式非法与不存在的日期', () => {
  assert.equal(rd.parseDay('2026-12-04').d, 4);
  assert.equal(rd.parseDay('2026-2-4'), null);
  assert.equal(rd.parseDay('2026/12/04'), null);
  assert.equal(rd.parseDay('2026-02-30'), null);
  assert.equal(rd.parseDay('2026-13-01'), null);
  assert.equal(rd.parseDay(''), null);
  assert.equal(rd.parseDay(undefined), null);
});

test('daysBetween 数日历天（不看时分秒）', () => {
  assert.equal(rd.daysBetween('2026-12-04', '2026-12-04'), 0);
  assert.equal(rd.daysBetween('2026-11-28', '2026-12-04'), 6);
  assert.equal(rd.daysBetween('2026-11-05', '2026-12-04'), 29);
  assert.equal(rd.daysBetween('2025-12-31', '2026-01-01'), 1);
});

/* --------------------------------------------------------------------- */
/* 保留期边界                                                              */
/* --------------------------------------------------------------------- */

test('earliestDay = 今天 - (保留期 - 1) 天', () => {
  assert.equal(rd.RETENTION_DAYS, 90);
  assert.equal(rd.earliestDay(TODAY), '2026-09-06');
});

test('isSelectable 只放行 [最早可选日, 今天] 之间的日子', () => {
  assert.equal(rd.isSelectable('2026-12-04', TODAY), true);
  assert.equal(rd.isSelectable('2026-09-06', TODAY), true);
  /* 早一天就越界 */
  assert.equal(rd.isSelectable('2026-09-05', TODAY), false);
  /* 未来不可选 */
  assert.equal(rd.isSelectable('2026-12-05', TODAY), false);
  assert.equal(rd.isSelectable('2027-01-01', TODAY), false);
});

/* --------------------------------------------------------------------- */
/* 格式化                                                                  */
/* --------------------------------------------------------------------- */

test('formatDay 显示成斜杠格式', () => {
  assert.equal(rd.formatDay('2026-12-04'), '2026/12/04');
  assert.equal(rd.formatDay('2026-01-05'), '2026/01/05');
});

test('formatRange 起止同一天时只显示一个日期', () => {
  assert.equal(rd.formatRange('2026-12-04', '2026-12-04'), '2026/12/04');
});

test('formatRange 跨日区间显示两端', () => {
  assert.equal(rd.formatRange('2026-11-28', '2026-12-04'), '2026/11/28 - 2026/12/04');
});

/* --------------------------------------------------------------------- */
/* 月份与月历网格                                                          */
/* --------------------------------------------------------------------- */

test('monthOf 取所在月', () => {
  assert.equal(rd.monthOf('2026-12-04'), '2026-12');
  assert.equal(rd.monthOf('2026-01-31'), '2026-01');
  assert.equal(rd.monthOf('乱码'), '');
});

test('addMonths 跨年', () => {
  assert.equal(rd.addMonths('2026-12', 1), '2027-01');
  assert.equal(rd.addMonths('2026-01', -1), '2025-12');
  assert.equal(rd.addMonths('2026-06', 6), '2026-12');
  assert.equal(rd.addMonths('2026-06', -6), '2025-12');
  assert.equal(rd.addMonths('2026-06', 12), '2027-06');
});

test('monthLabel 显示成中文月份', () => {
  assert.equal(rd.monthLabel('2026-12'), '2026年12月');
  assert.equal(rd.monthLabel('2026-01'), '2026年1月');
});

test('daysInMonth 认闰年', () => {
  assert.equal(rd.daysInMonth('2026-02'), 28);
  assert.equal(rd.daysInMonth('2028-02'), 29);
  assert.equal(rd.daysInMonth('2026-12'), 31);
  assert.equal(rd.daysInMonth('2026-09'), 30);
});

test('monthGrid 行数是 7 的倍数且不硬凑 6 周', () => {
  /* 2026-02：1 号是周日 → 前面补 6 天，2 月 28 天 → 4 行半 → 5 行 */
  const feb = rd.monthGrid('2026-02');
  assert.equal(feb.length, 35);
  assert.equal(feb.length % 7, 0);
  /* 2026-12：1 号是周二 → 前面补 1 天，12 月 31 天 → 5 行 */
  const dec = rd.monthGrid('2026-12');
  assert.equal(dec.length, 35);
  /* 2026-03：1 号是周日 → 前面补 6 天，31 天 → 6 行（唯一会占满 6 行的情形之一） */
  const mar = rd.monthGrid('2026-03');
  assert.equal(mar.length, 42);
});

test('monthGrid 第一格是当月 1 号所在周的周一', () => {
  /* 2026-12-01 是周二 → 那一周的周一是 11-30 */
  const dec = rd.monthGrid('2026-12');
  assert.equal(dec[0].date, '2026-11-30');
  /* 2026-11-01 是周日 → 那一周的周一是 10-26 */
  const nov = rd.monthGrid('2026-11');
  assert.equal(nov[0].date, '2026-10-26');
});

test('monthGrid 本月格子连续、且首尾是 1 号与最后一天', () => {
  const dec = rd.monthGrid('2026-12');
  const inMonth = dec.filter((c) => c.inMonth);
  assert.equal(inMonth.length, 31);
  assert.equal(inMonth[0].date, '2026-12-01');
  assert.equal(inMonth[inMonth.length - 1].date, '2026-12-31');
  /* 补白的格子标记为不在本月 */
  assert.equal(dec[0].inMonth, false);
  assert.equal(dec[1].inMonth, true);
});

/* --------------------------------------------------------------------- */
/* 端到端：区间框里显示的文本                                              */
/* --------------------------------------------------------------------- */

test('区间框文本 = 生效区间的格式化（预设命中与手选同一条路径）', () => {
  /* 命中预设：7 天 */
  const p = rd.resolvePreset('7d', TODAY);
  assert.equal(rd.formatRange(p.from, p.to), '2026/11/28 - 2026/12/04');
  /* 手选出同一个区间 → 文本必须一模一样（框不区分"怎么来的"） */
  assert.equal(rd.formatRange('2026-11-28', '2026-12-04'), rd.formatRange(p.from, p.to));
  /* 手选一个不命中任何预设的区间 */
  assert.equal(rd.formatRange('2026-11-20', '2026-11-26'), '2026/11/20 - 2026/11/26');
});
