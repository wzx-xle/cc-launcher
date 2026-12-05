/* ccl 控制台 —— 日期区间的纯逻辑（**无 DOM 依赖**）
 *
 * 为什么单独一个文件：
 *
 *   日期区间是"看得见的契约"——区间框里显示的日期必须和实际请求的数据区间
 *   一致，而这件事**在界面上看不出来**。框里写着 2026/11/28 - 2026/12/04，
 *   图表是不是真按这 7 天画的，肉眼看不出来，只有断言能守住。
 *
 *   所以这里只放**纯函数**（算日期、匹配预设、格式化），日历渲染与弹层
 *   交互留在 usage.js。纯函数部分没有 DOM 依赖，可以直接进 node 单测
 *   （internal/web/jstest/rangedate.test.mjs），不必起浏览器。
 *
 * 关键约定：
 *   - **本地日历日**。绝不用 toISOString()（那是 UTC，东八区早上 8 点前会
 *     差一天 —— 选「今天」结果请求的是昨天）。
 *   - 所有函数都把「今天」当**参数**传进来（'YYYY-MM-DD' 字符串），不自己
 *     取当前时间 —— 这样测试不用 mock 时钟，调用方也只算一次 today。
 *
 * 与后端的关系（usage-range-picker design D5）：
 *   后端 `resolveWindow` 的四个预设窗口与"同区间的 custom 窗口"在
 *   since / until / kind 上逐条相等，所以"命中预设就发语义 window=<preset>"、
 *   "其余发 window=custom&from=&to=" 不改变任何数据。这条等价性由
 *   internal/web 的 Go 单测钉死（前端这边由 matchPreset 保证反推正确）。
 */
