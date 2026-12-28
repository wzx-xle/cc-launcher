/* ccl 控制台 —— 原文编辑器
 *
 * 透明 textarea 叠在预渲染的高亮层上：
 *   - textarea 负责输入、光标、选择、滚动
 *   - 底下那层（<pre>）负责颜色
 *
 * 两层共享同一套字体度量（同一份 CSS 规则），滚动同步。
 *
 * **为什么不用 contenteditable**：它会把用户的引号自动变成中文引号、
 * 回车变成 <div>——改 JSON 会被编辑器改坏。textarea 原样保留输入。
 */
(function () {
  'use strict';

  /* createEditor 在 host 里建一个编辑器。
   *
   * opts:
   *   value    初始内容
   *   mode     'json'（高亮 + 解析校验）| 'text'（不高亮）
   *   onChange 内容变化时的回调（值, 编辑器）
   *   jsonc    true = 容忍 JSONC 注释（// 与 /* *\/）。provider 配置用它——
   *             后端已经容忍注释（internal/jsonc），前端不跟上就会出现
   *             "能读不能改"（带注释的配置被判为非法，保存按钮被禁用）
   *
   * 返回：
   *   getValue() / setValue(v) / setStatus(text, kind) / focus() / element
   */
  function createEditor(host, opts) {
    opts = opts || {};
    var mode = opts.mode === 'text' ? 'text' : 'json';
    var allowComments = opts.jsonc === true;

    var wrap = document.createElement('div');
    wrap.className = 'editor';

    var pre = document.createElement('pre');
    pre.className = 'hl';

    var ta = document.createElement('textarea');
    ta.spellcheck = false;
    ta.autocapitalize = 'off';
    ta.setAttribute('autocomplete', 'off');
    ta.value = opts.value || '';

    wrap.appendChild(pre);
    wrap.appendChild(ta);
    host.appendChild(wrap);

    /* syncGutter 让高亮层的可滚动范围与 textarea 对齐。
     *
     * textarea 出现滚动条时滚动条**占空间**（clientWidth/clientHeight 变小），
     * 而 pre 是 overflow:hidden 不占 → 两者的最大 scrollLeft/scrollTop 差一个
     * 滚动条宽/高 → 滚到最右/最下时 pre 被浏览器截断，文本层与选区错位。
     * 把滚动条占位补到 pre 的右/下 padding（CSS 变量）上，最大滚动距离一致。 */
    function syncGutter() {
      pre.style.setProperty('--editor-gutter-w', (ta.offsetWidth - ta.clientWidth) + 'px');
      pre.style.setProperty('--editor-gutter-h', (ta.offsetHeight - ta.clientHeight) + 'px');
    }

    function render() {
      if (mode === 'json') {
        pre.innerHTML = window.CCL.highlight.highlightJSON(ta.value);
      } else {
        pre.textContent = ta.value;
      }
      /* <pre> 末尾补一个空格：否则最后一行空行在部分浏览器里不占高，
       * 滚动到底会差半行。 */
      pre.appendChild(document.createTextNode(' '));
      syncGutter();
    }

    /* 校验：JSON 模式下解析失败就不给保存（调用方据此禁用保存按钮）。
     *
     * **jsonc 模式下先剥注释再 parse**——provider 配置支持注释，而后端
     * （internal/jsonc）已经容忍它；前端用标准 JSON.parse 的话，带注释的
     * 配置会被判为非法、**保存按钮被禁用**（"能读不能改"）。
     */
    function validate() {
      if (mode !== 'json') { return null; }
      var v = ta.value.trim();
      /* JSON 模式下**空内容是错的**：JSON 文件必须是一个合法的 JSON 值，
       * 空串连 JSON 都不是。
       *
       * 原来这里直接放行空内容（那是对 markdown 的照顾 —— CLAUDE.md 可以是空
       * 的），于是前端把空 settings.json 发了出去 → 后端 json.Unmarshal("") 失败
       * → 400，白跑一趟还只看到一个没头没脑的"保存失败"。
       */
      if (v === '') { return '内容不能为空（JSON 文件必须是一个合法的 JSON 值）'; }
      try {
        if (allowComments && window.CCL.jsonc) {
          window.CCL.jsonc.parse(v);
        } else {
          JSON.parse(v);
        }
        return null;
      } catch (e) {
        return e.message;
      }
    }

    ta.addEventListener('input', function () {
      render();
      if (opts.onChange) { opts.onChange(ta.value, api); }
    });

    ta.addEventListener('scroll', function () {
      pre.scrollTop = ta.scrollTop;
      pre.scrollLeft = ta.scrollLeft;
    });

    /* 容器尺寸变化（窗口缩放、布局重排）会让滚动条出现/消失 → 重算占位。
     * 不做 window.resize 回退：编辑器每次切换文件都会重建，回退监听器挂在
     * window 上永不清理（泄漏）；没有 ResizeObserver 的老浏览器只在内容
     * 变化（render）时更新。 */
    if (typeof ResizeObserver === 'function') {
      new ResizeObserver(syncGutter).observe(wrap);
    }

    render();

    var api = {
      element: wrap,
      textarea: ta,
      getValue: function () { return ta.value; },
      setValue: function (v) {
        ta.value = v == null ? '' : v;
        render();
      },
      validate: validate,
      focus: function () { ta.focus(); },
      setStatus: function () { /* 状态条由调用方渲染 */ }
    };
    return api;
  }

  window.CCL = window.CCL || {};
  window.CCL.createEditor = createEditor;
})();
