/* ccl 控制台 —— 会话视图
 *
 * 左栏：项目列表（cwd + 会话数 + 总体积）
 * 右栏：全局会话表（勾选 / 排序 / 阈值删 / 单删）
 *
 * # 纪律（design.md §D12）
 *
 *   - 前端**不持有也不显示项目目录名** —— 只有服务端给的不透明项目 ID
 *     （目录名是编码后的绝对路径，含用户名，比脱敏后的 cwd 泄露更多）
 *   - cwd 是服务端脱敏过的 `~/...`；前端按路径风格从开头省略超长路径（左栏、右表「项目」列、筛选后的标题行共用 ellipsisPath / ellipsisPathToWidth），完整路径放 hover 提示
 *   - 删除一律**先进回收站**，不直接抹掉
 *   - 不可信数据只用 textContent（会话标题是 Claude Code 写的，可能含 HTML）
 *
 * 零框架、零构建：每个视图模块自己往 window.CCL.views 上注册。
 */
(function () {
  'use strict';

  var state = {
    sessions: [],
    projects: [],
    trash: [],
    /* selected 是选择集，key = project + '/' + id。 */
    selected: {},
    /* deleting 是正在删除中的会话（防连点重复发 DELETE）。 */
    deleting: {},
    /* projectFilter 是当前聚焦的项目 ID（空 = 全部）。 */
    projectFilter: '',
    /* sort 是当前排序键（服务端排序）。 */
    sort: 'mod_time',
    projectsDirAvailable: true,
    /* status 是状态行的内容（存在 state 里，重渲染后不丢）。 */
    status: { text: '', kind: '' }
  };

  /* renderSeq 是渲染轮次序号 —— 修跨渲染竞态。
   *
   * 迟到的旧响应会写进新一轮的界面（旧会话列表灌进新表格、旧的回收站条目
   * 覆盖新的）。每轮渲染自增序号；异步回调里比对，不是本轮的直接丢弃。
   */
  var renderSeq = 0;

  /* MAX_PRUNE_DAYS 是阈值删除允许的最大天数（10 年）—— 与服务端一致。
   *
   * **服务端才是权威**（越界一律 400、什么都不删）；这里只是提前拦一道，
   * 免得用户填个 100000 天之后才看到一个 400。
   *
   * 为什么要有上限：服务端把 days 换算成 cutoff 时会溢出，days 极大时 cutoff
   * 会落到几千年前 → **一个请求删光全部历史会话**。上限把这条路堵死。
   */
  var MAX_PRUNE_DAYS = 3650;

  /* PROJECT_COL_PX 是「项目」列的**内容**宽度（像素）—— 用来按左栏那套规则
   * 截断路径。
   *
   * **必须与 style.css 的 `.session-table .w-project` 对齐** —— 那里是 210px，
   * 减去 th/td 的左右 padding（各 10px）= 190px。**改了 CSS 就要改这里。** */
  var PROJECT_COL_PX = 190;

  /* baseCols 会话表与回收站表的**公共列**。
   *
   * **两张表必须用同一套规则** —— 「两处观感统一」要靠**同一条规则**保证，
   * 不能靠「看起来像」。
   *
   * 「项目」列的规则：
   *   - 选中某个项目时**没有**这一列 —— 条目都来自那一个项目，而标题行已经
   *     写着它的路径了 → 这一列纯重复
   *   - 「全部」视图下有这一列，且**排在最前**（左栏是项目列表，项目在第一）
   *
   * **不含勾选列** —— 会话表那列装着「全选」复选框，回收站表那列是空的，
   * 两张表不一样 → 由各自负责。 */
  function baseCols() {
    var cols = [];
    if (!state.projectFilter) {
      cols.push({ key: 'project', label: '项目', w: 'w-project' });
    }
    cols.push({ key: 'title', label: '标题', w: 'w-title' });
    return cols;
  }

  /* projectCell 渲染「项目」列的单元格。
   *
   * 路径太长时**从开头省**（跟左栏项目列表同一套规则）—— 最后一个路径节点
   * （项目名）是用户唯一认得出来的东西。CSS 的 text-overflow: ellipsis 只会
   * **截尾巴**，恰好把项目名截掉。完整路径放 hover 提示。 */
  function projectCell(cwd) {
    var td = el('td', 'cell-project w-project');
    if (cwd) {
      td.textContent = ellipsisPathToWidth(cwd, PROJECT_COL_PX, uiFont());
      td.title = cwd;
    } else {
      td.textContent = '—';
    }
    return td;
  }

  /* ------------------------------------------------------------------ */
  /* 小工具                                                               */
  /* ------------------------------------------------------------------ */

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) { node.className = cls; }
    if (text !== undefined && text !== null) { node.textContent = text; }
    return node;
  }

  function sidebarHost() { return document.getElementById('sidebar'); }
  function mainHost() { return document.getElementById('view-sessions'); }

  /* ------------------------------------------------------------------ */
  /* 纯函数（可被 node 单测断言）                                        */
  /* ------------------------------------------------------------------ */

  /* fmtSize 格式化字节数 → "44.9 MB"。
   *
   * 纯函数 → internal/web/jstest/sessions.test.mjs 直接断言。
   */
  function fmtSize(n) {
    if (typeof n !== 'number' || !isFinite(n) || n < 0) { return '--'; }
    if (n < 1024) { return n + ' B'; }
    var units = ['KB', 'MB', 'GB', 'TB'];
    var v = n / 1024;
    var i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v = v / 1024;
      i = i + 1;
    }
    return v.toFixed(1) + ' ' + units[i];
  }

  /* fmtAgo 格式化最后修改时间 → "2月前"。
   *
   * **mtime 是"最后活动"不是"开始时间"** —— 三个月前开始、昨天还在用的会话
   * 也会显示成"2月前"。UI 上显示它是为了让用户自己判断，而不是替用户判断。
   */
  function fmtAgo(iso) {
    if (!iso) { return '--'; }
    var t = Date.parse(iso);
    if (isNaN(t)) { return '--'; }
    var diff = Date.now() - t;
    if (diff < 0) { diff = 0; }
    var min = Math.floor(diff / 60000);
    if (min < 1) { return '刚刚'; }
    if (min < 60) { return min + '分钟前'; }
    var hr = Math.floor(min / 60);
    if (hr < 24) { return hr + '小时前'; }
    var day = Math.floor(hr / 24);
    if (day < 30) { return day + '天前'; }
    var mon = Math.floor(day / 30);
    if (mon < 12) { return mon + '月前'; }
    return Math.floor(day / 365) + '年前';
  }

  /* pathSep 返回路径 p 的风格分隔符：含反斜杠 → Windows 风格 `\`，否则 `/`。
   *
   * Windows 的 cwd 是 `D:\a\b\c`：只按 `/` 切段会把它当成单段，省略完全失效。
   * 省略后的展示保持原路径风格，不把 `\` 混成 `/`。
   */
  function pathSep(p) {
    return p.indexOf('\\') >= 0 ? '\\' : '/';
  }

  /* splitPathSegs 把路径切成非空段，同时识别 `/` 与 `\`。
   *
   * 按分隔符逐段切开即可，去空段会折叠连续分隔符（如 UNC 前导 `\\`）。
   * 盘符段（`D:`）不是空段，会原样保留。
   */
  function splitPathSegs(p) {
    return p.split(/[\\/]+/).filter(function (s) { return s !== ''; });
  }

  /* ellipsisPath 把长路径缩成「...{sep}尾部几段」。
   *
   * **从开头省，不从尾巴省** —— 最后一个路径节点（项目名）是用户唯一认得出来
   * 的东西；前面的层级在侧栏里很快就挤没了。CSS 的 text-overflow 只能从尾巴
   * 截，正好截错。
   *
   * 纯函数（可被 node 单测断言）。
   */
  function ellipsisPath(p, max) {
    if (!p) { return p; }
    /* 侧栏默认 24 字符：再长就只剩"一堆路径"没有辨识度了，
     * 最后一段（项目名）才是用户唯一认得出来的东西。 */
    max = max || 24;
    if (p.length <= max) { return p; }
    var sep = pathSep(p);
    var segs = splitPathSegs(p);
    if (!segs.length) { return p; }
    var kept = [];
    for (var i = segs.length - 1; i >= 0; i--) {
      var cand = kept.length ? segs[i] + sep + kept.join(sep) : segs[i];
      /* 「...」+ 分隔符占 4 个字符 */
      if (kept.length && cand.length + 4 > max) { break; }
      kept.unshift(segs[i]);
    }
    if (!kept.length) { kept = [segs[segs.length - 1]]; }
    return '...' + sep + kept.join(sep);
  }

  /* measureCtx 量文本宽度的 canvas 上下文（**惰性创建**）。
   *
   * 惰性是必须的：node 单测在 vm 沙箱里加载本文件，那里**没有 document**
   * ——模块顶层就建 canvas 会让整个脚本加载失败（实测会抛 ReferenceError）。
   */
  var measureCtx = null;

  /* textWidth 量一段文本的像素宽度；量不出来（没有 canvas）时返回 0。 */
  function textWidth(text, font) {
    try {
      if (!measureCtx) {
        measureCtx = document.createElement('canvas').getContext('2d');
      }
      if (!measureCtx) { return 0; }
      measureCtx.font = font;
      return measureCtx.measureText(text).width;
    } catch (e) {
      return 0;
    }
  }

  /* sidebarTextWidth 返回侧栏里一行文本的**可用像素宽度**。
   *
   * **量出来，不写死字符数**：侧栏宽度是 CSS 定的（现 348px），写死字符数
   * 会在改宽之后"明明放得下却还省"（2026-11-30 用户指出）。
   *
   * 扣掉的：侧栏内边距 20 + 条目内边距 18 + 边框 2 + 余量 4。
   */
  function sidebarTextWidth() {
    var side = sidebarHost();
    if (!side || !side.clientWidth) { return 0; }
    return side.clientWidth - 44;
  }

  /* uiFont 取侧栏的字体（条目是 font:inherit，跟着侧栏走）。 */
  function uiFont() {
    var side = sidebarHost();
    try {
      if (side && window.getComputedStyle) {
        var cs = window.getComputedStyle(side);
        if (cs.fontSize && cs.fontFamily) { return cs.fontSize + ' ' + cs.fontFamily; }
      }
    } catch (e) { /* 忽略 */ }
    return '14px system-ui, sans-serif';
  }

  /* ellipsisPathToWidth 把路径缩到不超过 maxPx 像素（**从开头省**）。
   *
   * 逐段从尾部往前试，保留到放得下为止 —— 最后一个路径节点永远在。
   * 量不出宽度（没有 canvas）时退回按字符数的 ellipsisPath。
   */
  function ellipsisPathToWidth(p, maxPx, font) {
    if (!p || !maxPx || maxPx <= 0) { return ellipsisPath(p); }
    if (textWidth(p, font) <= maxPx) { return p; }
    var sep = pathSep(p);
    var segs = splitPathSegs(p);
    if (!segs.length) { return p; }
    var kept = [];
    for (var i = segs.length - 1; i >= 0; i--) {
      var cand = kept.length ? segs[i] + sep + kept.join(sep) : segs[i];
      if (kept.length && textWidth('...' + sep + cand, font) > maxPx) { break; }
      kept.unshift(segs[i]);
    }
    if (!kept.length) { kept = [segs[segs.length - 1]]; }
    return '...' + sep + kept.join(sep);
  }

  /* fmtWhen 格式化时间：**1 小时内**给相对时间，**超过 1 小时**给具体日期时间。
   *
   * 为什么分界在 1 小时：再往前的相对时间（"3 天前"）已经不如具体日期好用了
   * —— 用户要判断"这条会话多久没动"时，"2026-11-27 16:06" 比 "2 月前" 可核对。
   */
  function fmtWhen(iso) {
    if (!iso) { return '--'; }
    var t = Date.parse(iso);
    if (isNaN(t)) { return '--'; }
    var diff = Date.now() - t;
    if (diff < 0) { diff = 0; }
    if (diff < 60 * 60 * 1000) { return fmtAgo(iso); }
    return fmtDateTime(iso);
  }

  /* fmtDateTime 格式化绝对日期时间 → "2026-11-27 16:06"。 */
  function fmtDateTime(iso) {
    if (!iso) { return '--'; }
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return '--'; }
    function p(n) { return (n < 10 ? '0' : '') + n; }
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) +
      ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  }

  /* selKey 造选择集的键（项目 + 会话 id —— id 单靠不够严谨）。 */
  function selKey(project, id) { return project + '/' + id; }

  /* fmtSelection 汇总条的文字 → "已选 3 项 · 44.9 MB"。 */
  function fmtSelection(count, bytes) {
    return '已选 ' + count + ' 项 · ' + fmtSize(bytes);
  }

  /* fmtUsage 格式化会话用量 → "83.7M (98.8%)"。
   *
   * 复用 usageformat.js（与用量视图同一套进位与占位符规则）——两份实现
   * 必然漂移。没有用量或总量为零时显示「—」：零总量不是"0%"，是"这一格
   * 没有数据"（与 usageformat 的 cacheRatioText 约定一致）。
   */
  function fmtUsage(u) {
    var uf = window.CCL && window.CCL.usageFormat;
    if (!uf || !u) { return '—'; }
    var total = uf.totalTokens(u);
    if (total === 0) { return '—'; }
    return uf.fmtCompact(total) + ' (' + uf.cacheRatioText(u) + ')';
  }

  /* usageTitle 返回用量单元格的悬停分项文字。
   *
   * 没有用量或总量为零时返回空串（不挂 title）。
   */
  function usageTitle(u) {
    var uf = window.CCL && window.CCL.usageFormat;
    if (!uf || !u || uf.totalTokens(u) === 0) { return ''; }
    return '输入 ' + uf.fmtCompact(u.input || 0) +
      ' · 输出 ' + uf.fmtCompact(u.output || 0) +
      ' · 缓存读 ' + uf.fmtCompact(u.cache_read || 0) +
      ' · 缓存写 ' + uf.fmtCompact(u.cache_creation || 0);
  }

  /* ------------------------------------------------------------------ */
  /* 数据                                                                 */
  /* ------------------------------------------------------------------ */

  function loadIndex(refresh) {
    var path = '/api/sessions';
    var q = [];
    if (refresh) { q.push('refresh=1'); }
    if (state.sort && state.sort !== 'mod_time') { q.push('sort=' + encodeURIComponent(state.sort)); }
    if (q.length) { path += '?' + q.join('&'); }

    return window.CCL.api.get(path)
      .then(function (data) {
        state.sessions = (data && data.sessions) || [];
        state.projects = (data && data.projects) || [];
        state.projectsDirAvailable = !!(data && data.projects_dir_available);
        render();
      })
      .catch(function (e) {
        var host = mainHost();
        host.textContent = '';
        host.appendChild(el('div', 'hint err', '读取会话索引失败：' + e.message));
      });
  }

  function loadTrash() {
    return window.CCL.api.get('/api/sessions/trash')
      .then(function (data) {
        state.trash = (data && data.entries) || [];
        render();
      })
      .catch(function (e) {
        state.trash = [];
        setStatus('读取回收站失败：' + e.message, 'err');
      });
  }

  /* ------------------------------------------------------------------ */
  /* 渲染                                                                 */
  /* ------------------------------------------------------------------ */

  function render() {
    renderSidebar();
    renderMain();
  }

  /* renderSidebar 渲染左栏项目列表。 */
  function renderSidebar() {
    var host = sidebarHost();
    host.textContent = '';

    var head = el('div', 'side-head');
    head.appendChild(el('span', null, '项目'));
    host.appendChild(head);

    var all = el('button', 'side-item');
    all.type = 'button';
    all.setAttribute('aria-selected', state.projectFilter === '' ? 'true' : 'false');
    all.appendChild(el('span', null, '全部'));
    all.appendChild(el('span', 'sub', state.sessions.length + ' 个会话 · ' + fmtSize(totalSize(state.sessions))));
    all.addEventListener('click', function () {
      state.projectFilter = '';
      clearStatus();
      render();
    });
    var allLi = document.createElement('li');
    allLi.appendChild(all);
    var list = el('ul', 'side-list');
    list.appendChild(allLi);

    state.projects.forEach(function (p) {
      var li = el('li', 'side-row');
      var btn = el('button', 'side-item');
      btn.type = 'button';
      btn.setAttribute('aria-selected', state.projectFilter === p.id ? 'true' : 'false');
      /* 项目 ID 挂在元素上（端到端测试据此断言"点的是哪个项目"） */
      btn.setAttribute('data-project-id', p.id);
      /* cwd **只来自会话记录**（目录名是编码后的绝对路径，绝不对外显示）。
       * 会话被删光 → 无处可取 → 这里要说清"为什么没有"，不能笼统写
       * "未知目录"（目录并不未知，是没会话记录了）。 */
      /* cwd 可能很长（`~/workspace/community-management`）→ 省略号 + 悬停看全的。
       * 不用 title 属性会丢失可访问性，所以显式设 title。 */
      var cwdSpan = el('span', 'side-cwd',
        p.cwd ? ellipsisPathToWidth(p.cwd, sidebarTextWidth(), uiFont())
               : (p.session_count === 0 ? '（无会话记录）' : '（未知目录）'));
      if (p.cwd) { cwdSpan.title = p.cwd; }
      btn.appendChild(cwdSpan);
      var sub = p.session_count + ' 个会话 · ' + fmtSize(p.total_size);
      btn.appendChild(el('span', 'sub', sub));
      if (p.distinct_cwds > 1) {
        /* 一个项目目录可能有多个 cwd（编码歧义的直接后果）→ 标注路径数。 */
        btn.appendChild(el('span', 'warn', p.distinct_cwds + ' 个路径'));
      }
      if (!p.cwd) {
        /* 没 cwd 时三条都长一样 → 补上项目 ID，好让用户分得出谁是谁
         * （ID 是不透明哈希，本来就发给客户端了，不算泄露）。 */
        btn.appendChild(el('span', 'sub', '项目 ' + p.id));
      }
      btn.addEventListener('click', function () {
        state.projectFilter = state.projectFilter === p.id ? '' : p.id;
        clearStatus();
        render();
      });
      li.appendChild(btn);

      list.appendChild(li);
    });

    host.appendChild(list);
  }

  function totalSize(sessions) {
    var n = 0;
    sessions.forEach(function (s) { n += s.size || 0; });
    return n;
  }

  /* visibleTrash 返回当前筛选下的回收站条目。
   *
   * **「全部」时是全局的**（所有项目删掉的东西都在里面）；**选中某个项目时
   * 只看那个项目的** —— 删了会话就在它所属项目下面看到它，恢复不用翻全局。
   */
  function visibleTrash() {
    if (!state.projectFilter) { return state.trash; }
    return state.trash.filter(function (t) {
      return t.project_id === state.projectFilter;
    });
  }

  function visibleSessions() {
    if (!state.projectFilter) { return state.sessions; }
    return state.sessions.filter(function (s) { return s.project === state.projectFilter; });
  }

  /* renderMain 渲染右栏：工具栏 + 会话表 + 汇总条 + 回收站。 */
  function renderMain() {
    var host = mainHost();
    host.textContent = '';
    var seq = ++renderSeq;

    /* 标题行跟着左栏的筛选走 —— 选中某个项目后，这里要显示**那个项目**的
     * 路径与会话数（一直显示全局总数会让人以为筛选没生效）。 */
    var shown = visibleSessions();
    var head = el('div', 'page-head');
    head.appendChild(el('h2', null, '会话'));
    var headSub = '';
    var headPathTitle = '';
    if (state.projectFilter) {
      var proj = findProject(state.projectFilter);
      var projPath = proj ? (proj.cwd || '（无会话记录）') : '（未知目录）';
      if (proj && proj.cwd) {
        headPathTitle = proj.cwd;
        projPath = ellipsisPath(proj.cwd, 60);
      }
      headSub = projPath + ' · ' + shown.length + ' 个会话 · ' + fmtSize(totalSize(shown));
    } else if (state.projectsDirAvailable) {
      headSub = shown.length + ' 个会话 · ' + fmtSize(totalSize(shown));
    } else {
      headSub = '会话目录不可用';
    }
    var headSubSpan = el('span', 'sub', headSub);
    if (headPathTitle) { headSubSpan.title = headPathTitle; }
    head.appendChild(headSubSpan);
    host.appendChild(head);

    if (!state.projectsDirAvailable) {
      host.appendChild(el('div', 'hint', 'Claude Code 的会话目录还不存在（~/.claude/projects）。'));
    }

    host.appendChild(renderToolbar());

    var sessions = visibleSessions();
    if (sessions.length === 0) {
      host.appendChild(el('div', 'empty', state.sessions.length === 0 ? '没有会话。' : '这个项目下没有会话。'));
    } else {
      /* 会话表也放进**卡片**里 —— 回收站表在卡片里（有内边距），
       * 两张表的内边距一致，列才会严格对齐（2026-11-30 用户指出）。 */
      var card = el('div', 'card');
      card.appendChild(renderTable(sessions, seq));
      host.appendChild(card);
    }

    host.appendChild(renderFooter());

    var status = el('div', 'hint' + (state.status.kind === 'err' ? ' err' : (state.status.kind === 'ok' ? ' ok' : '')));
    /* **必须有 id="sessions-status"** —— setStatus() 靠它直接改 DOM。
     * 少了这个 id，setStatus 的 DOM 更新路径就是死代码（getElementById 返回
     * null 被 `if (!host) return;` 吞掉）→ 只有"后面跟着一次重新渲染"的
     * 提示才看得见，而"天数必须 ≥ 1""没有超过 N 天的会话"这类**不跟渲染**
     * 的提示就永远不显示（用户点了没反应，也没有任何解释）。 */
    status.id = 'sessions-status';
    status.textContent = state.status.text || '';
    host.appendChild(status);

    /* 回收站面板**只在「全部」视图下出现**。
     *
     * 回收站是**全局**的（所有项目删掉的东西都在里面）——在"只看某一个项目"
     * 的视图里摆一个全局回收站是误导。 */
    /* 回收站面板：在「全部」下是全局的，在项目视图下只显示**那个项目**的条目。
     *
     * **当前范围没有条目就不渲染面板** —— 否则每个项目下面都挂一句"这个项目
     * 没有可恢复的条目"，看着像出错（2026-11-30 用户指出）。 */
    if (visibleTrash().length > 0) {
      host.appendChild(renderTrash());
    }
  }

  /* renderToolbar 渲染工具栏。 */
  function renderToolbar() {
    var bar = el('div', 'toolbar');

    var refreshBtn = el('button', 'btn', '刷新');
    refreshBtn.type = 'button';
    refreshBtn.addEventListener('click', function () { loadIndex(true); });
    bar.appendChild(refreshBtn);

    /* 回收站入口：两个视图都有（计数按当前筛选）。点了定位到下方的列表。 */
    var trashBtn = el('button', 'btn ghost', '回收站（' + visibleTrash().length + '）');
    trashBtn.type = 'button';
    trashBtn.addEventListener('click', function () {
      loadTrash().then(function () {
        if (document.getElementById('sessions-trash')) {
          scrollToTrash();
        } else {
          /* 没有条目就不挂空面板 —— 用状态行说一句话就够了 */
          setStatus(state.projectFilter
            ? '这个项目没有可恢复的条目。'
            : '回收站是空的。', 'ok');
        }
      });
    });

    if (state.projectFilter === '') {
      /* 批量删除：输入天数 + 按钮。
       *
       * 按钮文案**带天数**（"删除 30 天前的会话"）——原来的"阈值删除"是
       * 行话，用户根本不知道它要删什么。 */
      var daysInput = el('input');
      daysInput.type = 'number';
      daysInput.min = '1';
      daysInput.max = String(MAX_PRUNE_DAYS);
      daysInput.value = '30';
      daysInput.className = 'num-input';
      daysInput.id = 'prune-days';
      daysInput.setAttribute('aria-label', '删除多少天前的会话');
      daysInput.title = '删除多少天前的会话';
      bar.appendChild(daysInput);

      var pruneBtn = el('button', 'btn danger', '删除 30 天前的会话');
      pruneBtn.type = 'button';
      pruneBtn.addEventListener('click', doPrune);
      /* 天数一改，按钮文案跟着改（不用重渲染整页）。 */
      daysInput.addEventListener('input', function () {
        pruneBtn.textContent = '删除 ' + (daysInput.value || '?') + ' 天前的会话';
      });
      bar.appendChild(pruneBtn);

      bar.appendChild(el('span', 'spacer'));
      bar.appendChild(trashBtn);
    } else {
      /* 选中某个项目时：整项目删除挪到工具栏（左侧列表里不再挂删除按钮）。
       *
       * 回收站按钮也在（计数是**这个项目**的条目数）—— 删了会话就在它下面。 */
      bar.appendChild(el('span', 'spacer'));
      bar.appendChild(trashBtn);
      var delProjectBtn = el('button', 'btn danger', '删除整个项目');
      delProjectBtn.type = 'button';
      delProjectBtn.addEventListener('click', function () { doDeleteProject(state.projectFilter); });
      bar.appendChild(delProjectBtn);
    }

    return bar;
  }

  /* scrollToTrash 定位到页面最下方的回收站面板。 */
  function scrollToTrash() {
    var panel = document.getElementById('sessions-trash');
    if (!panel) { return; }
    if (panel.scrollIntoView) {
      panel.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  }

  /* renderTable 渲染会话表。 */
  function renderTable(sessions, seq) {
    var wrap = el('div', 'table-wrap');
    var table = document.createElement('table');
    /* session-table：与回收站表**共用一套列宽**（style.css 的 .w-*）。
     * 本表有「用量」列（体积之后）与「操作」列（末尾）；回收站表本次
     * 不加用量列，所以两张表从「用量」列之后**不再逐列对齐**。 */
    table.className = 'session-table';

    var thead = document.createElement('thead');
    var hrow = document.createElement('tr');

    var thCheck = document.createElement('th');
    thCheck.className = 'num w-check';
    var allBox = document.createElement('input');
    allBox.type = 'checkbox';
    allBox.title = '全选 / 全不选';
    allBox.addEventListener('change', function () {
      sessions.forEach(function (s) {
        if (allBox.checked) { state.selected[selKey(s.project, s.id)] = true; }
        else { delete state.selected[selKey(s.project, s.id)]; }
      });
      render();
    });
    thCheck.appendChild(allBox);
    hrow.appendChild(thCheck);

    /* 公共列（勾选 / [项目] / 标题）+ 本表特有的列。
     *
     * 「项目」列**排在标题前面**、且**只在「全部」视图下有** —— 规则见
     * baseCols 的注释（两张表共用同一条）。 */
    baseCols().concat([
      { key: 'size', label: '体积', num: true, w: 'w-size' },
      { key: null, label: '用量', num: true, w: 'w-usage' },
      { key: null, label: '开始时间', num: true, w: 'w-time' },
      { key: 'mod_time', label: '最后修改', num: true, w: 'w-time' },
      { key: null, label: 'id' },
      { key: null, label: '操作', w: 'w-act' }
    ]).forEach(function (col) {
      var th = document.createElement('th');
      /* 数值列的表头也右对齐 —— 否则表头左、数据右，列对不齐 */
      th.className = (col.num ? 'num ' : '') + (col.w || '');
      if (col.key) {
        var b = el('button', 'sort-btn', col.label);
        b.type = 'button';
        b.setAttribute('aria-sort', state.sort === col.key ? 'descending' : 'none');
        b.addEventListener('click', function () {
          state.sort = col.key;
          loadIndex(false);
        });
        th.appendChild(b);
      } else {
        th.textContent = col.label;
      }
      hrow.appendChild(th);
    });

    thead.appendChild(hrow);
    table.appendChild(thead);

    var tbody = document.createElement('tbody');
    sessions.forEach(function (s) {
      var tr = document.createElement('tr');
      var key = selKey(s.project, s.id);

      var tdCheck = document.createElement('td');
      tdCheck.className = 'num';
      var box = document.createElement('input');
      box.type = 'checkbox';
      box.checked = !!state.selected[key];
      box.addEventListener('change', function () {
        if (box.checked) { state.selected[key] = true; }
        else { delete state.selected[key]; }
        renderFooterInto();
      });
      tdCheck.appendChild(box);
      tr.appendChild(tdCheck);

      /* 「项目」列显示的是**脱敏后的 cwd**，不是 ID 也不是目录名；
       * 呈现与左栏项目列表一致（从开头省 + 完整路径进 hover）。 */
      if (!state.projectFilter) {
        tr.appendChild(projectCell(projectCwd(s.project)));
      }

      tr.appendChild(el('td', 'cell-title w-title', s.title || '—'));

      tr.appendChild(el('td', 'num w-size', fmtSize(s.size)));

      /* 用量：总词元（缓存占比）；没有 cost-state 记录时是「—」。 */
      var tdUsage = el('td', 'num w-usage', fmtUsage(s.usage));
      var usageTip = usageTitle(s.usage);
      if (usageTip) { tdUsage.title = usageTip; }
      tr.appendChild(tdUsage);

      tr.appendChild(el('td', 'num w-time', s.start_time ? fmtDateTime(s.start_time) : '—'));
      tr.appendChild(el('td', 'num w-time', fmtWhen(s.mod_time)));
      tr.appendChild(el('td', 'mono', s.id));

      /* 操作：单行删除（确认后进回收站）。 */
      var tdAct = el('td', 'w-act');
      var delBtn = el('button', 'btn ghost', '删除');
      delBtn.type = 'button';
      delBtn.disabled = !!state.deleting[key];
      delBtn.addEventListener('click', function () { doDeleteOne(s); });
      tdAct.appendChild(delBtn);
      tr.appendChild(tdAct);
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    wrap.appendChild(table);
    return wrap;
  }

  /* findProject 按项目 ID 找项目条目。 */
  function findProject(id) {
    for (var i = 0; i < state.projects.length; i++) {
      if (state.projects[i].id === id) { return state.projects[i]; }
    }
    return null;
  }

  /* projectCwd 按项目 ID 找脱敏后的 cwd。 */
  function projectCwd(id) {
    for (var i = 0; i < state.projects.length; i++) {
      if (state.projects[i].id === id) {
        if (state.projects[i].cwd) { return state.projects[i].cwd; }
        /* 会话被删光 → cwd 无处可取（目录名绝不对外显示）。 */
        return state.projects[i].session_count === 0 ? '（无会话记录）' : '（未知目录）';
      }
    }
    return '—';
  }

  /* renderFooter 渲染底部汇总条（已选 N 项 + 删除按钮）。 */
  function renderFooter() {
    var foot = el('div', 'sel-bar');
    foot.id = 'sessions-sel-bar';
    updateFooter(foot);
    return foot;
  }

  /* updateFooter 就地更新汇总条（勾选变化时不必重画整张表）。 */
  function updateFooter(host) {
    if (!host) { return; }
    host.textContent = '';

    var picked = pickedSessions();
    var bytes = 0;
    picked.forEach(function (s) { bytes += s.size || 0; });

    host.appendChild(el('span', 'sel-text', fmtSelection(picked.length, bytes)));
    host.appendChild(el('span', 'spacer'));

    var delBtn = el('button', 'btn danger', '移到回收站');
    delBtn.type = 'button';
    delBtn.disabled = picked.length === 0;
    delBtn.addEventListener('click', doDeleteSelected);
    host.appendChild(delBtn);
  }

  /* renderFooterInto 更新页面上的汇总条。 */
  function renderFooterInto() {
    updateFooter(document.getElementById('sessions-sel-bar'));
  }

  /* pickedSessions 返回当前选中的会话。 */
  function pickedSessions() {
    return state.sessions.filter(function (s) {
      return !!state.selected[selKey(s.project, s.id)];
    });
  }

  /* renderTrash 渲染回收站面板。 */
  function renderTrash() {
    var items = visibleTrash();
    var card = el('div', 'card trash-card');
    card.id = 'sessions-trash';

    var head = el('div', 'card-head');
    head.appendChild(el('h2', null, state.projectFilter ? '本项目的回收站' : '回收站'));
    var total = 0;
    items.forEach(function (t) { total += t.size || 0; });
    head.appendChild(el('span', 'sub', items.length + ' 个条目 · ' + fmtSize(total)));

    var emptyBtn = el('button', 'btn danger', '立即清空');
    emptyBtn.type = 'button';
    emptyBtn.addEventListener('click', doEmptyTrash);
    head.appendChild(emptyBtn);
    card.appendChild(head);

    var wrap = el('div', 'table-wrap');
    var table = document.createElement('table');
    /* 与会话表**共用一套列宽**（style.css 的 .w-*）。本表**没有用量列**，
     * 所以从「用量」列之后与会话表不再逐列对齐（有意为之）。 */
    table.className = 'session-table trash-table';
    var thead = document.createElement('thead');
    var hrow = document.createElement('tr');
    /* 列与会话表大致对应（标题 / 项目 / 体积 / 开始时间 / 最后修改 / id），
     * 但**没有「用量」列**，再加"删除时间"与操作。
     *
     * 「开始时间」来自**内容**（会话第一条带 timestamp 的记录），「最后修改」来自
     * **文件系统的 mtime** —— 两者来源不同，删进回收站后都留着。 */
    /* 公共列（勾选 / [项目] / 标题）+ 本表特有的列。
     *
     * 回收站表的列**没有排序** → 剥掉 baseCols 里的 key。
     * 「项目」列的规则与**会话表一致**（同一套规则，见 baseCols）。 */
    /* 回收站表没有勾选框 → 勾选列是**空的**（只占宽，跟会话表对齐）。
     *
     * 列顺序：〔空勾选列〕| [项目] | 标题 | 体积 | …（无用量列） */
    var cols = [{ label: '', w: 'w-check' }];
    baseCols().forEach(function (c) {
      cols.push({ label: c.label, w: c.w, num: c.num });
    });
    cols.push(
      { label: '体积', num: true, w: 'w-size' },
      { label: '开始时间', num: true, w: 'w-time' },
      { label: '最后修改', num: true, w: 'w-time' },
      { label: 'id' },
      { label: '删除时间', num: true, w: 'w-del' },
      { label: '', w: 'w-act' }
    );
    cols.forEach(function (col) {
      var th = document.createElement('th');
      th.className = (col.num ? 'num ' : '') + (col.w || '');
      th.textContent = col.label;
      hrow.appendChild(th);
    });
    thead.appendChild(hrow);
    table.appendChild(thead);

    if (items.length === 0) {
      card.appendChild(el('div', 'empty', state.projectFilter ? '这个项目没有可恢复的条目。' : '回收站是空的。'));
      return card;
    }

    var tbody = document.createElement('tbody');
    items.forEach(function (t) {
      var tr = document.createElement('tr');
      /* 带上归属（供调试与端到端测试断言"只显示本项目的条目"） */
      tr.setAttribute('data-kind', t.kind || '');
      tr.setAttribute('data-project-id', t.project_id || '');
      tr.setAttribute('data-session-id', t.session_id || '');
      /* 与会话表的勾选列同宽的空列（对齐用） */
      tr.appendChild(el('td', 'w-check'));
      /* 「项目」列：只在「全部」视图下有（规则与会话表一致）。
       *
       * 工作目录已由服务端脱敏成 ~/... —— 前端不再处理。响应里**没有原路径**
       * （那是编码后的绝对路径，含用户名）。 */
      if (!state.projectFilter) {
        tr.appendChild(projectCell(t.cwd));
      }
      /* 标题：**只有会话条目有标题**。
       *
       * 项目条目是"整个项目被删了"——它没有会话标题 → 显示「—」，
       * 它的名字在「项目」列里（那条路径就是它自己）。 */
      var title = t.kind === 'session' ? (t.title || '—') : '—';
      tr.appendChild(el('td', 'cell-title w-title', title));
      tr.appendChild(el('td', 'num w-size', fmtSize(t.size)));
      tr.appendChild(el('td', 'num w-time', t.start_time ? fmtDateTime(t.start_time) : '—'));
      tr.appendChild(el('td', 'num w-time', t.mod_time ? fmtWhen(t.mod_time) : '—'));
      /* id：会话 id（项目条目则是项目 ID）—— 固定列宽下可能被截断 → 悬停看全的 */
      var idCell = el('td', 'mono', t.session_id || t.project_id || '—');
      if (t.session_id || t.project_id) { idCell.title = t.session_id || t.project_id; }
      tr.appendChild(idCell);
      tr.appendChild(el('td', 'num w-del', fmtWhen(t.created_at)));

      var tdAct = document.createElement('td');
      if (t.valid) {
        var btn = el('button', 'btn ghost', '恢复');
        btn.type = 'button';
        btn.addEventListener('click', function () { doRestore(t.id); });
        tdAct.appendChild(btn);
      } else {
        tdAct.appendChild(el('span', 'sub', '不可恢复'));
      }
      tr.appendChild(tdAct);
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    wrap.appendChild(table);
    card.appendChild(wrap);
    return card;
  }

  /* ------------------------------------------------------------------ */
  /* 操作                                                                 */
  /* ------------------------------------------------------------------ */

  /* clearStatus 清掉状态行。
   *
   * **切换筛选时要清**：上下文变了（从"全部"到某个项目），上一句提示
   * （比如"回收站是空的。"）已经不适用了，留着会让人以为是当前状态。 */
  function clearStatus() {
    state.status = { text: '', kind: '' };
  }

  function setStatus(text, kind) {
    /* 状态存在 state 里 —— 重渲染（重新拉数据）后不能把提示冲掉。 */
    state.status = { text: text || '', kind: kind || '' };
    var host = document.getElementById('sessions-status');
    if (!host) { return; }
    host.className = 'hint' + (kind === 'err' ? ' err' : (kind === 'ok' ? ' ok' : ''));
    host.textContent = text || '';
  }

  /* doDeleteOne 删除单条会话（行内「操作」列的删除按钮）。
   *
   * 确认后调用既有单会话删除接口（进回收站）；成功后刷新索引与回收站。
   * 404 说明会话已经不在了 —— 报出事实而不是"成功"。
   *
   * **不能用 renderSeq 守门**：删除大文件要几百毫秒到 1 秒，期间只要页面
   * 发生一次重渲染（并行的 loadTrash 返回、用户点排序 / 刷新 / 切换项目），
   * renderSeq 就会变；若在回调里 `seq !== renderSeq` 直接 return，索引与
   * 回收站都不刷新、状态行也不写，被删的行还留在表格里。
   * 刷新与状态更新是无条件的；连点由 state.deleting 拦住。
   */
  function doDeleteOne(s) {
    var key = selKey(s.project, s.id);
    if (state.deleting[key]) { return; }
    var name = s.title || s.id;
    if (!window.confirm('把会话「' + name + '」移到回收站？\n内容会在回收站里保留 7 天，期间可以恢复。')) {
      return;
    }
    state.deleting[key] = true;
    window.CCL.api.send('DELETE',
      '/api/sessions/p/' + encodeURIComponent(s.project) + '/' + encodeURIComponent(s.id), {})
      .then(function () {
        delete state.deleting[key];
        delete state.selected[key];
        setStatus('已移到回收站。', 'ok');
        return loadIndex(true).then(loadTrash);
      })
      .catch(function (e) {
        delete state.deleting[key];
        if (e.status === 404) {
          setStatus('「' + name + '」已经不在了（可能刚被别人删掉）。', 'err');
          return loadIndex(true).then(loadTrash);
        }
        setStatus('删除失败：' + e.message, 'err');
        render();
      });
  }

  /* doDeleteSelected 把选中的会话移到回收站。 */
  function doDeleteSelected() {
    var picked = pickedSessions();
    if (picked.length === 0) { return; }
    var bytes = 0;
    picked.forEach(function (s) { bytes += s.size || 0; });
    if (!window.confirm('把选中的 ' + picked.length + ' 个会话（' + fmtSize(bytes) +
      '）移到回收站？\n内容会在回收站里保留 7 天，期间可以恢复。')) {
      return;
    }
    var seq = renderSeq;
    var deleted = 0;
    var failed = 0;

    /* 逐个删 —— 一个失败不影响其它（服务端也是逐个尽力）。 */
    var chain = Promise.resolve();
    picked.forEach(function (s) {
      chain = chain.then(function () {
        return window.CCL.api.send('DELETE',
          '/api/sessions/p/' + encodeURIComponent(s.project) + '/' + encodeURIComponent(s.id), {})
          .then(function () { deleted = deleted + 1; })
          .catch(function (e) {
            failed = failed + 1;
            if (e.status === 404) {
              setStatus('「' + (s.title || s.id) + '」已经不在了（可能刚被别人删掉）。', 'err');
            }
          });
      });
    });
    chain.then(function () {
      if (seq !== renderSeq) { return; }
      state.selected = {};
      setStatus('已移到回收站 ' + deleted + ' 个' + (failed ? '，失败 ' + failed + ' 个' : '') + '。', failed ? 'err' : 'ok');
      /* 回收站也要刷新 —— 工具栏上的「回收站（N）」计数否则停在旧值 */
      return loadIndex(true).then(loadTrash);
    });
  }

  /* doPrune 按阈值批量删 —— **先向服务端预演**，再确认。
   *
   * **不在客户端算「会删哪些」**：旧实现拿本地缓存索引 filter 一遍，那个数字
   * 对服务端行为**零约束力** —— POST 的 body 只有天数，服务端自己重扫、自己
   * 决定删哪些。预演与删除走服务端**同一套计算** → 看到的数字就是会发生的事。
   */
  function doPrune() {
    var input = document.getElementById('prune-days');
    var days = parseInt(input && input.value, 10);
    if (!days || days < 1) {
      setStatus('天数必须 ≥ 1。', 'err');
      return;
    }
    if (days > MAX_PRUNE_DAYS) {
      setStatus('天数最多 ' + MAX_PRUNE_DAYS + '。', 'err');
      return;
    }
    window.CCL.api.send('POST', '/api/sessions/prune', { days: days, dry_run: true })
      .then(function (pv) {
        var n = pv.would_delete || 0;
        if (n === 0) {
          setStatus('没有超过 ' + days + ' 天的会话。', 'ok');
          return null;
        }
        if (!window.confirm(prunePreviewText(days, pv))) { return null; }
        return pruneDelete(days);
      })
      .catch(function (e) { setStatus('阈值删除失败：' + e.message, 'err'); });
  }

  /* prunePreviewText 用服务端预演结果拼确认框的文字。
   *
   * 比旧的「N 个会话（X MB）」多两样**能核对**的东西：涉及哪些项目、最后修改
   * 时间的跨度 —— 用户要判断的正是「删的是不是我想删的那批」。
   */
  function prunePreviewText(days, pv) {
    var items = pv.sessions || [];
    var projects = {};
    var oldest = null;
    var newest = null;
    items.forEach(function (s) {
      projects[s.cwd || s.project] = true;
      var t = Date.parse(s.mod_time);
      if (!isNaN(t)) {
        if (oldest === null || t < oldest) { oldest = t; }
        if (newest === null || t > newest) { newest = t; }
      }
    });
    var msg = '将删除 ' + days + ' 天前的 ' + (pv.would_delete || 0) + ' 个会话（' +
      fmtSize(pv.bytes || 0) + '）。';
    var names = Object.keys(projects);
    if (names.length) {
      msg += '\n涉及项目：' + names.join('、');
    }
    if (oldest !== null) {
      msg += '\n最后修改时间：' + fmtWhen(new Date(oldest).toISOString()) + ' ~ ' +
        fmtWhen(new Date(newest).toISOString());
    }
    if (pv.would_fail) {
      msg += '\n另有 ' + pv.would_fail + ' 个会话无法处理。';
    }
    msg += '\n\n内容会先进回收站，7 天内可以恢复。\n\n确认删除？';
    return msg;
  }

  /* pruneDelete 真正执行删除。 */
  function pruneDelete(days) {
    return window.CCL.api.send('POST', '/api/sessions/prune', { days: days })
      .then(function (data) {
        var msg = '已删除 ' + (data.deleted || 0) + ' 个会话（' + fmtSize(data.bytes || 0) + '）';
        if (data.failed) { msg += '，失败 ' + data.failed + ' 个'; }
        setStatus(msg + '。', data.failed ? 'err' : 'ok');
        return loadIndex(true).then(loadTrash);
      })
      .catch(function (e) { setStatus('阈值删除失败：' + e.message, 'err'); });
  }

  /* doDeleteProject 整项目删除（确认框必须报 memory 文件数）。 */
  function doDeleteProject(projectId) {
    var p = null;
    for (var i = 0; i < state.projects.length; i++) {
      if (state.projects[i].id === projectId) { p = state.projects[i]; }
    }
    if (!p) { return; }

    var msg = '删除项目「' + (p.cwd || p.id) + '」？\n' +
      '包含 ' + p.session_count + ' 个会话、' + fmtSize(p.total_size) + '。\n' +
      '内容会先进回收站，7 天内可以恢复。';
    /* memory 是长期记忆，不是聊天记录 —— 必须让用户知道会被一起删。 */
    if (p.memory_files > 0) {
      msg += '\n\n注意：包含 ' + p.memory_files + ' 个 memory 文件（项目长期记忆，不是聊天记录）。';
    }
    if (!window.confirm(msg)) { return; }

    window.CCL.api.send('DELETE', '/api/sessions/p/' + encodeURIComponent(projectId), {})
      .then(function (data) {
        setStatus('已删除项目（' + (data.deleted || 0) + ' 个会话，' + fmtSize(data.bytes || 0) + '）。', 'ok');
        if (state.projectFilter === projectId) { state.projectFilter = ''; }
        return loadIndex(true).then(loadTrash);
      })
      .catch(function (e) { setStatus('删除项目失败：' + e.message, 'err'); });
  }

  /* doRestore 恢复一个回收站条目。 */
  function doRestore(id) {
    window.CCL.api.send('POST', '/api/sessions/trash/' + encodeURIComponent(id) + '/restore', {})
      .then(function () {
        setStatus('已恢复。', 'ok');
        return loadTrash();
      })
      .then(function () { return loadIndex(true); })
      .catch(function (e) {
        if (e.status === 409) {
          setStatus('恢复失败：原路径已被占用。', 'err');
        } else {
          setStatus('恢复失败：' + e.message, 'err');
        }
      });
  }

  /* doEmptyTrash 立即清空回收站。 */
  function doEmptyTrash() {
    if (!window.confirm('立即清空回收站？\n里面的内容将无法恢复。')) { return; }
    window.CCL.api.send('DELETE', '/api/sessions/trash', {})
      .then(function (data) {
        setStatus('已清空 ' + (data.removed || 0) + ' 个条目。', 'ok');
        return loadTrash();
      })
      .catch(function (e) { setStatus('清空失败：' + e.message, 'err'); });
  }

  /* ------------------------------------------------------------------ */
  /* 注册                                                                 */
  /* ------------------------------------------------------------------ */

  window.CCL = window.CCL || {};
  window.CCL.views = window.CCL.views || {};

  /* 格式化函数的**纯逻辑**导出 —— 给 node 单测断言（internal/web/jstest/）。 */
  window.CCL.sessionsFormat = {
    fmtSize: fmtSize,
    fmtAgo: fmtAgo,
    fmtSelection: fmtSelection,
    fmtUsage: fmtUsage,
    usageTitle: usageTitle,
    selKey: selKey,
    ellipsisPath: ellipsisPath,
    ellipsisPathToWidth: ellipsisPathToWidth,
    fmtWhen: fmtWhen,
    fmtDateTime: fmtDateTime
  };

  window.CCL.views.sessions = {
    sidebar: true,
    activate: function () {
      loadIndex(false);
      loadTrash();
    },
    deactivate: function () { /* 没有常驻定时器 */ }
  };
})();