(function () {
  'use strict';

  /* 遥测数据的保留期（天）—— 必须与后端一致：
   * internal/web/server.go 的 retentionDays 与 cmd/cc-launcher/serve.go 的
   * retentionDays。区间含首尾两天 → 最早可选日 = 今天 - (RETENTION_DAYS - 1)。 */
  var RETENTION_DAYS = 90;

  /* 预设表：每个预设是一对**相对今天**的偏移量。
   *
   * 语义与后端 internal/web/server.go 的 resolveWindow 逐条对齐：
   *   today     → 今天              （小时桶）
   *   yesterday → 昨天              （小时桶）
   *   7d        → 含今天的 7 个日历日（今天往前推 6 天 ~ 今天）
   *   30d       → 含今天的 30 个日历日（今天往前推 29 天 ~ 今天）
   *
   * 偏移量写死在这里而不是从后端拉：后端没有暴露这个接口，而四行常量
   * 换来的是"前端不必再实现一遍窗口语义"。
   */
  var PRESETS = [
    { window: 'today',     fromOffset: 0,   toOffset: 0 },
    { window: 'yesterday', fromOffset: -1,  toOffset: -1 },
    { window: '7d',        fromOffset: -6,  toOffset: 0 },
    { window: '30d',       fromOffset: -29, toOffset: 0 }
  ];

  /* ------------------------------------------------------------------ */
  /* 基础日期运算                                                         */
  /* ------------------------------------------------------------------ */

  /* pad2 补零到两位 */
  function pad2(n) { return (n < 10 ? '0' : '') + n; }

  /* dayStr 把 Date 写成**本地**日历日的 YYYY-MM-DD。
   *
   * 不能用 toISOString()：那是 UTC —— 本地时间在东八区的早上 8 点前会差一天。 */
  function dayStr(d) {
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());
  }

  /* todayStr 返回今天的本地日历日。 */
  function todayStr(now) { return dayStr(now || new Date()); }

  /* parseDay 解析 'YYYY-MM-DD' → {y, m, d}（m 从 1 开始）。
   *
   * 格式不合法返回 null —— 调用方据此提示，不去猜用户想写什么。 */
  function parseDay(str) {
    if (typeof str !== 'string') { return null; }
    var m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(str);
    if (!m) { return null; }
    var y = Number(m[1]), mo = Number(m[2]), d = Number(m[3]);
    if (mo < 1 || mo > 12 || d < 1 || d > 31) { return null; }
    /* 真实存在的日期吗（排除 2026-02-30 这种） */
    var probe = new Date(y, mo - 1, d);
    if (probe.getFullYear() !== y || probe.getMonth() !== mo - 1 || probe.getDate() !== d) {
      return null;
    }
    return { y: y, m: mo, d: d };
  }

  /* shiftDay 按日历日加减（setDate 自己处理跨月/跨年）。
   *
   * 用本地构造 new Date(y, m-1, d) 而不是 new Date('YYYY-MM-DD')：后者按 UTC
   * 解析，在负时区会把日期往前挪一天。 */
  function shiftDay(str, days) {
    var p = parseDay(str);
    if (!p) { return ''; }
    var d = new Date(p.y, p.m - 1, p.d);
    d.setDate(d.getDate() + days);
    return dayStr(d);
  }

  /* daysBetween 返回 from 到 to 之间的日历天数（to - from）。
   *
   * 用 UTC 归一化再相减，避开夏令时造成的 ±1 小时误差。 */
  function daysBetween(from, to) {
    var a = parseDay(from), b = parseDay(to);
    if (!a || !b) { return 0; }
    var ua = Date.UTC(a.y, a.m - 1, a.d);
    var ub = Date.UTC(b.y, b.m - 1, b.d);
    return Math.round((ub - ua) / 86400000);
  }

  /* ------------------------------------------------------------------ */
  /* 保留期边界                                                           */
  /* ------------------------------------------------------------------ */

  /* earliestDay 返回最早可选日 = 今天 - (RETENTION_DAYS - 1)。 */
  function earliestDay(today) { return shiftDay(today, -(RETENTION_DAYS - 1)); }

  /* isSelectable 判断某天是否可选：落在 [最早可选日, 今天] 之间。 */
  function isSelectable(day, today) {
    if (!parseDay(day)) { return false; }
    return day >= earliestDay(today) && day <= today;
  }

  /* ------------------------------------------------------------------ */
  /* 预设 ↔ 区间                                                          */
  /* ------------------------------------------------------------------ */

  /* resolvePreset 把预设名解析成具体区间 {window, from, to}；未知预设返回 null。 */
  function resolvePreset(win, today) {
    for (var i = 0; i < PRESETS.length; i++) {
      var p = PRESETS[i];
      if (p.window !== win) { continue; }
      return {
        window: p.window,
        from: shiftDay(today, p.fromOffset),
        to: shiftDay(today, p.toOffset)
      };
    }
    return null;
  }

  /* matchPreset 反查：给一个区间，返回它等于哪个预设；不匹配任何预设返回 null。
   *
   * 这是"唯一真源"的关键——生效中的区间只有 from/to 两个日期，预设是**反推**
   * 出来的，不是另存一份状态。手选出一个正好等于 7 天的区间时，"7 天"按钮
   * 自然按下，不需要额外的同步逻辑。 */
  function matchPreset(from, to, today) {
    for (var i = 0; i < PRESETS.length; i++) {
      var r = resolvePreset(PRESETS[i].window, today);
      if (r.from === from && r.to === to) { return r.window; }
    }
    return null;
  }

  /* presetList 返回预设表的副本（供 UI 渲染按钮用）。 */
  function presetList() {
    return PRESETS.map(function (p) {
      return { window: p.window };
    });
  }

  /* ------------------------------------------------------------------ */
  /* 月份与月历网格                                                       */
  /* ------------------------------------------------------------------ */

  /* monthOf 取某天所在月，'YYYY-MM'。 */
  function monthOf(day) {
    var p = parseDay(day);
    if (!p) { return ''; }
    return p.y + '-' + pad2(p.m);
  }

  /* addMonths 在月份上加减，'YYYY-MM' ± n。
   *
   * 用 Date 的自动归一化处理跨年（12 月 + 1 → 次年 1 月，1 月 - 1 → 上年 12 月）。 */
  function addMonths(monthStr, n) {
    var m = /^(\d{4})-(\d{2})$/.exec(String(monthStr || ''));
    if (!m) { return ''; }
    var d = new Date(Number(m[1]), Number(m[2]) - 1 + n, 1);
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1);
  }

  /* monthLabel 把 'YYYY-MM' 显示成 '2026年11月'。 */
  function monthLabel(monthStr) {
    var m = /^(\d{4})-(\d{2})$/.exec(String(monthStr || ''));
    if (!m) { return ''; }
    return m[1] + '年' + Number(m[2]) + '月';
  }

  /* daysInMonth 该月天数。 */
  function daysInMonth(monthStr) {
    var m = /^(\d{4})-(\d{2})$/.exec(String(monthStr || ''));
    if (!m) { return 0; }
    return new Date(Number(m[1]), Number(m[2]), 0).getDate();
  }

  /* monthGrid 排出某个月的日历网格（周一起头）。
   *
   * 返回一串格子 {date, inMonth}：前面补上个月的日子凑满整周，后面补下个月的，
   * 行数按需（28 / 35 / 42），不硬凑成 6 周 —— 2 月就只占 4 行，不留空行。
   *
   * 为什么补白而不是只画本月：点补白格也能选日期（用户想选上个月最后一天时，
   * 不用先翻页）。 */
  function monthGrid(monthStr) {
    var m = /^(\d{4})-(\d{2})$/.exec(String(monthStr || ''));
    if (!m) { return []; }
    var y = Number(m[1]), mo = Number(m[2]);
    var first = y + '-' + pad2(mo) + '-01';
    /* 1 号是周几 → 周一起头的列号（0=周一 .. 6=周日） */
    var fd = new Date(y, mo - 1, 1);
    var offset = (fd.getDay() + 6) % 7;
    var total = Math.ceil((offset + daysInMonth(monthStr)) / 7) * 7;
    var out = [];
    for (var i = 0; i < total; i++) {
      var date = shiftDay(first, i - offset);
      out.push({ date: date, inMonth: monthOf(date) === monthStr });
    }
    return out;
  }

  /* ------------------------------------------------------------------ */
  /* 格式化                                                               */
  /* ------------------------------------------------------------------ */

  /* formatDay 把 'YYYY-MM-DD' 显示成 'YYYY/MM/DD'。 */
  function formatDay(str) {
    var p = parseDay(str);
    if (!p) { return ''; }
    return p.y + '/' + pad2(p.m) + '/' + pad2(p.d);
  }

  /* formatRange 把区间显示成 'YYYY/MM/DD - YYYY/MM/DD'；
   * 起止同一天时只显示一个日期（不重复）。 */
  function formatRange(from, to) {
    var a = formatDay(from);
    var b = formatDay(to);
    if (!a || !b) { return ''; }
    if (a === b) { return a; }
    return a + ' - ' + b;
  }

  window.CCL = window.CCL || {};
  window.CCL.rangedate = {
    RETENTION_DAYS: RETENTION_DAYS,
    PRESETS: PRESETS,
    pad2: pad2,
    dayStr: dayStr,
    todayStr: todayStr,
    parseDay: parseDay,
    shiftDay: shiftDay,
    daysBetween: daysBetween,
    monthOf: monthOf,
    addMonths: addMonths,
    monthLabel: monthLabel,
    daysInMonth: daysInMonth,
    monthGrid: monthGrid,
    earliestDay: earliestDay,
    isSelectable: isSelectable,
    resolvePreset: resolvePreset,
    matchPreset: matchPreset,
    presetList: presetList,
    formatDay: formatDay,
    formatRange: formatRange
  };
})();
