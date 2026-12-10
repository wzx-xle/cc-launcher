/* ccl 控制台 —— 用量视图
 *
 * **从原看板 app.js 整体搬来**（web-config-console change 决策 1）：
 * 渲染逻辑一字未改，只是被装进"外壳 + 三视图"的结构里。
 *
 * 零依赖：没有框架、没有图表库——图表是手写 inline SVG。
 * 配色取自 dataviz skill 参考调色板（浅/深两套各自选定，已过校验脚本）。
 *
 * 关键约定：
 *   - 不可信数据（项目名 / 提供商名 / 模型名）一律用 textContent 插入，
 *     绝不 innerHTML 拼接。
 *   - 切换筛选 / 窗口时用 AbortController 取消在途请求，迟到的旧响应不渲染。
 *   - 重新取数期间保留上一帧画面（降透明度），不闪骨架、不跳布局。
 *
 * 与外壳的接口：window.CCL.views.usage = { activate, deactivate }。
 * 视图里**没有常驻定时器**了：自动刷新已下线，数据只在「切回用量视图」
 * 「点刷新」「改筛选条件或切窗口」这三种时刻重新取数。
 */
(function () {
  'use strict';

  var SVG_NS = 'http://www.w3.org/2000/svg';

  /* 日期区间的纯逻辑（无 DOM 依赖，在 rangedate.js 里，**必须先加载**）。
   *
   * 拆出去是为了能进 node 单测：区间框里显示的日期必须和实际请求的数据区间
   * 一致，而这件事在界面上看不出来，只有断言能守住。 */
  var rd = window.CCL.rangedate;

  /* uf 是用量的**纯逻辑**（usageformat.js）—— 那个文件**必须先加载**。
   * 拆分理由见 usageformat.js 的头部注释（usage.js 顶层碰 document，
   * 没法进 node 单测；纯逻辑拆出去才测得了）。 */
  var uf = window.CCL.usageFormat;

  /* 四类 token 的系列定义。颜色按固定槽位分配（不随筛选重排）。 */
  var SERIES = [
    { key: 'input',          label: '输入',     color: 'var(--series-1)' },
    { key: 'output',         label: '输出',     color: 'var(--series-2)' },
    { key: 'cache_creation', label: '缓存写入', color: 'var(--series-3)' },
    { key: 'cache_read',     label: '缓存读取', color: 'var(--series-4)' }
  ];

  var state = {
    /* 生效中的区间 —— **唯一真源**：两个具体日期（含端点的本地日历日）。
     *
     * 为什么不再有 state.window：预设不再是"另一种模式"，而是"另一组日期的
     * 取法"。预设由区间**反推**得出（见 syncPresets / buildQuery），所以
     * 「框里显示的日期」「按下的按钮」「发出的请求参数」永远同源，不会出现
     * "框里写着 A、图表是 B"这种漂移。 */
    from: '',
    to: '',
    project: '',
    provider: '',
    model: '',
    trendAsTable: false,
    data: null
  };

  var inflight = null;   /* 当前在途请求的 AbortController */
  var resizeTimer = null;

  /* 三个筛选框。 */
  var FILTERS = [
    { id: 'f-project',  key: 'project' },
    { id: 'f-provider', key: 'provider' },
    { id: 'f-model',    key: 'model' }
  ];

  /* 筛选框的防抖计时器，按输入框 id 存表。
   *
   * 为什么不放在闭包里：清空按钮要能掐掉"还没触发"的那一次 ——
   * 用户打完字立刻点 ×，闭包里的计时器谁也碰不着，350ms 到了它照样
   * 再 load() 一次（值是空，结果无害，但白白多打一次接口）。
   */
  var timers = {};

  /* ------------------------------------------------------------------ */
  /* 小工具                                                               */
  /* ------------------------------------------------------------------ */

  function $(id) { return document.getElementById(id); }

  function svg(tag, attrs) {
    var e = document.createElementNS(SVG_NS, tag);
    if (attrs) {
      for (var k in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, k) && attrs[k] !== null && attrs[k] !== undefined) {
          e.setAttribute(k, String(attrs[k]));
        }
      }
    }
    return e;
  }

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) { e.className = cls; }
    if (text !== undefined && text !== null) { e.textContent = String(text); }
    return e;
  }

  function fmtInt(n) {
    n = Number(n) || 0;
    return n.toLocaleString('zh-CN');
  }

  /* fmtCompact 把词元数缩写成人读的量级（K / M / B）。
   *
   * **必须与后端 `internal/stats/format.go` 的 `humanizeTokens` 逐字对齐**
   * —— 同一个数字在看板上和终端里不能有两种写法（同一份数据的两个视图）。
   *
   * 对齐的要点（后端那边同样照抄，别只抄一半）：
   *   - **进位阈值是 999500 / 999500000**，不是 1000000 / 1000000000：
   *     到 999500 就跳成 "1.00M"，**不会出现 "1000K"**（K 到 1000 还不进位
   *     看着别扭）。后端原本就有这个阈值，前端没有 → 999,500 ~ 999,999
   *     这段两边显示不一致。
   *   - 精度跟 trimK 一致：<10 两位小数、<100 一位、其余整数。
   *   - 十进制（÷1000 / ÷10⁶ / ÷10⁹），**不是 1024** —— 跟 "1M context"
   *     的行业口径一致。
   *
   * 唯一与后端的差别：负数保留符号（后端拿 abs 去除会丢符号）—— 词元数不会
   * 是负的，这是防御性差异，不影响显示一致性。
   */
  function fmtTime(iso) {
    if (!iso) { return '—'; }
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return String(iso); }
    var p = function (n) { return (n < 10 ? '0' : '') + n; };
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) +
      ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  }

  /* ------------------------------------------------------------------ */
  /* 提示气泡                                                             */
  /* ------------------------------------------------------------------ */

  var tip = $('tooltip');

  function showTip(evt, title, rows) {
    tip.textContent = '';
    if (title) { tip.appendChild(el('div', 'tt-title', title)); }
    rows.forEach(function (r) {
      /* 整桶全 0 的占位行：不走三列网格（它没有"数值"这一列） */
      if (r.placeholder) {
        tip.appendChild(el('div', 'tt-empty', r.name));
        return;
      }
      var line = el('div', 'tt-row' + (r.strong ? ' strong' : ''));
      /* 色块单元格**永远存在**（无色块的行留空）—— 三列网格里少一个单元格，
       * 后面的数值会落到第 1 列，"总词元 / 会话数"两行就与上面几行错开一截。 */
      var key = el('span', 'tt-key');
      if (r.color) { key.style.background = r.color; }
      line.appendChild(key);
      line.appendChild(el('span', 'tt-val', r.value));
      line.appendChild(el('span', 'tt-name', r.name || ''));
      tip.appendChild(line);
    });
    tip.hidden = false;
    moveTip(evt);
  }

  function moveTip(evt) {
    var pad = 14;
    var x = evt.clientX + pad;
    var y = evt.clientY + pad;
    var r = tip.getBoundingClientRect();
    if (x + r.width > window.innerWidth - 8) { x = evt.clientX - r.width - pad; }
    if (y + r.height > window.innerHeight - 8) { y = evt.clientY - r.height - pad; }
    tip.style.left = Math.max(4, x) + 'px';
    tip.style.top = Math.max(4, y) + 'px';
  }

  function hideTip() { tip.hidden = true; }

  /* ------------------------------------------------------------------ */
  /* 取数                                                                 */
  /* ------------------------------------------------------------------ */

  /* ------------------------------------------------------------------ */
  /* 日期区间                                                             */
  /* ------------------------------------------------------------------ */

  /* today 返回今天的本地日历日。
   *
   * 每次调用都重算：**跨零点了还开着的页面必须跟着走**（否则"今日"的语义会
   * 停在昨天）。日历的边界（最早可选日 / 今天）也靠它。 */
  function today() { return rd.todayStr(new Date()); }

  /* validateRange 返回空串（合法）或就地提示的中文说明。
   *
   * 与后端 parseCustomRange 的判据**逐条对齐**（缺参 / 起止颠倒 / 终点在未来 /
   * 超出保留期）。前端这层是为了少一次往返、提示更即时；**后端校验才是契约
   * 边界** —— 两边判据不一致时以 mismatch 为 bug，不是"前端放宽"。
   *
   * 正常路径走不到这里（日历里越界日不可点、终点早于起点会自动交换），这是
   * 兜底：万一有别的路径灌进来一个非法区间，别把注定 400 的请求打出去。 */
  function validateRange(from, to) {
    if (!from || !to) { return '请选择起始日期和结束日期'; }
    if (from > to) { return '起始日期不能晚于结束日期'; }
    var t = today();
    if (to > t) { return '结束日期不能晚于今天（' + t + '）'; }
    var earliest = rd.earliestDay(t);
    if (to < earliest) {
      return '遥测数据只保留 ' + rd.RETENTION_DAYS + ' 天，结束日期不能早于 ' + earliest;
    }
    return '';
  }

  function setRangeMsg(msg) {
    var box = $('range-msg');
    box.textContent = msg ? ('⚠ ' + msg) : '';
    box.hidden = !msg;
  }

  /* renderRangeText 把生效区间写进区间框。
   *
   * 框里显示的是**具体日期**而不是"7 天"这种标签 —— 用户要能一眼看出图表覆盖
   * 的是哪一段。预设只是快捷方式，不是另一套显示。 */
  function renderRangeText() {
    var text = rd.formatRange(state.from, state.to);
    $('f-range-text').textContent = text || '—';
    $('f-range').setAttribute('aria-label', '选择日期区间，当前 ' + (text || '未选择'));
  }

  /* syncPresets 让预设按钮的按下态跟着**当前区间**走。
   *
   * 不是"state.window == 预设名"：区间是唯一真源，预设由区间反推
   * （matchPreset）。手选出一个正好等于 7 天的区间时，"7 天"按钮自然按下。 */
  function syncPresets() {
    var hit = rd.matchPreset(state.from, state.to, today());
    Array.prototype.forEach.call(document.querySelectorAll('.preset'), function (b) {
      b.setAttribute('aria-pressed', b.dataset.window === hit ? 'true' : 'false');
    });
  }

  function buildQuery() {
    var p = new URLSearchParams();
    /* 命中预设 → 发语义 window（后端对四个预设与"同区间的 custom"完全等价，
     * 见 internal/web/window_test.go）；否则发 custom + 两个日期。
     *
     * 反过来为什么不一律发 custom：那样后端无法区分"用户选了 7 天"和"用户手选
     * 了恰好 7 天"，响应里的 window 字段会永远是 custom —— 那是对外契约。 */
    var hit = rd.matchPreset(state.from, state.to, today());
    if (hit) {
      p.set('window', hit);
    } else {
      p.set('window', 'custom');
      p.set('from', state.from);
      p.set('to', state.to);
    }
    if (state.project) { p.set('project', state.project); }
    if (state.provider) { p.set('provider', state.provider); }
    if (state.model) { p.set('model', state.model); }
    return p.toString();
  }

  /* 导出链接的查询串：**钉死具体日期**，不发 window=7d 这种相对窗口。
   *
   * 相对窗口是**按请求时刻**解析的 —— 页面 23:59 打开、00:01 点导出，区间
   * 整个平移一天，**屏幕上的数字和文件里的数字对不上**。custom 的 from/to
   * 是绝对日期，两边必然一致；同一个链接也永远出同一份文件（可复现、可脚本化）。
   */
  function buildExportQuery() {
    var p = new URLSearchParams();
    p.set('window', 'custom');
    p.set('from', state.from);
    p.set('to', state.to);
    if (state.project) { p.set('project', state.project); }
    if (state.provider) { p.set('provider', state.provider); }
    if (state.model) { p.set('model', state.model); }
    return p.toString();
  }

  /* updateExportLinks 刷新两个导出按钮的 href。
   *
   * **在 render() 里写，不在点击时现算**：用户改完筛选、新响应还没回来就点
   * 导出的话，现算的 href 已经是新筛选，而屏幕还是旧的那一屏 → 导出的数字
   * 和屏幕对不上。render() 是"这一屏数据落地"的时刻，在这里写 href，链接
   * 就一定对应**屏幕上正在显示的那一屏**。
   *
   * 没有数据时**摘掉 href**（`<a>` 没有 href 就不是链接，点不动），并用
   * aria-disabled 让它看起来是灰的。
   *
   * 判据是**那个数组是不是空的**，不是"有没有用量"：桶的骨架永远是满的
   * （筛到没数据时是 7 个零桶，与趋势的「表格视图」逐行一致）→ 按桶导出
   * 照样可用，导出的就是那张零值表；会话数组空了 → 按会话导出置灰。
   */
  function updateExportLinks(data) {
    var q = buildExportQuery();
    var links = [
      { el: $('export-buckets'), by: 'bucket', rows: (data.buckets || []).length },
      { el: $('export-sessions'), by: 'session', rows: (data.sessions || []).length }
    ];
    links.forEach(function (l) {
      if (!l.el) { return; }
      if (l.rows > 0) {
        l.el.href = '/api/stats/export?by=' + l.by + '&' + q;
        l.el.removeAttribute('aria-disabled');
      } else {
        l.el.removeAttribute('href');
        l.el.setAttribute('aria-disabled', 'true');
      }
    });
  }

  /* ------------------------------------------------------------------ */
  /* 日历弹层                                                             */
  /* ------------------------------------------------------------------ */

  /* 弹层状态：草稿与生效区间**分开**。
   *
   * 草稿 = 用户在弹层里正在选的东西，只有点「确定」才写回 state.from/to。
   * 取消 / Esc / 点外面 = 整个丢弃，生效区间一个字都不动。 */
  var pop = {
    open: false,
    viewMonth: '',   /* 左边那个月 'YYYY-MM' */
    draftFrom: '',
    draftTo: '',
    picking: 'from', /* 'from' → 正在选起点；'to' → 正在选终点；'done' → 两端都定了 */
    hover: ''        /* 悬停的日期（预览用） */
  };

  /* narrowScreen 判定是否单月视图。
   *
   * 双月在 <640px 下每格不足 24px，触控目标过小 → 单月，翻页步长也跟着变。 */
  function narrowScreen() {
    return !!(window.matchMedia && window.matchMedia('(max-width: 640px)').matches);
  }

  /* monthsShown 返回当前显示的月份（宽屏 2 个，窄屏 1 个）。 */
  function monthsShown() {
    var step = narrowScreen() ? 1 : 2;
    var out = [];
    for (var i = 0; i < step; i++) { out.push(rd.addMonths(pop.viewMonth, i)); }
    return out;
  }

  /* openPop 打开日历弹层。
   *
   * 草稿 = 当前生效区间；视图定位到区间两端里较早的那个月（见下）。 */
  function openPop() {
    pop.draftFrom = state.from;
    pop.draftTo = state.to;
    pop.picking = 'from';
    pop.hover = '';
    /* 视图左月 = 区间两端里**较早**的那个月 → 终点一定落在视野里
     * （区间最多跨 3 个月，跨 3 个月时终点仍可能在视野外 → 那时才出现
     * 「跳到终点」按钮）。 */
    var m1 = rd.monthOf(state.from);
    var m2 = rd.monthOf(state.to);
    pop.viewMonth = (m1 && m2 && m1 <= m2) ? m1 : (m1 || m2 || rd.monthOf(today()));
    pop.open = true;
    $('range-pop').hidden = false;
    $('f-range').setAttribute('aria-expanded', 'true');
    renderPop();
    /* 焦点进弹层：落在**起点**那一格（用户接着改的多半是起点）；
     * 起点不可见/不存在时退到第一个可选的日子。 */
    var anchor = $('range-pop').querySelector('.range-day[data-date="' + pop.draftFrom + '"]');
    if (!anchor) { anchor = $('range-pop').querySelector('.range-day:not(:disabled)'); }
    if (anchor) { anchor.focus(); }
  }

  /* closePop 关闭弹层并**丢弃草稿**（生效区间不动）。
   *
   * restoreFocus 为真时把焦点还给区间框 —— Esc 关闭后焦点不能丢在已销毁的
   * 弹层里（那样键盘用户就"消失"了）。 */
  function closePop(restoreFocus) {
    pop.open = false;
    pop.draftFrom = '';
    pop.draftTo = '';
    pop.hover = '';
    $('range-pop').hidden = true;
    $('f-range').setAttribute('aria-expanded', 'false');
    if (restoreFocus) { $('f-range').focus(); }
  }

  /* applyDraft 把草稿写回生效区间并取数（点「确定」）。 */
  function applyDraft() {
    if (!pop.draftFrom || !pop.draftTo) { return; }
    state.from = pop.draftFrom;
    state.to = pop.draftTo;
    closePop(false);
    renderRangeText();
    syncPresets();
    load();
  }

  /* renderPop 重建弹层内容（月份标题 + 日历网格 + 提示行）。 */
  function renderPop() {
    /* 重建 DOM 会把焦点丢到 body —— 先记住焦点在哪一天，重建后放回去
     * （键盘用户点完一个日期还要继续 Tab / 方向键）。 */
    var focusedDate = '';
    var act = document.activeElement;
    if (act && act.getAttribute && act.getAttribute('data-date')) {
      focusedDate = act.getAttribute('data-date');
    }

    var months = monthsShown();

    var heads = $('range-months');
    heads.textContent = '';
    months.forEach(function (m) {
      heads.appendChild(el('div', 'range-month', rd.monthLabel(m)));
    });

    var host = $('range-grids');
    host.textContent = '';
    months.forEach(function (m) {
      host.appendChild(renderMonth(m));
    });

    /* 「跳到终点」：终点不在可见月份里时才出现（保留期 90 天，区间最长能跨
     * 3 个月，双月视图装不下两端）。 */
    var jump = $('range-jump');
    var visible = months.indexOf(rd.monthOf(pop.draftTo)) >= 0;
    jump.hidden = visible || !pop.draftTo;
    if (!jump.hidden) { jump.textContent = '跳到终点'; }

    $('range-hint').textContent = popHint();
    paintDays();

    if (focusedDate) {
      var again = $('range-pop').querySelector('.range-day[data-date="' + focusedDate + '"]');
      if (again) { again.focus(); }
    }
  }

  /* popHint 提示行：告诉用户现在在选哪一端，以及可选范围。 */
  function popHint() {
    var t = today();
    var earliest = rd.earliestDay(t);
    if (pop.picking === 'from') { return '选起始日期 · 最早 ' + earliest; }
    if (pop.picking === 'to') { return '选结束日期 · 最晚 ' + t; }
    return '最早可选 ' + earliest + ' · 最晚 ' + t;
  }

  /* renderMonth 渲染一个月的日历网格。
   *
   * 每个日子是一个 button（带 data-date / aria-label），越界的日子 disabled
   * —— 直接不可点，而不是点了再报错。 */
  function renderMonth(monthStr) {
    var cal = el('div', 'range-cal');
    ['一', '二', '三', '四', '五', '六', '日'].forEach(function (d) {
      cal.appendChild(el('div', 'range-dow', d));
    });
    var t = today();
    rd.monthGrid(monthStr).forEach(function (cell) {
      var date = cell.date;
      /* 补白格（不属于本月的那些日子）只是**占位**：不显示数字、不可点、
       * 对辅助技术隐藏。
       *
       * 为什么不可点：双月并排时，补白格会让同一个日子在两个网格里各出现
       * 一次（"12-01" 既在 11 月网格的末尾、也在 12 月网格的开头）—— 点哪
       * 一个说不清，键盘用户还会 Tab 到两份重复的日子。要选上个月最后一天，
       * 翻页就是了。 */
      if (!cell.inMonth) {
        var pad = el('button', 'range-day');
        pad.type = 'button';
        pad.disabled = true;
        pad.setAttribute('aria-hidden', 'true');
        cal.appendChild(pad);
        return;
      }
      var day = el('button', 'range-day', String(Number(date.slice(8, 10))));
      day.type = 'button';
      day.setAttribute('data-date', date);
      var parts = date.split('-');
      day.setAttribute('aria-label',
        parts[0] + '年' + Number(parts[1]) + '月' + Number(parts[2]) + '日');
      if (!rd.isSelectable(date, t)) {
        day.disabled = true;
      } else {
        day.addEventListener('click', onDayClick);
        day.addEventListener('mouseenter', onDayHover);
        day.addEventListener('mouseleave', onDayLeave);
      }
      cal.appendChild(day);
    });
    return cal;
  }

  /* paintDays 只改日期格的**高亮状态**，不重建 DOM。
   *
   * 为什么：重建会把鼠标底下的元素换掉，mouseleave 永远不再触发 → 悬停预览
   * 会"卡"在最后一次 hover 的区间上。 */
  function paintDays() {
    var t = today();
    var cells = document.querySelectorAll('#range-grids .range-day');
    Array.prototype.forEach.call(cells, function (day) {
      var date = day.getAttribute('data-date');
      day.className = 'range-day';
      if (date === pop.draftFrom) {
        /* 起点 = 实心，终点 = 描边 —— 形状也区分，不只靠颜色 */
        day.classList.add('edge', 'from');
        day.setAttribute('aria-selected', 'true');
      } else if (date === pop.draftTo) {
        day.classList.add('edge', 'to');
        day.setAttribute('aria-selected', 'true');
      } else {
        day.removeAttribute('aria-selected');
        if (pop.draftFrom && pop.draftTo && date > pop.draftFrom && date < pop.draftTo) {
          day.classList.add('in-range');
        } else if (pop.picking === 'to' && pop.draftFrom && pop.hover) {
          /* 还没点终点：预览"起点 → 悬停日"这一段 */
          var lo = pop.hover < pop.draftFrom ? pop.hover : pop.draftFrom;
          var hi = pop.hover < pop.draftFrom ? pop.draftFrom : pop.hover;
          if (date > lo && date < hi) { day.classList.add('preview'); }
        }
      }
      if (date === t) { day.classList.add('today'); }
    });
  }

  /* onDayClick 选一个日子。
   *
   * 第一次点 = 起点，第二次点 = 终点；**终点早于起点时自动交换** —— 用户点错
   * 顺序不是在表达"我要一个非法区间"，交换比报错好（design D7）。 */
  function onDayClick(e) {
    var date = e.currentTarget.getAttribute('data-date');
    if (pop.picking === 'from') {
      pop.draftFrom = date;
      pop.picking = 'to';
      pop.hover = '';
    } else if (date < pop.draftFrom) {
      pop.draftTo = pop.draftFrom;
      pop.draftFrom = date;
      pop.picking = 'done';
    } else {
      pop.draftTo = date;
      pop.picking = 'done';
    }
    renderPop();
  }

  function onDayHover(e) {
    var date = e.currentTarget.getAttribute('data-date');
    if (pop.hover === date) { return; }
    pop.hover = date;
    paintDays();
  }

  function onDayLeave() {
    if (!pop.hover) { return; }
    pop.hover = '';
    paintDays();
  }

  /* shiftView 翻页：一次翻 2 个月（宽屏）/ 1 个月（窄屏），保持并排的两个月连续。 */
  function shiftView(n) {
    var step = narrowScreen() ? 1 : 2;
    pop.viewMonth = rd.addMonths(pop.viewMonth, n * step);
    renderPop();
  }

  /* onTodayClick 「今天」：跳到今天所在月，并把今天当作当前待选端。 */
  function onTodayClick() {
    var t = today();
    pop.viewMonth = rd.monthOf(t);
    if (pop.picking === 'from') {
      pop.draftFrom = t;
      pop.picking = 'to';
    } else if (t < pop.draftFrom) {
      pop.draftTo = pop.draftFrom;
      pop.draftFrom = t;
      pop.picking = 'done';
    } else {
      pop.draftTo = t;
      pop.picking = 'done';
    }
    renderPop();
  }

  /* onJumpClick 「跳到终点」：把视图挪到终点所在月。 */
  function onJumpClick() {
    if (!pop.draftTo) { return; }
    pop.viewMonth = rd.monthOf(pop.draftTo);
    renderPop();
  }

  function load() {
    /* 区间不合法时**不发请求**：就地提示，等用户改对。
     * 这一层挡在所有取数入口（刷新 / 切回视图 / 改筛选）前面 —— 否则点一下
     * 「刷新」就会把一个注定 400 的区间打出去。 */
    var msg = validateRange(state.from, state.to);
    setRangeMsg(msg);
    if (msg) { return; }
    /* 取消在途请求：窗口 / 筛选变了以后，迟到的旧响应不得覆盖当前视图 */
    if (inflight) { inflight.abort(); }
    var ctrl = new AbortController();
    inflight = ctrl;
    $('content').classList.add('loading');

    fetch('/api/stats?' + buildQuery(), { signal: ctrl.signal, credentials: 'same-origin' })
      .then(function (r) {
        if (!r.ok) {
          return r.json().catch(function () { return {}; }).then(function (j) {
            throw new Error(j.error || ('HTTP ' + r.status));
          });
        }
        return r.json();
      })
      .then(function (data) {
        if (ctrl.signal.aborted) { return; }
        state.data = data;
        render(data);
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') { return; }
        showError(err && err.message ? err.message : String(err));
      })
      .then(function () {
        if (inflight === ctrl) {
          inflight = null;
          $('content').classList.remove('loading');
        }
      });
  }

  function showError(msg) {
    var box = $('sessions');
    box.textContent = '';
    box.appendChild(el('div', 'empty', '加载失败：' + msg));
  }

  /* ------------------------------------------------------------------ */
  /* 渲染                                                                 */
  /* ------------------------------------------------------------------ */

  function render(data) {
    renderKpis(data);
    renderLegend();
    renderTrend(data);
    renderTrendTable(data);
    renderShare('share-project', data.projects);
    renderShare('share-provider', data.providers);
    renderShare('share-model', data.models);
    renderSessions(data);
    updateExportLinks(data);
    /* 更新时间藏进「刷新」按钮的 title：悬停可见，不占版面。
     * 没有数据时不留空 title —— 空属性会让浏览器弹一个空白提示框。 */
    var refreshBtn = $('refresh');
    if (data.generated_at) {
      refreshBtn.title = '更新于 ' + fmtTime(data.generated_at);
    } else {
      refreshBtn.removeAttribute('title');
    }
  }

  function renderKpis(data) {
    var host = $('kpis');
    host.textContent = '';
    var t = data.totals || {};
    var cards = [
      { label: '总词元', value: uf.fmtCompact(uf.totalTokens(t)), hero: true },
      { label: '输入词元', value: uf.fmtCompact(t.input) },
      { label: '输出词元', value: uf.fmtCompact(t.output) },
      { label: '缓存写入', value: uf.fmtCompact(t.cache_creation) },
      { label: '缓存读取', value: uf.fmtCompact(t.cache_read) },
      /* 缓存占比放在「缓存读取」之后 —— 缓存相关的卡聚在一起，读起来连贯。
       * 它不是 hero（那是"总词元"）：占比是派生指标，不该抢主位。 */
      { label: '缓存占比', value: uf.cacheRatioText(t) },
      { label: '会话数', value: fmtInt(t.sessions) }
    ];
    cards.forEach(function (c) {
      var card = el('div', 'kpi' + (c.hero ? ' hero' : ''));
      card.appendChild(el('div', 'label', c.label));
      card.appendChild(el('div', 'value', c.value));
      host.appendChild(card);
    });
  }

  function renderLegend() {
    var host = $('legend');
    host.textContent = '';
    SERIES.forEach(function (s) {
      var item = el('span', 'item');
      var sw = el('span', 'swatch');
      sw.style.background = s.color;
      item.appendChild(sw);
      item.appendChild(el('span', null, s.label));
      host.appendChild(item);
    });
  }

  /* ---------------- 趋势图（词元堆叠柱，单轴） ----------------------- */

  var MIN_SEG = 1;        /* 段高下限（px）：有量就至少 1px */
  var PAD = { l: 62, r: 14, t: 22, b: 26 };
  var PLOT_H = 230;       /* 绘图区高度 */

  function renderTrend(data) {
    var host = $('trend');
    host.textContent = '';
    var buckets = data.buckets || [];
    var totals = data.totals || {};

    if (!buckets.length || !totals.sessions) {
      host.appendChild(el('div', 'empty', '该窗口内没有用量'));
      return;
    }

    var W = Math.max(320, host.clientWidth || 640);
    var plotTop = PAD.t;
    var plotBottom = plotTop + PLOT_H;
    var xAxisY = plotBottom;
    var H = xAxisY + PAD.b;

    var plotW = W - PAD.l - PAD.r;
    var n = buckets.length;
    var band = plotW / n;
    var barW = Math.max(3, Math.min(24, band * 0.62));
    var center = function (i) { return PAD.l + band * (i + 0.5); };

    /* 轴上限 */
    var maxTok = 0;
    buckets.forEach(function (b) {
      var tt = uf.totalTokens(b);
      if (tt > maxTok) { maxTok = tt; }
    });
    if (maxTok <= 0) { maxTok = 1; }

    var root = svg('svg', {
      width: W, height: H, viewBox: '0 0 ' + W + ' ' + H,
      role: 'img', 'aria-label': '用量趋势图'
    });

    /* --- 网格 + 左轴（词元）刻度 --- */
    drawPanel(root, PAD.l, plotTop, plotW, PLOT_H, maxTok, function (v) { return uf.fmtCompact(v); });
    /* --- 轴标题：这根轴量的是什么 --- */
    var lt = svg('text', { x: PAD.l - 8, y: PAD.t - 8, 'text-anchor': 'start', class: 'axis-title' });
    lt.textContent = '词元';
    root.appendChild(lt);

    /* --- 堆叠柱：每根柱一个 <g class="bar">，命中区是整根柱 --- */
    var barGroups = [];
    buckets.forEach(function (b, i) {
      var x = center(i) - barW / 2;
      var cursor = plotBottom;
      var g = svg('g', { class: 'bar' });
      var segs = SERIES.filter(function (s) { return (b[s.key] || 0) > 0; });
      var top = plotBottom;

      /* --- 每段的绘制高度 ---
       *
       * 真高 = (值 / 轴上限) × 绘图区高。真高不足 1px 的段（大盘子压小盘子：
       * 缓存读取动辄上亿，输入/输出只有几千）**画出来只有一根发丝** → 读者
       * 扫一眼会以为那天没有这项用量（tooltip 里其实有）。
       * 实测：缓存读取 1.46 亿、输出 83 万的那根柱子里，输出段真高 0.82px。
       *
       * 所以：**有量就至少 1px**（MIN_SEG）。补齐带来的增量**从最大段借回来**
       * —— 否则柱子的总高会超过真值（柱子比轴高、顶出绘图区）。借走的量不会
       * 把最大段压到 1px 以下；真借不动时（所有段都 ~1px，说明这根柱子在整张
       * 图里微不足道）就让它略高于真值。
       */
      var hs = segs.map(function (s) {
        return Math.max((b[s.key] || 0) / maxTok * PLOT_H, MIN_SEG);
      });
      var trueH = 0;
      segs.forEach(function (s) { trueH += (b[s.key] || 0) / maxTok * PLOT_H; });
      var borrowed = hs.reduce(function (a, h) { return a + h; }, 0) - trueH;
      if (borrowed > 0 && hs.length) {
        var big = 0;
        for (var k = 1; k < hs.length; k++) { if (hs[k] > hs[big]) { big = k; } }
        hs[big] = Math.max(MIN_SEG, hs[big] - borrowed);
      }

      segs.forEach(function (s, si) {
        var h = hs[si];
        var segTop = cursor - h;
        /* 段与段之间**不留缝**：各段严丝合缝地摞上去，靠颜色分界。
         *
         * 以前留 2px 的表面缝，但缝是从**段自己的高度**里扣的 → 真高不足 2px
         * 的段被整个吃掉、渲染成 0 高度（那一项彻底不画）。现在不留缝了，段高
         * 就是它自己的高度（不足 1px 的由上面的下限抬到 1px，增量从最大段借）。 */
        var bottom = cursor;
        var isTop = si === segs.length - 1;
        var rect = isTop
          ? roundedTopPath(x, segTop, barW, Math.max(0, bottom - segTop), 4)
          : svg('rect', { x: x, y: segTop, width: barW, height: Math.max(0, bottom - segTop) });
        if (isTop) {
          g.appendChild(svg('path', { d: rect, fill: s.color, class: 'seg' }));
        } else {
          rect.setAttribute('fill', s.color);
          rect.setAttribute('class', 'seg');
          g.appendChild(rect);
        }
        cursor = segTop;
        top = segTop;
      });
      barGroups.push(g);

      /* 命中区：覆盖**整根柱子**的堆叠范围（柱顶 → 基线），而不是某一段。
       *
       * 以前是每段各挂一个 tooltip（attachSegTip），悬停必须精确落到那一小段 ——
       * 而缓存读取常常占掉整根柱子的 95%，输入段被压成 2px 的缝，根本点不着。
       * 现在悬停柱子任意位置都给出该桶的**全部**明细。
       *
       * 命中区是**整条 band**（比柱子宽、覆盖整列）—— 指针不必精确落在柱子上，
       * 柱很矮时也照样点得着（以前要 12px 最小高度就是因为柱可能很矮）。
       */
      var hit = svg('rect', {
        x: center(i) - band / 2, y: plotTop, width: band,
        height: plotBottom - plotTop, class: 'hit', tabindex: '0'
      });
      hit.addEventListener('pointerenter', function (e) {
        g.classList.add('hot');
        showTip(e, b.label || b.bucket_iso, bucketRows(b));
      });
      hit.addEventListener('pointermove', moveTip);
      hit.addEventListener('pointerleave', function () {
        g.classList.remove('hot');
        hideTip();
      });
      g.appendChild(hit);
      root.appendChild(g);
    });

    /* --- x 轴 --- */
    root.appendChild(svg('line', {
      x1: PAD.l, y1: xAxisY, x2: PAD.l + plotW, y2: xAxisY,
      stroke: 'var(--axis)', 'stroke-width': 1
    }));
    /* --- x 轴刻度 ---
     *
     *   - **小时桶**（今日 / 昨日）：**逐小时全部标出**，标签只写小时数。
     *     以前是按"每 N 个标一个"抽稀的（24 个小时只画出 13 个刻度），
     *     想看清某个钟点的用量得在脑子里做插值 —— 而"这个钟点有没有用量"
     *     恰恰是看小时趋势时最常问的问题。
     *   - **日桶**（7d / 30d / 90d）：保持抽稀 —— 30 个刻度全画会挤成一团。
     *
     * 窄屏时 24 个刻度也会互相压字（每个标签至少 ~20px）→ 小时轴退回收稀。
     */
    var hourAxis = /^\d{2}:00\*?$/.test(buckets[0].label || '');
    var step = hourAxis
      ? (plotW / n >= 20 ? 1 : 2)
      : Math.max(1, Math.ceil(n / Math.max(2, Math.floor(plotW / 62))));
    buckets.forEach(function (b, i) {
      if (i % step !== 0 && i !== n - 1) { return; }
      var t = svg('text', {
        x: center(i), y: xAxisY + 16, 'text-anchor': 'middle', class: 'tick'
      });
      t.textContent = hourAxis ? hourTick(b.label) : (b.label || '');
      root.appendChild(t);
    });

    host.appendChild(root);
  }

  /* hourTick 把小时桶标签压成"只写小时"：'17:00' → '17'、'17:00*' → '17*'。
   *
   * 分钟在小时轴上是纯噪音（24 个刻度一行，全是 ":00"）。当前小时的 "*"
   * 保留 —— 它是"这一格还在进行中"的唯一视觉标记（tooltip 里也有）。
   */
  function hourTick(label) {
    return (label || '').replace(/^(\d{2}):00/, '$1');
  }

  /* roundedTopPath 生成"顶端 4px 圆角、底端方角"的柱形路径。 */
  function roundedTopPath(x, y, w, h, r) {
    if (h <= 0) { return ''; }
    var rr = Math.min(r, w / 2, h);
    return 'M' + x + ' ' + (y + h) +
      ' L' + x + ' ' + (y + rr) +
      ' Q' + x + ' ' + y + ' ' + (x + rr) + ' ' + y +
      ' L' + (x + w - rr) + ' ' + y +
      ' Q' + (x + w) + ' ' + y + ' ' + (x + w) + ' ' + (y + rr) +
      ' L' + (x + w) + ' ' + (y + h) + ' Z';
  }

  /* drawPanel 画一个面板的网格线、基线与 y 轴刻度（左轴）。 */
  function drawPanel(root, x, y, w, h, max, fmt) {
    [0, 0.5, 1].forEach(function (frac) {
      var gy = y + h - frac * h;
      root.appendChild(svg('line', {
        x1: x, y1: gy, x2: x + w, y2: gy,
        stroke: frac === 0 ? 'var(--axis)' : 'var(--grid)', 'stroke-width': 1
      }));
      var t = svg('text', {
        x: x - 8, y: gy + 4, 'text-anchor': 'end', class: 'tick'
      });
      t.textContent = fmt(max * frac);
      root.appendChild(t);
    });
  }

  /* bucketRows 返回一个时间桶的**全部**明细（tooltip 用）。
   *
   * 一次给全：悬停整根柱（不必精确落到某一段）就能看到 输入 / 输出 / 缓存写入 /
   * 缓存读取 / 总词元 / 会话数 —— dataviz 的 "One tooltip, every series"。
   *
   * 排版约定（usage-custom-range-tooltip §D6/D7）：
   *   - **总词元置顶**：它是这一桶的主数，读者就是为它悬停的
   *   - **零值行整行不渲染**（四个分项 + 会话数）：0 行占位只会让气泡变长
   *   - 整桶全 0（总词元与分项与会话数都是 0）→ 退化成一行「无用量」占位；
   *     一行都不渲染的话气泡里只剩日期标题，看起来像坏了
   *
   * 分项值走 fmtCompact（进位）—— 原来用 fmtInt 给的是原始数字
   * （"145,643,278"），而同一张气泡里的"总词元"是 "151M"，两种写法
   * 并排看着别扭；而且原始数字把气泡撑得很宽。
   */
  function bucketRows(b) {
    var total = uf.totalTokens(b);
    var sessions = b.sessions || 0;

    if (total === 0 && sessions === 0) {
      return [{ placeholder: true, name: '无用量' }];
    }

    var rows = [{ value: uf.fmtCompact(total), name: '总词元', strong: true }];
    /* 缓存占比：紧跟总量之后 —— 读者先看"总量多少"和"其中多少是缓存"，
     * 再看构成明细。
     *
     * **它不参与"零值行整行不渲染"**：各分项是"某一类词元的计数"，为 0 就
     * 没有意义；缓存占比是**派生指标**，省略它就回到了"读者自己拿两个数做
     * 除法"的老问题。（整桶全 0 的情形在上面已经走 placeholder 分支了。）
     */
    rows.push({ value: uf.cacheRatioText(b), name: '缓存占比' });
    SERIES.forEach(function (s) {
      var v = b[s.key] || 0;
      if (v > 0) {
        rows.push({ color: s.color, value: uf.fmtCompact(v), name: s.label });
      }
    });
    /* 会话数与词元是两个独立的量（词元按 m.captured_at 归桶、会话数按
     * s.started_at 归桶）—— 某桶有词元但会话数为 0 完全可能（跨天 session），
     * 那种情况这一行不渲染是对的。 */
    if (sessions > 0) {
      rows.push({ value: fmtInt(sessions), name: '会话数' });
    }
    return rows;
  }

  /* ---------------- 趋势的表格视图（浅色模式对比度 relief） ------------- */

  function renderTrendTable(data) {
    var host = $('trend-table');
    host.textContent = '';
    var buckets = data.buckets || [];
    if (!buckets.length) { return; }

    var table = el('table');
    var thead = el('thead');
    var hr = el('tr');
    ['时间', '会话', '输入', '输出', '缓存写入', '缓存读取', '总词元', '缓存占比'].forEach(function (h, i) {
      var th = el('th', i >= 1 ? 'num' : null, h);
      hr.appendChild(th);
    });
    thead.appendChild(hr);
    table.appendChild(thead);

    var tbody = el('tbody');
    buckets.forEach(function (b) {
      var tr = el('tr');
      tr.appendChild(el('td', null, b.label || b.bucket_iso));
      tr.appendChild(el('td', 'num', fmtInt(b.sessions)));
      tr.appendChild(el('td', 'num', fmtInt(b.input)));
      tr.appendChild(el('td', 'num', fmtInt(b.output)));
      tr.appendChild(el('td', 'num', fmtInt(b.cache_creation)));
      tr.appendChild(el('td', 'num', fmtInt(b.cache_read)));
      tr.appendChild(el('td', 'num', fmtInt(uf.totalTokens(b))));
      tr.appendChild(el('td', 'num', uf.cacheRatioText(b)));
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    host.appendChild(table);
  }

  /* ---------------- 占比图（横向条形，单系列） ------------------------- */

  function renderShare(hostId, rows) {
    var host = $(hostId);
    host.textContent = '';
    if (!rows || !rows.length) {
      host.appendChild(el('div', 'empty', '暂无数据'));
      return;
    }

    var W = Math.max(240, host.clientWidth || 300);
    var rowsShown = rows.slice(0, 8);
    var rowH = 30, barH = 14;
    /* 名称列要放得下模型名（"MiniMax-M3.1-Flash[1m]" 22 字符），
     * 否则两个不同 model 截断后看起来像同一个。 */
    var labelW = Math.max(96, Math.min(200, Math.round(W * 0.42)));
    var valueW = 72;
    var plotW = Math.max(40, W - labelW - valueW);
    var H = rowsShown.length * rowH + 6;

    var root = svg('svg', {
      width: W, height: H, viewBox: '0 0 ' + W + ' ' + H,
      role: 'img', 'aria-label': '占比条形图'
    });

    var maxTokens = 0;
    rowsShown.forEach(function (r) { if (r.tokens > maxTokens) { maxTokens = r.tokens; } });
    if (maxTokens <= 0) { maxTokens = 1; }

    rowsShown.forEach(function (r, i) {
      var y = i * rowH + 4;
      var barY = y + (rowH - barH) / 2 - 4;

      /* 名称（文本用 ink 色，不用数据色） */
      var name = svg('text', { x: 0, y: barY + barH - 2, class: 'tick' });
      name.setAttribute('fill', 'var(--text-secondary)');
      name.textContent = truncate(r.name, Math.floor((labelW - 6) / 6.3));
      var title = svg('title');
      title.textContent = r.name;
      name.appendChild(title);
      root.appendChild(name);

      /* 条形：单系列 → 统一用槽位 1 的颜色 */
      var w = Math.max(2, (r.tokens / maxTokens) * plotW);
      var rect = svg('rect', {
        x: labelW, y: barY, width: w, height: barH, rx: 4, ry: 4,
        fill: 'var(--series-1)', class: 'seg'
      });
      root.appendChild(rect);

      /* 末端直接标数值（relief：浅色模式下颜色对比度不足，靠可见标签） */
      var val = svg('text', {
        x: labelW + plotW + 6, y: barY + barH - 2, class: 'tick'
      });
      val.setAttribute('fill', 'var(--text-secondary)');
      val.textContent = uf.fmtPct(r.token_share);
      root.appendChild(val);

      var hit = svg('rect', {
        x: 0, y: y - 2, width: W, height: rowH, fill: 'transparent', class: 'hit', tabindex: '0'
      });
      hit.addEventListener('pointerenter', function (e) {
        showTip(e, r.name, [
          { color: 'var(--series-1)', value: uf.fmtCompact(r.tokens), name: '词元' },
          { value: uf.fmtPct(r.token_share), name: '词元占比' }
        ]);
      });
      hit.addEventListener('pointermove', moveTip);
      hit.addEventListener('pointerleave', hideTip);
      root.appendChild(hit);
    });

    host.appendChild(root);

    if (rows.length > rowsShown.length) {
      host.appendChild(el('div', 'empty', '另有 ' + (rows.length - rowsShown.length) + ' 项未显示（明细见会话表）'));
    }
  }

  function truncate(s, n) {
    s = String(s === null || s === undefined ? '' : s);
    if (n <= 1) { return s; }
    return s.length > n ? s.slice(0, n - 1) + '…' : s;
  }

  /* ---------------- 会话明细表 ---------------------------------------- */

  function renderSessions(data) {
    var host = $('sessions');
    host.textContent = '';
    var rows = data.sessions || [];
    if (!rows.length) {
      host.appendChild(el('div', 'empty', '该窗口内没有会话'));
      return;
    }

    var table = el('table');
    var thead = el('thead');
    var hr = el('tr');
    var cols = ['时间', '项目', '提供商', '模型', '输入', '输出', '缓存写入', '缓存读取', '缓存占比'];
    cols.forEach(function (h, i) {
      hr.appendChild(el('th', i >= 4 ? 'num' : null, h));
    });
    thead.appendChild(hr);
    table.appendChild(thead);

    var tbody = el('tbody');
    rows.forEach(function (r) {
      var tr = el('tr');
      tr.appendChild(el('td', null, fmtTime(r.started_at)));
      tr.appendChild(el('td', null, r.project));
      tr.appendChild(el('td', null, r.provider));
      tr.appendChild(el('td', null, r.model));
      tr.appendChild(el('td', 'num', fmtInt(r.input)));
      tr.appendChild(el('td', 'num', fmtInt(r.output)));
      tr.appendChild(el('td', 'num', fmtInt(r.cache_creation)));
      tr.appendChild(el('td', 'num', fmtInt(r.cache_read)));
      tr.appendChild(el('td', 'num', uf.cacheRatioText(r)));
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    host.appendChild(table);
  }

  /* ------------------------------------------------------------------ */
  /* 事件绑定                                                             */
  /* ------------------------------------------------------------------ */

  /* applyWindow 点预设：**立即生效**，并把该预设对应的具体日期填进区间框。
   *
   * 预设不是"另一种模式"，而是区间框的快捷方式 —— 点完框里立刻能看出这段
   * 区间是哪几天（"7 天"到底是哪 7 天，不用猜）。 */
  function applyWindow(w) {
    var r = rd.resolvePreset(w, today());
    if (!r) { return; }
    state.from = r.from;
    state.to = r.to;
    closePop(false);
    setRangeMsg('');
    renderRangeText();
    syncPresets();
    load();
  }

  /* syncClear 让清空按钮的显隐跟着输入框的内容走：空的时候没有按钮可点。 */
  function syncClear(input) {
    var btn = document.querySelector('.clear[data-clear-for="' + input.id + '"]');
    if (btn) { btn.hidden = !input.value; }
  }

  function bind() {
    /* 初始区间 = 7 天（与后端的默认窗口一致）。
     *
     * 先算出来再渲染：区间框里第一眼就该有一段具体日期，而不是一个空的框。 */
    var init = rd.resolvePreset('7d', today());
    state.from = init.from;
    state.to = init.to;
    renderRangeText();
    syncPresets();

    Array.prototype.forEach.call(document.querySelectorAll('.preset'), function (b) {
      b.addEventListener('click', function () { applyWindow(b.dataset.window); });
    });

    /* 区间框：点开 / 收起日历弹层 */
    $('f-range').addEventListener('click', function () {
      if (pop.open) { closePop(true); } else { openPop(); }
    });
    $('range-apply').addEventListener('click', applyDraft);
    $('range-cancel').addEventListener('click', function () { closePop(true); });
    $('range-today').addEventListener('click', onTodayClick);
    $('range-jump').addEventListener('click', onJumpClick);
    $('range-prev').addEventListener('click', function () { shiftView(-1); });
    $('range-next').addEventListener('click', function () { shiftView(1); });

    /* 点弹层外面 = 取消（丢弃草稿）。
     *
     * **必须在 capture 阶段判断**：日历格子被点后会**重建 DOM**（renderPop），
     * 重建完那个格子元素就从文档里摘掉了 —— 等 click 冒泡到 document 时
     * contains(e.target) 已经是 false → 误判成"点在弹层外面"→ 弹层自己
     * 关掉，用户刚点的那一天白点了（实测：点第一下日历，弹层就没了）。
     *
     * capture 阶段跑在目标元素的处理器**之前**，元素还在 DOM 里，判断可靠。 */
    document.addEventListener('click', function (e) {
      if (!pop.open) { return; }
      if ($('range-field').contains(e.target)) { return; }
      closePop(false);
    }, true);

    $('refresh').addEventListener('click', function () { load(); });

    FILTERS.forEach(function (f) {
      var input = $(f.id);
      var clear = document.querySelector('.clear[data-clear-for="' + f.id + '"]');

      /* cancelPending 掐掉还没触发的防抖 —— 清空与回车都要用它。 */
      function cancelPending() {
        if (timers[f.id]) { clearTimeout(timers[f.id]); timers[f.id] = null; }
      }

      input.addEventListener('input', function () {
        syncClear(input);
        cancelPending();
        timers[f.id] = setTimeout(function () {
          timers[f.id] = null;
          state[f.key] = input.value.trim();
          load();
        }, 350);
      });

      input.addEventListener('keydown', function (e) {
        if (e.key === 'Enter') {
          cancelPending();
          state[f.key] = input.value.trim();
          load();
        }
      });

      if (clear) {
        clear.addEventListener('click', function (e) {
          /* 按钮在 label 里：HTML 规范说 label 的激活行为对交互式后代是 no-op，
             这里再 preventDefault 兜一层（免得某些浏览器把点击转发给输入框）。 */
          e.preventDefault();
          cancelPending();
          input.value = '';
          state[f.key] = '';
          syncClear(input);
          input.focus();
          load();
        });
      }
    });

    $('trend-toggle').addEventListener('click', function () {
      state.trendAsTable = !state.trendAsTable;
      this.setAttribute('aria-pressed', state.trendAsTable ? 'true' : 'false');
      this.textContent = state.trendAsTable ? '图表视图' : '表格视图';
      $('trend').hidden = state.trendAsTable;
      $('trend-table').hidden = !state.trendAsTable;
    });

    window.addEventListener('resize', function () {
      if (resizeTimer) { clearTimeout(resizeTimer); }
      resizeTimer = setTimeout(function () {
        if (state.data) { render(state.data); }
        /* 窄屏 ↔ 宽屏切换时弹层显示的月份数变了（单月 ↔ 双月）→ 重渲染 */
        if (pop.open) { renderPop(); }
      }, 160);
    });

    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') {
        hideTip();
        /* Esc 关弹层并把焦点还给区间框 —— 焦点不能丢在已销毁的弹层里 */
        if (pop.open) { closePop(true); }
      }
    });
  }

  bind();

  /* 外壳接口：外壳负责切视图，这里只管"我被显示了/被藏起来了"。 */
  window.CCL = window.CCL || {};
  window.CCL.views = window.CCL.views || {};
  window.CCL.views.usage = {
    activate: function () {
      load();
    },
    deactivate: function () { /* 没有常驻定时器 */ }
  };
})();
