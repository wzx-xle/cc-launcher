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

  /* 四类 token 的系列定义。颜色按固定槽位分配（不随筛选重排）。 */
  var SERIES = [
    { key: 'input',          label: '输入',     color: 'var(--series-1)' },
    { key: 'output',         label: '输出',     color: 'var(--series-2)' },
    { key: 'cache_creation', label: '缓存写入', color: 'var(--series-3)' },
    { key: 'cache_read',     label: '缓存读取', color: 'var(--series-4)' }
  ];

  var state = {
    window: '7d',      /* today / yesterday / 7d / 30d / custom */
    from: '',          /* 仅 custom：YYYY-MM-DD（含端点的本地日历日） */
    to: '',
    project: '',
    provider: '',
    model: '',
    trendAsTable: false,
    data: null
  };

  /* 遥测数据的保留期（天）—— 必须与后端一致：
   * cmd/cc-launcher/serve.go 的 retentionDays 与 internal/web 的 retentionDays。
   * 区间含首尾两天 → 最早可选日 = 今天 - (RETENTION_DAYS - 1)。 */
  var RETENTION_DAYS = 90;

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

  /* 自定义区间的防抖计时器（两个日期框共用一个：先选起、再选止只打一次接口）。
   *
   * **必须在模块作用域** —— applyWindow（点预设）要能掐掉它。放在 bind() 闭包里
   * 的话，applyWindow 结构上就拿不到：用户选完日期 350ms 内点预设，防抖回调照样
   * 触发，把已经切好的预设窗口翻回 custom（from/to 已被清空）→ 图表是预设的数据，
   * 却没有一个预设处于按下态，还挂一条红色警告。 */
  var rangeTimer = null;

  function cancelRangePending() {
    if (rangeTimer) { clearTimeout(rangeTimer); rangeTimer = null; }
  }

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

  function trimNum(v) {
    if (v < 10) { return v.toFixed(2); }
    if (v < 100) { return v.toFixed(1); }
    return v.toFixed(0);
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

  function fmtPct(v) {
    return ((Number(v) || 0) * 100).toFixed(1) + '%';
  }

  function fmtTime(iso) {
    if (!iso) { return '—'; }
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return String(iso); }
    var p = function (n) { return (n < 10 ? '0' : '') + n; };
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) +
      ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  }

  function totalTokens(t) {
    if (!t) { return 0; }
    return (t.input || 0) + (t.output || 0) + (t.cache_creation || 0) + (t.cache_read || 0);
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

  /* ---------------- 自定义日期区间 ---------------- */

  /* dayStr 把 Date 写成**本地**日历日的 YYYY-MM-DD。
   *
   * 不能用 toISOString()：那是 UTC，本地时间在东八区的早上 8 点前会差一天
   * —— 选「今天」结果请求的是昨天。 */
  function dayStr(d) {
    var p = function (n) { return (n < 10 ? '0' : '') + n; };
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate());
  }

  function todayStr() { return dayStr(new Date()); }

  /* shiftDay 按日历日加减（setDate 自己处理跨月/跨年） */
  function shiftDay(str, days) {
    var parts = str.split('-');
    var d = new Date(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
    d.setDate(d.getDate() + days);
    return dayStr(d);
  }

  /* validateRange 返回空串（合法）或就地提示的中文说明。
   *
   * 与后端 parseCustomRange 的判据**逐条对齐**（缺参 / 起止颠倒 / 终点在未来 /
   * 超出保留期）。前端这层是为了少一次往返、提示更即时；**后端校验才是契约
   * 边界** —— 两边判据不一致时以 mismatch 为 bug，不是"前端放宽"。 */
  function validateRange(from, to) {
    if (!from || !to) { return '请选择起始日期和结束日期'; }
    if (from > to) { return '起始日期不能晚于结束日期'; }
    var today = todayStr();
    if (to > today) { return '结束日期不能晚于今天（' + today + '）'; }
    var earliest = shiftDay(today, -(RETENTION_DAYS - 1));
    if (to < earliest) {
      return '遥测数据只保留 ' + RETENTION_DAYS + ' 天，结束日期不能早于 ' + earliest;
    }
    return '';
  }

  function setRangeMsg(msg) {
    var box = $('range-msg');
    box.textContent = msg ? ('⚠ ' + msg) : '';
    box.hidden = !msg;
  }

  /* syncRangeBounds 给两个日期框写 min / max。
   *
   * min = 今天 - 89 天（保留期）、max = 今天；`to` 的 min 跟着 `from` 联动 ——
   * 选了起始日之后，结束日就不该再能选到它之前。原生控件会直接拒绝越界的输入。 */
  function syncRangeBounds() {
    var today = todayStr();
    var earliest = shiftDay(today, -(RETENTION_DAYS - 1));
    var from = $('f-from');
    var to = $('f-to');
    from.min = earliest;
    from.max = today;
    to.min = from.value || earliest;
    to.max = today;
  }

  /* syncPresets 让预设按钮的按下态跟着 state.window 走；custom 时全部取消。 */
  function syncPresets() {
    Array.prototype.forEach.call(document.querySelectorAll('.preset'), function (b) {
      b.setAttribute('aria-pressed', b.dataset.window === state.window ? 'true' : 'false');
    });
  }

  function buildQuery() {
    var p = new URLSearchParams();
    p.set('window', state.window);
    /* from / to 只在 custom 下发（后端对其它窗口一律忽略） */
    if (state.window === 'custom') {
      p.set('from', state.from);
      p.set('to', state.to);
    }
    if (state.project) { p.set('project', state.project); }
    if (state.provider) { p.set('provider', state.provider); }
    if (state.model) { p.set('model', state.model); }
    return p.toString();
  }

  function load() {
    /* 区间不合法时**不发请求**：就地提示，等用户改对。
     * 这一层挡在所有取数入口（刷新 / 切回视图 / 改筛选）前面 —— 否则点一下
     * 「刷新」就会把一个注定 400 的区间打出去。 */
    if (state.window === 'custom') {
      var msg = validateRange(state.from, state.to);
      setRangeMsg(msg);
      if (msg) { return; }
    }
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
      { label: '总词元', value: fmtCompact(totalTokens(t)), hero: true },
      { label: '输入词元', value: fmtCompact(t.input) },
      { label: '输出词元', value: fmtCompact(t.output) },
      { label: '缓存写入', value: fmtCompact(t.cache_creation) },
      { label: '缓存读取', value: fmtCompact(t.cache_read) },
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

  var GAP = 2;            /* 段与段之间的表面缝（px） */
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
      var tt = totalTokens(b);
      if (tt > maxTok) { maxTok = tt; }
    });
    if (maxTok <= 0) { maxTok = 1; }

    var root = svg('svg', {
      width: W, height: H, viewBox: '0 0 ' + W + ' ' + H,
      role: 'img', 'aria-label': '用量趋势图'
    });

    /* --- 网格 + 左轴（词元）刻度 --- */
    drawPanel(root, PAD.l, plotTop, plotW, PLOT_H, maxTok, function (v) { return fmtCompact(v); });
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
      segs.forEach(function (s, si) {
        var v = b[s.key] || 0;
        var h = (v / maxTok) * PLOT_H;
        var segTop = cursor - h;
        /* 非最底段从底部收 GAP —— 形成段间表面缝，段高不失真 */
        var bottom = cursor - (si === 0 ? 0 : GAP);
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
    var step = Math.max(1, Math.ceil(n / Math.max(2, Math.floor(plotW / 62))));
    buckets.forEach(function (b, i) {
      if (i % step !== 0 && i !== n - 1) { return; }
      var t = svg('text', {
        x: center(i), y: xAxisY + 16, 'text-anchor': 'middle', class: 'tick'
      });
      t.textContent = b.label || '';
      root.appendChild(t);
    });

    host.appendChild(root);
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
    var total = totalTokens(b);
    var sessions = b.sessions || 0;

    if (total === 0 && sessions === 0) {
      return [{ placeholder: true, name: '无用量' }];
    }

    var rows = [{ value: fmtCompact(total), name: '总词元', strong: true }];
    SERIES.forEach(function (s) {
      var v = b[s.key] || 0;
      if (v > 0) {
        rows.push({ color: s.color, value: fmtCompact(v), name: s.label });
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
    ['时间', '会话', '输入', '输出', '缓存写入', '缓存读取', '总词元'].forEach(function (h, i) {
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
      tr.appendChild(el('td', 'num', fmtInt(totalTokens(b))));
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
      val.textContent = fmtPct(r.token_share);
      root.appendChild(val);

      var hit = svg('rect', {
        x: 0, y: y - 2, width: W, height: rowH, fill: 'transparent', class: 'hit', tabindex: '0'
      });
      hit.addEventListener('pointerenter', function (e) {
        showTip(e, r.name, [
          { color: 'var(--series-1)', value: fmtCompact(r.tokens), name: '词元' },
          { value: fmtPct(r.token_share), name: '词元占比' }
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
    var cols = ['时间', '项目', '提供商', '模型', '输入', '输出', '缓存写入', '缓存读取'];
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
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    host.appendChild(table);
  }

  /* ------------------------------------------------------------------ */
  /* 事件绑定                                                             */
  /* ------------------------------------------------------------------ */

  /* applyWindow 切预设：**清空日期区间** —— 预设与自定义区间互斥，任何时刻只有
   * 一个窗口生效（后端 from/to 只在 custom 下有意义，但前端状态也要一致，
   * 否则「点预设后日期框还留着上次选的日期」会让人以为区间还在生效）。 */
  function applyWindow(w) {
    /* 掐掉还没触发的区间防抖 —— 否则它 350ms 后会把刚切好的预设翻回 custom */
    cancelRangePending();
    state.window = w;
    state.from = '';
    state.to = '';
    $('f-from').value = '';
    $('f-to').value = '';
    setRangeMsg('');
    syncRangeBounds();
    syncPresets();
    load();
  }

  /* syncClear 让清空按钮的显隐跟着输入框的内容走：空的时候没有按钮可点。 */
  function syncClear(input) {
    var btn = document.querySelector('.clear[data-clear-for="' + input.id + '"]');
    if (btn) { btn.hidden = !input.value; }
  }

  function bind() {
    Array.prototype.forEach.call(document.querySelectorAll('.preset'), function (b) {
      b.addEventListener('click', function () { applyWindow(b.dataset.window); });
    });

    /* 自定义区间：改**任一**日期 → 切到 custom（预设全部取消按下态），防抖
     * 350ms 后取数 —— 与三个筛选框同一套节奏。两个日期框共用一个计时器：
     * 先选起、再选止，只该打一次接口。 */
    function onRangeInput() {
      cancelRangePending();
      rangeTimer = setTimeout(function () {
        rangeTimer = null;
        state.window = 'custom';
        state.from = $('f-from').value;
        state.to = $('f-to').value;
        syncPresets();
        syncRangeBounds();
        load();   /* 区间不合法时 load 内部就地提示、不发请求 */
      }, 350);
    }
    ['f-from', 'f-to'].forEach(function (id) {
      var input = $(id);
      /* 原生日期控件：picker 选完既触发 input 也触发 change；两处都绑，
       * 防抖会把重复折叠成一次。 */
      input.addEventListener('input', onRangeInput);
      input.addEventListener('change', onRangeInput);
    });
    syncRangeBounds();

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
      }, 160);
    });

    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') { hideTip(); }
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
