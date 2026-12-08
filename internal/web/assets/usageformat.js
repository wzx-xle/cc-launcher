/* ccl 控制台 —— 用量的纯逻辑（**无 DOM 依赖**）
 *
 * **为什么拆出来**（与 rangedate.js 同一理由）：usage.js 的顶层会碰 document
 * （`var tip = $('tooltip')` + `bind()`），所以它**没法在 node 单测里加载** ——
 * 而"缓存占比的占位符规则"恰恰是最该有断言的地方：界面上 "0%" 与 "—" 的
 * 差别是肉眼可见的，但"哪个是哪个"只有断言能守住。
 *
 * 纯逻辑放这里 → 沙箱里给个空 window 就够（见 jstest/usageformat.test.mjs）。
 *
 * **必须先加载**：usage.js 顶部就取 window.CCL.usageFormat。
 */
(function () {
  'use strict';

  /* totalTokens 返回四类词元之和。
   *
   * **与后端口径逐字一致**（internal/stats 的 TotalTokens）：
   * 输入 + 输出 + 缓存读 + 缓存写。
   *
   * 它同时是**缓存占比的分母** —— 分母口径错了，界面上的占比就与后端报的
   * cache_ratio 对不上（两个数字在同一页上打架）。
   */
  function totalTokens(t) {
    if (!t) { return 0; }
    return (t.input || 0) + (t.output || 0) + (t.cache_creation || 0) + (t.cache_read || 0);
  }

  /* fmtPct 把 0~1 的比例渲染成一位小数的百分比（"97.2%"）。
   *
   * 与终端的 humanizeRatio（internal/stats/format.go）**精度一致**：一个
   * "97%" 一个 "97.2%" 会被当成两个不同的数。
   */
  function fmtPct(v) {
    return ((Number(v) || 0) * 100).toFixed(1) + '%';
  }

  /* trimNum 是"3 位总位数"格式化器：
   *
   *   v<10   → %.2f（整数 1 位 + 小数 2 位，如 "1.05"）
   *   v<100  → %.1f（整数 2 位 + 小数 1 位，如 "56.0"）
   *   v<1000 → %.0f（整数 3 位，如 "989"）
   */
  function trimNum(v) {
    if (v < 10) { return v.toFixed(2); }
    if (v < 100) { return v.toFixed(1); }
    return v.toFixed(0);
  }

  /* fmtCompact 把词元数渲染成进位写法（"1.05M" / "989K" / "56.0K" / "0"）。
   *
   * **为什么在这里而不是各写一份**：用量视图（usage.js）与提供商视图
   * （providers.js）都要它 —— 两份实现必然漂移（一个 56.0K 一个 56K，
   * 用户会以为两处口径不同）。
   *
   * 与终端的 humanizeTokens（internal/stats/format.go）**同一套进位规则**。
   */
  function fmtCompact(n) {
    n = Number(n) || 0;
    if (n < 1000) { return String(Math.round(n)); }
    var abs = Math.abs(n);
    if (abs < 999500) { return trimNum(n / 1e3) + 'K'; }
    if (abs < 1e6) { return (n / 1e6).toFixed(2) + 'M'; }
    if (abs < 999500000) { return trimNum(n / 1e6) + 'M'; }
    if (abs < 1e9) { return (n / 1e9).toFixed(2) + 'B'; }
    return trimNum(n / 1e9) + 'B';
  }

  /* cacheRatioText 返回缓存占比的显示文本。
   *
   * **总量为零时是「—」而不是 0%**：0% 说的是"测到了，缓存占比正好是 0"，
   * 「—」说的是"这一格没有数据"。
   *
   * 后端在总量为零时给 cache_ratio = 0（**字段必须在** —— 结构化响应里缺
   * 字段会让前端到处判空），所以「无定义」由这里根据**总量**判断，
   * 不是根据 cache_ratio 本身 —— cache_ratio 恰好是 0 但总量非零的窗口
   * （有输入输出、就是没命中缓存）必须显示 "0.0%"，不能显示「—」。
   */
  function cacheRatioText(t) {
    if (!t || totalTokens(t) === 0) { return '—'; }
    return fmtPct(t.cache_ratio || 0);
  }

  window.CCL = window.CCL || {};
  window.CCL.usageFormat = {
    totalTokens: totalTokens,
    fmtPct: fmtPct,
    fmtCompact: fmtCompact,
    cacheRatioText: cacheRatioText
  };
})();
