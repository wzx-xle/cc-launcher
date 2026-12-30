/* ccl 控制台 —— 浏览器端到端测试（Playwright）
 *
 * 为什么要有这一层:
 *
 *   Go 侧的单测能验 API 与纯函数，但**验不到"点了按钮会不会报错"**——
 *   那要真浏览器、真 DOM、真事件。2026-11-30 的跨设备恢复 bug 就是这么漏的:
 *   API 层全绿，页面上一点就是一句 `invalid cross-device link`。
 *
 *   所以这里的核心断言不是"结果对不对"，而是:
 *
 *     **任何一个按钮点下去，页面都不能报错**
 *
 *   ——console error / 未捕获异常 / 请求失败 / 5xx，一个都不许有。
 *
 * 用法（不要直接跑，见 bin/verify-console-e2e.sh）:
 *   BASE_URL=http://127.0.0.1:14318  TOKEN=xxx  node --test console.test.mjs
 *
 * 环境变量:
 *   BASE_URL   控制台地址（必填）
 *   TOKEN      访问 token（必填）
 *   CHROMIUM   chromium 可执行文件路径（可选；默认自动找 ~/.cache/ms-playwright）
 */

import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { chromium } from 'playwright-core';
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const BASE = process.env.BASE_URL || '';
const TOKEN = process.env.TOKEN || '';

/* 破坏性按钮（点下去会真删数据）——"遍历点按钮"那条测试里跳过，
 * 它们各自有专门的用例（要断言结果，不能只是"没报错"）。 */
const DESTRUCTIVE = /删除|清空|恢复|归档|移到回收站/;

let browser;
let page;
/* lastDialog 是最近一次确认框的内容（给断言用）。 */
let lastDialog = '';
/* dialogDecision 控制下一次确认框的动作（默认 accept）。
 * 取消确认的用例把它设为 'dismiss'，handler 用一次后自动复位。 */
let dialogDecision = 'accept';

/* ------------------------------------------------------------------------ */
/* 错误收集                                                                 */
/* ------------------------------------------------------------------------ */

/* errors 收集页面上所有"不该发生"的东西。 */
let errors = [];

/* watch 把 page 的各类异常收进 errors。 */
function watch(p) {
  const list = [];
  p.on('console', (m) => {
    if (m.type() === 'error') { list.push('console error: ' + m.text()); }
  });
  p.on('pageerror', (e) => { list.push('未捕获异常: ' + e.message); });
  p.on('requestfailed', (r) => {
    const err = (r.failure() || {}).errorText || '';
    /* 导航中断（net::ERR_ABORTED）是重定向/取消导致的，不算错误 */
    if (err.indexOf('ERR_ABORTED') >= 0) { return; }
    list.push('请求失败: ' + r.url() + ' ' + err);
  });
  p.on('response', (r) => {
    /* 4xx 也要记 —— 前端把 4xx 变成 console error，光看 console 拿不到是哪个请求 */
    if (r.status() >= 400) {
      list.push('HTTP ' + r.status() + ' ' + r.request().method() + ' ' + r.url());
    }
  });
  return list;
}

/* resetErrors 每个用例开始前清一次 —— 否则上一个用例的错会算到下一个头上。 */
function resetErrors() {
  errors.length = 0;
}

/* assertNoErrors 断言自上次调用以来没有新增错误。 */
function assertNoErrors(label) {
  assert.deepEqual(errors, [], label + '：页面报了错');
}

/* click 点一个元素，断言点完之后没有新增错误。 */
async function click(locator, label) {
  const before = errors.length;
  await locator.click();
  await page.waitForTimeout(250);
  assert.equal(errors.length, before, label + '：点击后新增了错误 -> ' + errors.slice(before).join(' | '));
}

/* ------------------------------------------------------------------------ */
/* 工具                                                                     */
/* ------------------------------------------------------------------------ */

/* gotoView 切到某个视图并等它渲染完。 */
async function gotoView(id) {
  await page.click('.nav-btn[data-view="' + id + '"]');
  await page.waitForTimeout(400);
}

/* text 元素的文本。 */
async function text(sel) {
  return (await page.textContent(sel).catch(() => '')) || '';
}

/* selectProvider 精确选中左栏里的某个 provider。
 *
 * **不能用 `:has-text("minimax")`** —— 那是包含匹配，会连 "minimax-m3" 一起
 * 命中（两个 provider 的名字是前缀关系）。这里逐个比对 textContent。
 */
async function selectProvider(name) {
  const items = await page.$$('#sidebar .side-item');
  for (const it of items) {
    if (((await it.textContent()) || '').trim() === name) {
      await it.click();
      return true;
    }
  }
  return false;
}

/* selectProviderExact 按左栏完整文本精确选中（归档项带 [已归档] 后缀）。 */
async function selectProviderExact(label) {
  const items = await page.$$('#sidebar .side-item');
  for (const it of items) {
    if (((await it.textContent()) || '').trim() === label) {
      await it.click();
      return true;
    }
  }
  return false;
}

/* count 匹配的元素个数。 */
async function count(sel) {
  return (await page.locator(sel).count());
}

/* colIndex 按**列名**给出某一列在 td 序列里的 0-based 索引。
 *
 * 为什么不能写死 `td:nth-child(3)` / `cells[1]`：按位置取列的断言在表**中间**
 * 插一列时会**静默地去测另一列** —— 断言还在跑、还在绿，只是测的不是原来那列。
 * 用量视图的会话明细表加「缓存占比」列时就吃过一次（Go 侧两处「取最后一列」
 * 的断言滑到了新列上，CI 才红）。**列名是契约，位置不是。**
 *
 * 前置条件：`thead th` 与 `tbody td` 一一对应（无 colspan、body 行不以 th 开头）
 * —— 两张表都满足（trash 表 body 是 td.w-check 打头，用量会话表全是 td）。
 */
async function colIndex(tableSel, label) {
  const head = await page.$$eval(`${tableSel} thead th`,
    (ths) => ths.map((t) => (t.textContent || '').trim()));
  const i = head.indexOf(label);
  assert.ok(i >= 0, `${tableSel} 没有「${label}」列（现有列：${head.join(' / ')}）`);
  return i;
}

/* waitSidebarSynced 等前端的会话索引跟服务端对上。
 *
 * 为什么需要：删除操作的耗时随机器和数据量变 —— 演示数据里有个 **45MB**
 * 的巨型会话，把它挪进回收站要写 45MB，慢的机器上 1200ms 根本不够。
 * 下一条用例要是这时候就去抓左栏，会拿到**删除前**的列表，而左栏是按
 * TotalSize 排序的（删除会让 TotalSize 变 → 顺序翻转）→ 按**下标**点
 * 就点错项目（实测：期望 24 个 memory 文件，点到的却是另一个项目的 5 个）。
 *
 * 判据：左栏「全部」那一项写着会话数，跟服务端返回的会话数对上 = 前端刷新完了。
 * （"全部"那一项用的是 state.sessions.length —— 项目筛选只影响主表，
 *   不影响这个数，所以拿它当同步信号是准的。）
 *
 * ⚠️ 回调在**页面里**跑 —— TOKEN 这类 Node 侧的变量必须当参数传进去。 */
async function waitSidebarSynced() {
  await page.waitForFunction(async (token) => {
    const item = document.querySelector('#sidebar .side-item');
    const m = item && /(\d+)\s*个会话/.exec(item.textContent || '');
    if (!m) { return false; }
    const r = await fetch('/api/sessions?token=' + token);
    if (!r.ok) { return false; }
    const api = await r.json();
    return api.sessions.length === Number(m[1]);
  }, TOKEN, { timeout: 60000, polling: 500 });
}

/* PROJECTS_DIR 是会话目录在**宿主**上的路径（容器里是 bind mount）。
 *
 * 有了它，测试可以自己造会话数据 —— 不用依赖前面用例留下的状态。
 * 没设（比如手动跑 node --test）→ 要造数据的用例会跳过。 */
const PROJECTS_DIR = process.env.PROJECTS_DIR || '';

/* getJSON 拉一个 GET 接口的 JSON。 */
async function getJSON(p) {
  const r = await fetch(BASE + p + (p.includes('?') ? '&' : '?') + 'token=' + TOKEN);
  if (!r.ok) { throw new Error(p + ' → HTTP ' + r.status); }
  return await r.json();
}

/* postJSON 发一个 JSON POST。
 *
 * **Content-Type 必须带** —— 写操作受同源闸约束（跨源 403、非 JSON 415）。
 * Origin 不带 → 不拦（curl / 脚本的正常用法）。 */
async function postJSON(p, body) {
  const r = await fetch(BASE + p + '?token=' + TOKEN, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });
  if (!r.ok) { throw new Error(p + ' → HTTP ' + r.status + ' ' + (await r.text())); }
  return await r.json();
}

/* ------------------------------------------------------------------------ */
/* 生命周期                                                                 */
/* ------------------------------------------------------------------------ */

/* initialResp 是首次打开控制台的响应（before() 里 goto 拿到的）。
 *
 * 为什么 goto 放在 before() 而不是第一个用例里：**访问 token 是一次性的**
 * （服务端验证后就把 token 从 URL 里摘掉，改用 cookie）—— 第二次带 token
 * 的 goto 会 401。而"页面打开"这件事是**所有用例的前提**（单跑一个用例时
 * 页面也得在控制台上，reload 才不会在 about:blank 上永远悬着）。 */
let initialResp;

before(async () => {
  assert.ok(BASE, '要设 BASE_URL');
  assert.ok(TOKEN, '要设 TOKEN');

  const exe = process.env.CHROMIUM || findChromium();
  assert.ok(exe, '找不到 chromium 可执行文件（设 CHROMIUM 或装 playwright 浏览器）');

  browser = await chromium.launch({
    headless: true,
    executablePath: exe,
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
    /* Playwright 默认传 `--hide-scrollbars` → 滚动条不占空间（宽高为 0）。
     * 真实桌面浏览器的滚动条**占空间**，编辑器的"文本层 vs 高亮层"同步
     * 缺陷只在占位滚动条下才会暴露 —— 不关掉这个默认参数，那类用例会空转。 */
    ignoreDefaultArgs: ['--hide-scrollbars'],
  });
  page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  /* 默认超时压到 15s：卡住时快速失败并指出是哪个操作（Playwright 默认 30s，
     一旦有用例等满超时，整轮 e2e 要多花好几分钟才报错）。 */
  page.setDefaultTimeout(15000);
  errors = watch(page);
  /* 盯住 setInterval —— 用量页以前每 30 秒轮询一次数据，自动刷新下线后
   * 前端不该再注册任何定时器。这个钩子在页面脚本之前跑。 */
  await page.addInitScript(() => {
    window.__intervals = [];
    const orig = window.setInterval;
    window.setInterval = function (fn, delay, ...rest) {
      window.__intervals.push(delay);
      return orig.call(window, fn, delay, ...rest);
    };
  });
  /* confirm 一律放行（破坏性流程要真跑），同时把内容记下来给断言用。
   * 只能有**一个** dialog handler —— 两个 handler 会抢同一个 dialog
   * ("Cannot accept dialog which is already handled")。 */
  page.on('dialog', (d) => {
    lastDialog = d.message();
    const action = dialogDecision;
    dialogDecision = 'accept';
    if (action === 'dismiss') { d.dismiss().catch(() => {}); }
    else { d.accept().catch(() => {}); }
  });

  initialResp = await page.goto(BASE + '/ui?token=' + TOKEN, { waitUntil: 'networkidle' });

  /* 造两个 provider 配置（提供商视图要有东西可点）。
   *
   * **名字要与遥测种子里的 provider 名对上**（minimax / minimax-m3）——
   * 否则用量表全是占位符，"数字跟着 provider 变"这条根本测不到。
   *
   * 容器里只挂了会话记录，~/.cc-launcher/providers 是空的 → 这里用 API 造
   * （走真实路径：writeGuard 的同源 + JSON content-type 都在）。
   */
  for (const name of ['minimax', 'minimax-m3']) {
    const status = await page.evaluate(async (n) => {
      const resp = await fetch('/api/providers', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name: n,
          content: '{"env":{"ANTHROPIC_BASE_URL":"https://example.invalid","ANTHROPIC_AUTH_TOKEN":"k"}}',
        }),
      });
      return resp.status;
    }, name);
    assert.equal(status, 200, '造 provider ' + name + ' 失败：HTTP ' + status);
  }
});

after(async () => {
  if (browser) { await browser.close(); }
});

/* findChromium 在 playwright 的浏览器缓存里找一个 chromium。 */
function findChromium() {
  const root = path.join(os.homedir(), '.cache', 'ms-playwright');
  if (!fs.existsSync(root)) { return ''; }
  const dirs = fs.readdirSync(root)
    .filter((d) => d.indexOf('chromium-') === 0)
    .sort()
    .reverse();
  for (const d of dirs) {
    for (const rel of ['chrome-linux64/chrome', 'chrome-linux/chrome', 'chrome-mac/Chromium.app/Contents/MacOS/Chromium']) {
      const p = path.join(root, d, rel);
      if (fs.existsSync(p)) { return p; }
    }
  }
  return '';
}

/* ------------------------------------------------------------------------ */
/* 用例                                                                     */
/* ------------------------------------------------------------------------ */

test('页面加载：四个视图都在，没有任何报错', async () => {
  resetErrors();
  assert.equal(initialResp.status(), 200);
  const navs = await page.$$eval('.nav-btn', (ns) => ns.map((n) => n.dataset.view));
  assert.deepEqual(navs, ['usage', 'providers', 'claude', 'sessions']);
  assertNoErrors('加载');
});

/* 会话过期（cookie 失效 / 无 cookie）时浏览器拿到 401 页面，页面上要能直接
 * 输入 token 提交恢复访问。用独立 browser context 模拟"没有 cookie 的新访客"
 * —— 主 page 的 cookie 不受影响（不会打断后续用例）。 */
test('会话过期：401 页面输入 token 提交后进入控制台', async () => {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const p = await ctx.newPage();
  try {
    const r = await p.goto(BASE + '/ui', { waitUntil: 'domcontentloaded' });
    assert.equal(r.status(), 401, '无 cookie 访问 /ui 应 401');

    /* 页面上要有 token 输入框与提交按钮 */
    assert.equal(await p.locator('input[name=token]').count(), 1, '401 页面应有 token 输入框');
    assert.ok(await p.locator('button[type=submit]').count() >= 1, '401 页面应有提交按钮');

    /* 错误 token：留在 401 页面、显示错误提示、地址栏不留 token */
    await p.fill('input[name=token]', 'wrong-token');
    await Promise.all([
      p.waitForNavigation({ waitUntil: 'domcontentloaded' }),
      p.click('button[type=submit]'),
    ]);
    const errBody = (await p.textContent('body')) || '';
    assert.ok(errBody.includes('不正确'), '错误 token 应显示错误提示，实际：' + errBody);
    assert.ok(!p.url().includes('token='), '错误 token 不应留在地址栏：' + p.url());

    /* 正确 token：进入控制台 */
    await p.fill('input[name=token]', TOKEN);
    await Promise.all([
      p.waitForNavigation({ waitUntil: 'domcontentloaded' }),
      p.click('button[type=submit]'),
    ]);
    await p.waitForSelector('.nav-btn', { timeout: 10000 });
    const navs = await p.locator('.nav-btn').count();
    assert.ok(navs >= 4, '提交正确 token 后应进入控制台，nav 按钮数：' + navs);
  } finally {
    await ctx.close();
  }
});

/* 页头的版本号：显示的是**服务这个页面的 daemon 二进制**的版本。
 *
 * 为什么页头要写版本号：daemon 常常比用户手里那份 ccl 旧（用户升级了但没
 * 重启 daemon），页面上写着哪个版本，排查时就不用猜。 */
test('页头：版本号显示在主题开关前面', async () => {
  resetErrors();
  const ver = (await page.locator('#app-version').innerText()).trim();
  assert.ok(/^Version: \S+/.test(ver), '页头应有版本号，实际：' + ver);
  assert.ok(!ver.includes('__APP_VERSION__'), '版本号占位符没被替换：' + ver);

  /* 位置：在主题开关前面 */
  const vBox = await page.locator('#app-version').boundingBox();
  const tBox = await page.locator('#theme-toggle').boundingBox();
  assert.ok(vBox && tBox, '版本号或主题按钮没渲染');
  assert.ok(vBox.x + vBox.width <= tBox.x + 1,
    '版本号应在主题开关前面，实际 version.x=' + vBox.x + ' theme.x=' + tBox.x);
  assertNoErrors('页头版本号');
});

/* visibleButtons 返回视图里**可见**的按钮。
 *
 * 为什么只点可见的：筛选框里的清空按钮（×）在输入框为空时是 hidden 的
 * —— Playwright 的 locator.click() 会一直等到超时，测试会红。
 * 页面没坏，是"所有按钮都点得到"这个假设在新 UI 下不成立。 */
async function visibleButtons(sel) {
  const all = await page.$$(sel);
  const out = [];
  for (const b of all) {
    if (!(await b.isVisible())) { continue; }
    /* 禁用的按钮用户也点不动 —— 跳过（Playwright 点 disabled 会一直等到超时）。
       日历里保留期之外 / 未来的日子就是 disabled 的。 */
    if (!(await b.isEnabled())) { continue; }
    /* 弹层里的按钮不在"视图按钮"的范围里：日历弹层是浮层，有自己的用例。 */
    if (await b.evaluate((el) => !!el.closest('.range-pop'))) { continue; }
    out.push(b);
  }
  return out;
}

test('用量视图：所有按钮点一遍都不报错', async () => {
  resetErrors();
  await gotoView('usage');
  let btns = await visibleButtons('#view-usage button');
  assert.ok(btns.length > 0, '用量视图一个可见按钮都没有');
  for (let i = 0; i < btns.length; i++) {
    btns = await visibleButtons('#view-usage button');
    if (i >= btns.length) { break; }
    const label = (await btns[i].textContent()) || ('#' + i);
    await click(btns[i], '用量视图按钮「' + label.trim() + '」');
  }
  /* 筛选与开关 */
  await page.fill('#f-project', 'cc-launcher');
  await page.waitForTimeout(150);
  await page.fill('#f-project', '');
  await page.waitForTimeout(150);
  assertNoErrors('用量视图筛选');
});

/* 导出：两个按钮都要能下到**真的 CSV 文件**。
 *
 * Go 侧单测验得到 CSV 的内容，验不到"点了按钮会不会真的下到文件"——
 * 那是浏览器的事（href 拼错、Content-Disposition 没生效、页面报错，
 * 都不会让 Go 的测试变红）。 */
test('用量视图：按桶 / 按会话两个导出按钮都能下到 CSV', async () => {
  resetErrors();
  await gotoView('usage');

  const cases = [
    { sel: '#export-buckets', by: 'bucket', kind: 'buckets' },
    { sel: '#export-sessions', by: 'session', kind: 'sessions' },
  ];
  for (const c of cases) {
    const link = page.locator(c.sel);
    assert.equal(await link.count(), 1, '会话明细卡上应有导出按钮 ' + c.sel);

    const href = await link.getAttribute('href');
    assert.ok(href && href.indexOf('/api/stats/export?by=' + c.by) >= 0,
      c.sel + ' 的 href 应指向导出接口，实际：' + href);
    /* 链接要**钉死具体日期**：相对窗口是按请求时刻解析的，页面开着跨过午夜
     * 再点导出，区间会整个平移 —— 屏幕上的数字和文件里的对不上。 */
    assert.ok(href.indexOf('window=custom') >= 0, c.sel + ' 的链接应钉死日期：' + href);
    assert.ok(/from=\d{4}-\d{2}-\d{2}/.test(href) && /to=\d{4}-\d{2}-\d{2}/.test(href),
      c.sel + ' 的链接应带 from/to：' + href);

    const [download] = await Promise.all([
      page.waitForEvent('download'),
      link.click(),
    ]);
    const p = await download.path();
    assert.ok(p, c.sel + ' 没下到文件');
    const buf = fs.readFileSync(p);

    /* BOM：Excel 靠它认出 UTF-8（没有它，中文表头在 Windows Excel 里是乱码） */
    assert.equal(buf.slice(0, 3).toString('hex'), 'efbbbf',
      c.sel + ' 的文件应以 UTF-8 BOM 开头');

    const lines = buf.slice(3).toString('utf8').split('\r\n').filter((l) => l.length > 0);
    assert.ok(lines.length >= 2, c.sel + ' 的文件至少要有表头 + 一行数据，实际 ' + lines.length + ' 行');
    assert.ok(/会话数|会话ID/.test(lines[0]),
      c.sel + ' 的表头应是中文列名，实际：' + lines[0]);

    /* 按桶导出是**小时**粒度：每行的时间形如 "YYYY-MM-DDTHH:00"（比屏幕
     * 趋势图的日柱细），**时间倒排**（最新的在前），**空桶跳过**。
     *
     * **天数不能写死**：前面的用例「所有按钮点一遍」会把预设挨个点一遍，
     * 窗口可能已经是 30 天了 —— 所以从链接里钉死的 from/to 算。 */
    if (c.by === 'bucket') {
      const fm = /from=(\d{4}-\d{2}-\d{2})/.exec(href);
      const tm = /to=(\d{4}-\d{2}-\d{2})/.exec(href);
      assert.ok(fm && tm, '链接里应有 from/to：' + href);
      const from = new Date(fm[1] + 'T00:00:00');
      const to = new Date(tm[1] + 'T00:00:00');
      const days = Math.round((to - from) / 86400000) + 1;
      const rows = lines.slice(1);
      assert.ok(rows.length <= days * 24,
        '导出行数 ' + rows.length + ' 不该超过 24 × ' + days);
      let prev = null;
      for (const l of rows) {
        const m = /^(\d{4}-\d{2}-\d{2}T\d{2}:00),/.exec(l);
        assert.ok(m, '时间列应是小时粒度（YYYY-MM-DDTHH:00），实际：' + l);
        if (prev !== null) {
          assert.ok(prev >= m[1],
            '时间应倒排（最新的在前）：' + prev + ' 出现在 ' + m[1] + ' 之前');
        }
        prev = m[1];
        /* 空桶跳过：四类词元全是 0 的行不该在文件里 */
        const f = l.split(',');
        assert.ok(!(f[2] === '0' && f[3] === '0' && f[4] === '0' && f[5] === '0'),
          '空桶不该出现在导出里：' + l);
      }
    }

    const name = download.suggestedFilename();
    assert.ok(new RegExp('^ccl-usage-' + c.kind + '-\\d{8}-\\d{8}\\.csv$').test(name),
      '文件名应带区间与粒度，实际：' + name);
  }
  assertNoErrors('导出按钮');
});

/* 视图里没有行时，导出按钮必须**置灰**（摘掉 href → 点不动）。
 *
 * 判据是"那个数组是不是空的"，不是"有没有用量"：桶的骨架永远是满的
 * （筛到没数据时是 7 个零桶，与趋势的「表格视图」逐行一致）→ 按桶导出
 * 照样可用；会话数组空了 → 按会话导出置灰。 */
test('用量视图：筛到没数据时，按会话导出按钮置灰', async () => {
  resetErrors();
  await gotoView('usage');

  await page.fill('#f-provider', 'no-such-provider');
  await page.waitForTimeout(900);

  const sessions = page.locator('#export-sessions');
  assert.equal(await sessions.getAttribute('aria-disabled'), 'true',
    '没有会话时按会话导出应置灰');
  assert.equal(await sessions.getAttribute('href'), null,
    '置灰时不该还有 href（否则点得动）');

  /* 恢复 */
  await page.fill('#f-provider', '');
  await page.waitForTimeout(900);
  assert.equal(await sessions.getAttribute('aria-disabled'), null,
    '有数据后按钮该恢复可用');
  assert.ok(await sessions.getAttribute('href'), '恢复后该有 href');
  assertNoErrors('导出按钮置灰');
});

test('用量视图：筛选框的清空按钮能清掉筛选', async () => {
  resetErrors();
  await gotoView('usage');

  const input = page.locator('#f-project');
  const clear = page.locator('.clear[data-clear-for="f-project"]');

  /* 空的时候不该有清空按钮可点 */
  assert.equal(await clear.count(), 1, '清空按钮不在 DOM 里');
  assert.ok(!(await clear.isVisible()), '输入框为空时不该出现清空按钮');

  /* 记下打到 /api/stats 的请求 —— 清空后不该再带 project 参数 */
  const reqs = [];
  const onReq = (r) => { if (r.url().includes('/api/stats')) { reqs.push(r.url()); } };
  page.on('request', onReq);

  await input.fill('cc-launcher');
  await page.waitForTimeout(600);           /* 等 350ms 的防抖过去 */
  assert.ok(await clear.isVisible(), '输入框有内容时清空按钮该出现');
  assert.ok(reqs.filter((u) => u.includes('project=')).length > 0, '该打出带 project 的请求');

  reqs.length = 0;
  await clear.click();
  await page.waitForTimeout(600);
  page.off('request', onReq);

  assert.equal(await input.inputValue(), '', '清空后输入框应为空');
  assert.ok(!(await clear.isVisible()), '清空后清空按钮该消失');
  assert.equal(reqs.filter((u) => u.includes('project=')).length, 0, '清空后的请求不该再带 project');
  assertNoErrors('用量视图清空按钮');
});

test('用量视图：不再周期性刷新', async () => {
  resetErrors();
  await gotoView('usage');

  /* 自动刷新开关已经下线 */
  assert.equal(await page.locator('#auto').count(), 0, '自动刷新开关不该还在');
  assert.equal(await page.locator('#generated-at').count(), 0, '「更新于 …」不该再有独立元素');

  /* 首次加载（用量视图是默认视图）之后：不该注册任何定时器
   * （以前这里是 30000 —— 每 30 秒轮询一次 /api/stats） */
  const atLoad = await page.evaluate(() => window.__intervals || []);
  assert.deepEqual(atLoad, [], '用量视图不该注册 setInterval');

  /* 切走再切回：也不该注册定时器
   * （清空数组放在切到 sessions **之后** —— 只看"切回用量视图"这一段，
   *   别的视图将来加了定时器也不该让这条用例红） */
  await page.click('.nav-btn[data-view="sessions"]');
  await page.waitForTimeout(300);
  await page.evaluate(() => { window.__intervals = []; });
  await page.click('.nav-btn[data-view="usage"]');
  await page.waitForTimeout(300);
  const afterSwitch = await page.evaluate(() => window.__intervals || []);
  assert.deepEqual(afterSwitch, [], '切回用量视图时不该注册 setInterval');

  /* 停在页面上不动也不该自己发请求 */
  await page.waitForTimeout(600);        /* 先把上一条用例遗留的防抖放完 */
  const reqs = [];
  const onReq = (r) => { if (r.url().includes('/api/stats')) { reqs.push(r.url()); } };
  page.on('request', onReq);
  await page.waitForTimeout(3000);
  page.off('request', onReq);
  assert.equal(reqs.length, 0, '用量页停留时不该自己发 /api/stats 请求');

  assertNoErrors('用量视图自动刷新');
});

/* ensureChartVisible 保证趋势图是**可见**的（不是表格视图）。
 *
 * 为什么需要：前面的"遍历点按钮"用例会点掉「表格视图」开关 —— 那之后
 * #trend 是 hidden 的，waitForSelector('#trend svg') 会一直等到超时
 * （元素存在但不可见）。这不是图表坏了，是上一条用例留下的状态。 */
async function ensureChartVisible() {
  const hidden = await page.locator('#trend').evaluate((el) => el.hidden);
  if (hidden) {
    await page.click('#trend-toggle');
    await page.waitForTimeout(400);
  }
  await page.waitForSelector('#trend svg', { timeout: 15000 });
  await page.waitForTimeout(400);
}

test('用量趋势：单轴堆叠柱（没有 cost 线、没有右轴）', async () => {
  resetErrors();
  await gotoView('usage');
  await ensureChartVisible();

  /* 轴标题：只有一根轴，标的是词元 */
  const titles = await page.$$eval('#trend svg text.axis-title', (ts) => ts.map((t) => t.textContent));
  assert.deepEqual(titles, ['词元'], '趋势图轴标题应只有「词元」：' + titles.join(','));

  /* 单轴 = 左 3 个刻度、**右 0 个**（双轴时右轴有 3 个）。
     这条断言守的是"没有第二根轴" —— cost 已整体删除。 */
  const anchors = await page.$$eval('#trend svg text.tick', (ts) => ts.map((t) => t.getAttribute('text-anchor')));
  const left = anchors.filter((a) => a === 'end').length;
  const right = anchors.filter((a) => a === 'start').length;
  assert.equal(left, 3, '左轴刻度数不对（应为 3）');
  assert.equal(right, 0, '右轴不该有刻度（cost 已删除）');

  /* 图例：4 个词元系列，**没有 cost** */
  const legend = await text('#legend');
  for (const want of ['输入', '输出', '缓存写入', '缓存读取']) {
    assert.ok(legend.includes(want), '图例里没有 ' + want + '：' + legend);
  }
  assert.ok(!legend.includes('cost'), '图例里不该有 cost：' + legend);
  assertNoErrors('趋势图渲染');
});

/* 有量的段至少 1px 高，且段与段之间不留缝。
 *
 * 为什么要有这条：
 *   段与段之间原来留 2px 的表面缝，而缝是从**段自己的高度**里扣的 —— 真高不足
 *   2px 的段（缓存读取上亿、输出只有几十万 → 输出真高 0.7px）会被缝整个吃掉
 *   → 那一项**彻底不画**。读者扫一眼会以为那天没有输出 token（tooltip 里其实
 *   有那个数）。所以规矩是：**有量就至少 1px**，而且**不留缝**（各段严丝合缝，
 *   靠颜色分界）。
 *
 * 这条断言盯的是**渲染出来的段高**，不是段数 —— 老实现里被吃掉的段仍然在
 * DOM 里（height=0），所以数段数抓不到它。 */
test('用量趋势：有量的段至少 1px 高，且段间不留缝', async () => {
  resetErrors();
  await gotoView('usage');
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(800);
  await ensureChartVisible();

  const stats = await getJSON('/api/stats?window=7d');
  const buckets = stats.buckets || [];

  const bars = await page.$$eval('#trend .bar', (gs) => gs.map((g) => {
    const segs = [...g.querySelectorAll('.seg')].map((s) => s.getBoundingClientRect());
    const gaps = [];
    for (let k = 1; k < segs.length; k++) {
      gaps.push(segs[k - 1].top - segs[k].bottom);
    }
    return {
      count: segs.length,
      heights: segs.map((r) => r.height),
      gaps,
    };
  }));
  assert.equal(bars.length, buckets.length,
    '柱子数应与桶数一致，实际 ' + bars.length + ' vs ' + buckets.length);

  const KEYS = ['input', 'output', 'cache_creation', 'cache_read'];
  let checked = 0;
  for (let i = 0; i < buckets.length; i++) {
    const nonZero = KEYS.filter((k) => (buckets[i][k] || 0) > 0).length;
    assert.equal(bars[i].count, nonZero,
      '第 ' + i + ' 桶（' + buckets[i].label + '）该有 ' + nonZero + ' 段，实际 ' + bars[i].count);
    for (const h of bars[i].heights) {
      assert.ok(h >= 0.99,
        '第 ' + i + ' 桶（' + buckets[i].label + '）有一段只有 ' + h + 'px 高（有量就至少 1px）');
      checked++;
    }
    /* 段与段之间不留缝（严丝合缝，靠颜色分界）。留 0.5px 的余量给浏览器
       的亚像素取整。 */
    for (const g of bars[i].gaps) {
      assert.ok(g < 0.5,
        '第 ' + i + ' 桶（' + buckets[i].label + '）的段间还有 ' + g + 'px 的缝（不该留缝）');
    }
  }
  assert.ok(checked > 0, '一条段都没断言到（合成数据里没有有量的桶？）');
  assertNoErrors('趋势图段高');
});

test('用量趋势：悬停柱子给出该桶的全部明细（不必精确落到某一段）', async () => {
  resetErrors();
  await gotoView('usage');
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(800);
  await ensureChartVisible();

  /* 从 API 拿桶数据，挑一个**有量**的桶悬停。
   *
   * 零值行现在整行不渲染（usage-custom-range-tooltip §D7），所以不能再断言
   * "六个名字全在" —— 合成种子的 cache_creation 恒为 0，「缓存写入」行本来就
   * 该缺席；空桶更是只剩一行「无用量」。 */
  const stats = await getJSON('/api/stats?window=7d');
  const buckets = stats.buckets || [];
  const total = (b) => (b.input || 0) + (b.output || 0) + (b.cache_creation || 0) + (b.cache_read || 0);
  /* 挑**总量最大**的桶：它必然有大数（能验进位写法），且四个分项里非零的最多 */
  let idx = -1;
  let maxTok = 0;
  buckets.forEach((b, i) => { if (total(b) > maxTok) { maxTok = total(b); idx = i; } });
  assert.ok(idx >= 0, '合成数据里找不到有量的桶：' + JSON.stringify(buckets.map((b) => b.label)));

  const bars = page.locator('#trend .bar .hit');
  const box = await bars.nth(idx).boundingBox();
  /* 位置取柱子中段：那里通常只有"缓存读取"一段，
     旧的段级 tooltip 在这里只会给出"缓存读取"一个数。 */
  await page.mouse.move(box.x + box.width / 2, box.y + box.height * 0.5);
  await page.waitForTimeout(300);

  const tip = page.locator('#tooltip');
  assert.equal(await tip.getAttribute('hidden'), null, '悬停柱子没出 tooltip');
  const txt = await tip.innerText();

  /* 期望行名**由 API 数据推出来**（总词元置顶 → 缓存占比 → 非零分项 → 会话数），
     逐行比对：既验"全部明细都在"，也验"零值行整行不渲染"。
     「缓存占比」是**派生指标**（不是某一类词元的计数），所以它**不参与**
     "零值行省略" —— 省略了就回到"读者自己拿两个数做除法"的老问题。 */
  const expected = ['总词元', '缓存占比'];
  for (const [key, label] of [['input', '输入'], ['output', '输出'],
    ['cache_creation', '缓存写入'], ['cache_read', '缓存读取']]) {
    if ((buckets[idx][key] || 0) > 0) { expected.push(label); }
  }
  if ((buckets[idx].sessions || 0) > 0) { expected.push('会话数'); }
  const names = await page.$$eval('#tooltip .tt-row .tt-name', (els) => els.map((e) => e.textContent.trim()));
  assert.deepEqual(names, expected, '气泡行应与该桶的非零分项一一对应');

  /* 种子数据的 cache_creation 恒为 0 → 该行必须**整行不渲染** */
  assert.ok(!txt.includes('缓存写入'), '零值行（缓存写入）不该渲染：' + txt);

  /* cost 已整体删除：tooltip 里也不该有任何成本数字 */
  assert.ok(!txt.includes('cost') && !txt.includes('$'), 'tooltip 里不该有 cost：' + txt);

  /* 数值必须**做进位处理**：与 KPI 卡、与 CLI 的 humanizeTokens 同一套写法
     （后端 999500 就跳成 1.00M，不出现 "1000K"）。这里断言两件事：
     出现了 K/M 量级，且没有原始的 4 位以上数字。 */
  assert.ok(/[KM]/.test(txt), 'tooltip 里的数值应做进位处理（出现 K/M）：' + txt);
  assert.ok(!/\d{4,}/.test(txt), 'tooltip 里不该有原始大数字（应做进位处理）：' + txt);
  assertNoErrors('趋势图悬停');
});

test('用量趋势：筛选是精确匹配（provider 前缀不再命中别的 provider）', async () => {
  resetErrors();
  await gotoView('usage');
  await ensureChartVisible();

  await page.fill('#f-provider', 'minimax');
  await page.press('#f-provider', 'Enter');
  await page.waitForTimeout(1200);
  const provIdx = await colIndex('#sessions table', '提供商');
  const exact = await page.$$eval('#sessions tbody tr', (trs, n) =>
    [...new Set(trs.map((tr) => {
      const td = tr.querySelectorAll('td')[n];
      return td ? td.textContent.trim() : '';
    }))].filter(Boolean), provIdx);
  assert.deepEqual(exact, ['minimax'], 'provider=minimax 应只命中 minimax 本身，实际：' + exact.join(','));

  /* 前缀不再命中 —— 精确匹配的核心断言 */
  await page.fill('#f-provider', 'mini');
  await page.press('#f-provider', 'Enter');
  await page.waitForTimeout(1200);
  const rows = await count('#sessions tbody tr');
  assert.equal(rows, 0, 'provider=mini（只是前缀）不该命中任何行，实际 ' + rows + ' 行');

  await page.fill('#f-provider', '');
  await page.press('#f-provider', 'Enter');
  await page.waitForTimeout(800);
  assertNoErrors('趋势图筛选');
});

test('提供商视图：所有按钮点一遍都不报错', async () => {
  resetErrors();
  await gotoView('providers');
  const btns = await page.$$('#view-providers button');
  for (let i = 0; i < btns.length; i++) {
    const btns2 = await page.$$('#view-providers button');
    if (i >= btns2.length) { break; }
    const label = (await btns2[i].textContent()) || ('#' + i);
    if (DESTRUCTIVE.test(label)) { continue; }
    if (!(await btns2[i].isEnabled())) { continue; }
    /* 跳过**额度卡**里的按钮：测试造的 provider 没有额度接口，点「刷新」
     * 必然 400（"这个 provider 没有额度接口"）—— 那是**既有行为**，不是页面
     * 的 bug（额度接口的契约就是 422/400，见 spec/quota-read-endpoint）。
     *
     * 顺带说一句：这个用例以前是**空转**的 —— 容器里没有 provider 配置，
     * 左栏是空的，一个按钮都点不到（覆盖率看着是有的，其实什么都没测）。
     * 现在 before() 里造了 provider，它才真的在点按钮。
     *
     * 用量卡的「刷新」不在跳过范围内 —— 它只读本地遥测库，不会失败。
     */
    const inQuotaCard = await btns2[i].evaluate((b) => !!b.closest('.quota-card'));
    if (inQuotaCard) { continue; }
    await click(btns2[i], '提供商视图按钮「' + label.trim() + '」');
  }
  assertNoErrors('提供商视图');
});

test('Claude 视图：所有按钮点一遍都不报错', async () => {
  resetErrors();
  await gotoView('claude');
  const btns = await page.$$('#view-claude button');
  for (let i = 0; i < btns.length; i++) {
    const btns2 = await page.$$('#view-claude button');
    if (i >= btns2.length) { break; }
    const label = (await btns2[i].textContent()) || ('#' + i);
    if (DESTRUCTIVE.test(label)) { continue; }
    if (!(await btns2[i].isEnabled())) { continue; }
    await click(btns2[i], 'Claude 视图按钮「' + label.trim() + '」');
  }
  assertNoErrors('Claude 视图');
});

test('Claude 视图：编辑器双向滚动时高亮层与文本层保持同步', async () => {
  resetErrors();
  await gotoView('claude');

  /* 造一段"又宽又长"的 CLAUDE.md，让编辑器同时出现横、竖滚动条。
   * 只改容器里的合成 HOME（`/home/test/.claude`），不碰真实数据。 */
  const orig = await getJSON('/api/claude/file/claude-md');
  const longText = Array.from({ length: 60 },
    (_, i) => 'line ' + i + ' ' + 'x'.repeat(300)).join('\n');
  const put = await fetch(BASE + '/api/claude/file/claude-md?token=' + TOKEN, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json', 'If-Match': orig.etag },
    body: JSON.stringify({ content: longText }),
  });
  assert.equal(put.status, 200, '写入长 CLAUDE.md 失败：HTTP ' + put.status);
  const putBody = await put.json();

  try {
    /* 点左栏 CLAUDE.md 重新加载（编辑器此时还是旧内容） */
    const items = await page.$$('#sidebar .side-item');
    let clicked = false;
    for (const it of items) {
      if (((await it.textContent()) || '').includes('CLAUDE.md')) {
        await it.click();
        clicked = true;
        break;
      }
    }
    assert.ok(clicked, '左栏找不到 CLAUDE.md');
    /* 条件等待内容加载完（别用固定 sleep —— 慢机器上会偶发失败） */
    await page.waitForFunction(() => {
      const ta = document.querySelector('#view-claude .editor textarea');
      return !!(ta && ta.value.indexOf('line 59 ') >= 0);
    }, { timeout: 10000 });

    /* 滚到最右下。真实滚动会异步触发 scroll 事件，等两帧让它同步完再读。 */
    const before = await page.evaluate(() => {
      const ta = document.querySelector('#view-claude .editor textarea');
      const pre = document.querySelector('#view-claude .editor pre.hl');
      if (!ta || !pre) { return { error: '找不到编辑器' }; }
      const gutterW = ta.offsetWidth - ta.clientWidth;
      const gutterH = ta.offsetHeight - ta.clientHeight;
      ta.scrollTop = 1e9;
      ta.scrollLeft = 1e9;
      return { gutterW, gutterH };
    });
    assert.equal(before.error, undefined, before.error);
    /* 前置条件：滚动条真的占位 —— 否则这条用例空转（测不到错位） */
    assert.ok(before.gutterW > 0 && before.gutterH > 0,
      '滚动条没有占位，用例空转（gutter=' + before.gutterW + 'x' + before.gutterH + '）');
    await page.evaluate(() => new Promise((resolve) => {
      requestAnimationFrame(() => requestAnimationFrame(resolve));
    }));

    const pos = await page.evaluate(() => {
      const ta = document.querySelector('#view-claude .editor textarea');
      const pre = document.querySelector('#view-claude .editor pre.hl');
      return {
        taTop: ta.scrollTop, preTop: pre.scrollTop,
        taLeft: ta.scrollLeft, preLeft: pre.scrollLeft,
      };
    });
    assert.ok(pos.taTop > 0 && pos.taLeft > 0,
      '没有滚到右下（top=' + pos.taTop + ', left=' + pos.taLeft + '）');
    /* 高亮层被滚动条占位差截断时，滚到底会差一个滚动条高度/宽度 →
     * 最下方/最右方的文本与选择高亮错位 */
    assert.equal(pos.preTop, pos.taTop,
      '竖向滚动不同步：pre=' + pos.preTop + ' vs textarea=' + pos.taTop);
    assert.equal(pos.preLeft, pos.taLeft,
      '横向滚动不同步：pre=' + pos.preLeft + ' vs textarea=' + pos.taLeft);
    assertNoErrors('编辑器滚动');
  } finally {
    /* 还原原内容（容器 HOME，别影响后续用例的视图状态） */
    await fetch(BASE + '/api/claude/file/claude-md?token=' + TOKEN, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'If-Match': putBody.etag },
      body: JSON.stringify({ content: orig.content }),
    }).catch(() => {});
  }
});

test('会话视图：刷新、排序、筛选都不报错', async () => {
  resetErrors();
  await gotoView('sessions');
  await click(page.locator('#view-sessions .toolbar button', { hasText: '刷新' }), '刷新');

  /* 每个表头排序按钮都点一遍。
   *
   * **必须用 locator 而不是 elementHandle**：点一下表格就重渲染了，
   * 旧的 elementHandle 会脱离 DOM（"Element is not attached to the DOM"）。
   * locator 每次动作时重新解析 ✓ */
  const sortCount = await count('#view-sessions thead .sort-btn');
  assert.ok(sortCount >= 3, '可排序的列少于 3 个');
  for (let i = 0; i < sortCount; i++) {
    await click(page.locator('#view-sessions thead .sort-btn').nth(i), '排序按钮');
  }

  /* 左栏项目筛选：点一个项目 → 标题行要跟着变 → 再点回「全部」 */
  const items = await page.$$('#sidebar .side-item');
  assert.ok(items.length >= 2, '左栏项目少于 2 个');
  const allRows = await count('#view-sessions tbody tr');
  await click(items[1], '左栏项目');

  /* 标题行必须显示**当前筛选**的项目与它的会话数（不能一直显示全局总数） */
  const head = await text('#view-sessions .page-head');
  assert.ok(/\/|\.\.\./.test(head), '标题行没显示项目路径：' + head);
  const rows = await count('#view-sessions tbody tr');
  assert.ok(rows > 0 && rows < allRows,
    '筛选后表格行数没变（还是全局的）：' + rows + ' vs ' + allRows);

  await click((await page.$$('#sidebar .side-item'))[0], '左栏「全部」');
  assert.equal(await count('#view-sessions tbody tr'), allRows, '回到「全部」行数不对');
  assertNoErrors('会话视图浏览');
});

test('会话视图：勾选 → 汇总条 → 移到回收站 → 计数变化', async () => {
  resetErrors();
  await gotoView('sessions');
  const before = await text('#view-sessions .toolbar button:last-child');
  const boxes = await page.$$('#view-sessions tbody input[type=checkbox]');
  assert.ok(boxes.length > 0, '会话表里没有复选框');
  await boxes[0].click();
  await page.waitForTimeout(200);
  const sel = await text('#view-sessions .sel-text');
  assert.ok(/已选 1 项/.test(sel), '汇总条没反映勾选：' + sel);

  await click(page.locator('#view-sessions .sel-bar button', { hasText: '移到回收站' }), '移到回收站');
  await page.waitForTimeout(900);
  const after = await text('#view-sessions .toolbar button:last-child');
  assert.notEqual(before, after, '回收站计数没变（删除后没刷新回收站）');
  assertNoErrors('勾选删除');
});

test('会话视图：阈值删除的按钮文案跟着天数变', async () => {
  resetErrors();
  await gotoView('sessions');
  const input = page.locator('#prune-days');
  await input.fill('45');
  await page.waitForTimeout(150);
  const label = await text('#view-sessions .toolbar button.btn.danger');
  assert.ok(/45/.test(label), '按钮文案没跟着天数变：' + label);
  assert.ok(/天前的会话/.test(label), '按钮文案没说明删什么：' + label);

  /* 真跑一次（days=1 → 演示数据里 1 天前的老会话会被删） */
  await input.fill('1');
  await page.waitForTimeout(150);
  /* 删除前的「全部」计数 —— 删完会变小，用它当"这次删除落地了"的信号。
   *
   * **别用固定等待**：这次删的是 45MB 的巨型会话（挪进回收站要写 45MB），
   * 耗时随机器和数据量变 —— 1200ms 在慢的机器上不够，删除还在飞的时候
   * 下一条用例就去抓左栏 → 拿到**删除前**的列表，而左栏按 TotalSize 排序
   * （删除会让 TotalSize 变 → 顺序翻转）→ 按下标点就点错项目。
   *
   * 判据要**两个**一起成立才算这次删除落地了：计数变了（前端按新索引重渲染了）
   * **且**状态栏报了结论。状态栏那半句要宽松些 —— 演示数据里若没有超过 N 天的
   * 会话，服务端会说"没有超过 N 天的会话"（那也是结论，不是卡住）。 */
  const beforeAll = await text('#sidebar .side-item .sub');
  await click(page.locator('#view-sessions .toolbar button.btn.danger'), '阈值删除');
  try {
    await page.waitForFunction((prev) => {
      const el = document.querySelector('#sidebar .side-item .sub');
      const s = document.getElementById('sessions-status');
      const st = (s && s.textContent) || '';
      return (!!el && el.textContent !== prev) && /已删除|失败|没有超过/.test(st);
    }, beforeAll, { timeout: 60000 });
  } catch (e) {
    const st = await text('#sessions-status');
    const now = await text('#sidebar .side-item .sub');
    assert.fail('阈值删除没落地：状态栏「' + st + '」，左栏「' + now + '」（删除前「' + beforeAll + '」）：' + e.message);
  }
  assertNoErrors('阈值删除');
});

/* 状态栏必须有 id —— setStatus() 靠它直接改 DOM。
 *
 * 少了这个 id，setStatus 的 DOM 更新路径就是死代码 → **不跟重新渲染的提示
 * 永远不显示**：天数填 0（"天数必须 ≥ 1"）、没有可删的会话（"没有超过 N 天的
 * 会话"）—— 用户点了没反应，也没有任何解释（2026-12-03 实施时发现）。 */
test('会话视图：阈值删除的非法天数要有提示（状态栏不是死的）', async () => {
  resetErrors();
  await gotoView('sessions');
  const input = page.locator('#prune-days');
  await input.fill('0');
  await page.waitForTimeout(150);
  await click(page.locator('#view-sessions .toolbar button.btn.danger'), '阈值删除（天数=0）');
  await page.waitForTimeout(400);
  const st = await text('#sessions-status');
  assert.ok(/天数必须/.test(st), '天数填 0 没有提示（状态栏「' + st + '」）');
  assertNoErrors('阈值删除非法天数');
});

test('会话视图：整项目删除（确认框要报 memory 文件数）', async () => {
  resetErrors();
  await gotoView('sessions');

  /* 先等前端跟服务端对上 —— 前一条用例刚删过一批会话，左栏可能还是旧的 */
  await waitSidebarSynced();

  /* 挑一个**有 memory 文件**的项目 —— 确认框要报它。
   * （没 memory 的项目不该提 memory：确认框只在真的有 memory 时才加那句警告） */
  const api = await (await fetch(BASE + '/api/sessions?token=' + TOKEN)).json();
  const idx = api.projects.findIndex((p) => p.memory_files > 0);
  assert.ok(idx >= 0, '演示数据里没有带 memory 文件的项目');
  const memCount = api.projects[idx].memory_files;
  const wantId = api.projects[idx].id;

  /* 左栏第 0 项是「全部」，项目项从第 1 项开始。
   *
   * **先切到「全部」** —— 左栏项目项是 **toggle**（再点一次切回「全部」），
   * 而用例共享同一个页面，前面的用例可能已把筛选停在某个项目上了。
   * 不先归位的话，这里点下去可能反而切走。 */
  await click((await page.$$('#sidebar .side-item'))[0], '左栏「全部」');
  await page.waitForTimeout(400);
  /* 按**项目 ID** 找那一项，不按**下标**。
   *
   * 为什么：左栏按 TotalSize 排序，而删除会让 TotalSize 变 → 顺序翻转。
   * 用下标定位的前提是"左栏顺序与服务端一致"，而这条前提在**删除进行中**
   * 就不成立了（前端刷新完之前，左栏可能正在重排）。项目 ID 挂在按钮上
   * （data-project-id），定位与顺序无关。 */
  const projBtn = page.locator('#sidebar .side-item[data-project-id="' + wantId + '"]');
  assert.equal(await projBtn.count(), 1, '左栏里找不到项目 ' + wantId);
  await click(projBtn, '左栏项目');
  await page.waitForTimeout(400);

  /* 捕获确认框的内容（全局 dialog handler 负责 accept，这里只记内容） */
  lastDialog = '';
  await page.click('#view-sessions .toolbar button.btn.danger');
  await page.waitForTimeout(1200);
  assert.ok(lastDialog.length > 0, '整项目删除没有确认框');
  assert.ok(/会话/.test(lastDialog), '确认框没说要删会话：' + lastDialog);
  /* memory 是长期记忆，确认框必须报出**数量** */
  assert.ok(new RegExp(memCount + ' 个 memory 文件').test(lastDialog),
    '确认框没报 memory 文件数（应为 ' + memCount + '）：' + lastDialog);

  /* 回收站里那个**项目条目**：标题是「—」（它没有会话标题），路径在「项目」列。 */
  await gotoView('sessions');
  await page.waitForTimeout(600);
  const projRow = page.locator('#sessions-trash tbody tr[data-kind="project"]').first();
  assert.ok(await projRow.count() > 0, '回收站里没有项目条目');
  const cells = await projRow.locator('td').allTextContents();
  const projIdx = await colIndex('#sessions-trash', '项目');
  const titleIdx = await colIndex('#sessions-trash', '标题');
  const projectText = (cells[projIdx] || '').trim();
  const titleText = (cells[titleIdx] || '').trim();
  assert.ok(projectText.length > 0, '项目条目的「项目」列是空的');
  assert.equal(titleText, '—', '项目条目的标题应该是「—」：' + titleText);
  assertNoErrors('整项目删除');
});

/* 「项目」列的规则：**只在「全部」视图下有**，且**排在最前**（左栏是项目列表，
 * 项目在第一）。选中某个项目时两张表都没有这一列 —— 条目都来自那一个项目，
 * 而标题行已经写着它的路径了。 */
test('会话视图：「项目」列只在全部视图出现，且排在最前', async () => {
  resetErrors();
  await gotoView('sessions');
  /* 左栏第 0 项是「全部」，项目项从第 1 项开始。
   *
   * **每次都重新取句柄** —— 点一下就重渲染，左栏被重建，之前拿到的句柄就
   * 脱离 DOM 了（"Element is not attached to the DOM"）。 */
  await click((await page.$$('#sidebar .side-item'))[0], '左栏「全部」');
  await page.waitForTimeout(600);

  const head = await page.$$eval(
    '#view-sessions table:not(.trash-table) thead th',
    (ths) => ths.map(th => th.textContent.trim()));
  const i = head.indexOf('项目');
  assert.ok(i >= 0, '全部视图下会话表没有「项目」列：' + head.join('/'));
  assert.equal(i, 1, '「项目」列没排在最前（标题之前）：' + head.join('/'));

  /* 切到单个项目 → 这一列应该消失 */
  await click((await page.$$('#sidebar .side-item'))[1], '左栏项目');
  await page.waitForTimeout(600);
  /* 确认真的切到项目视图了（项目项是 toggle，状态可能来自前面的用例） */
  const sel = await page.$$eval('#sidebar .side-item[aria-selected="true"]',
    (els) => els.map(e => e.textContent.trim()));
  assert.ok(sel.length === 1 && !/全部/.test(sel[0]), '没切到项目视图：' + sel.join('/'));
  const head2 = await page.$$eval(
    '#view-sessions table:not(.trash-table) thead th',
    (ths) => ths.map(th => th.textContent.trim()));
  assert.ok(!head2.includes('项目'), '单项目视图下会话表还有「项目」列：' + head2.join('/'));
  assert.ok(head2.includes('标题'), '会话表少了「标题」列：' + head2.join('/'));
  assertNoErrors('会话视图的列');
});

/* 单项目视图下，**回收站表**也不该有「项目」列（与会话表同一套规则）。 */
test('回收站：单项目视图下没有「项目」列', async () => {
  resetErrors();
  await gotoView('sessions');
  /* **先切到「全部」**。
   *
   * 左栏的项目项是 **toggle**（再点一次就切回「全部」），而 e2e 的用例**共享
   * 同一个页面** —— 前面的用例可能已经把筛选停在某个项目上了，这时直接点
   * 项目项反而会把它 toggle 回「全部」。 */
  await click((await page.$$('#sidebar .side-item'))[0], '左栏「全部」');
  await page.waitForTimeout(400);
  await click((await page.$$('#sidebar .side-item'))[1], '左栏项目');
  await page.waitForTimeout(600);
  /* 确认真的切到某个项目了（不是「全部」） */
  const sel = await page.$$eval('#sidebar .side-item[aria-selected="true"]',
    (els) => els.map(e => e.textContent.trim()));
  assert.ok(sel.length === 1 && !/全部/.test(sel[0]), '没切到项目视图：' + sel.join('/'));

  /* 删一个会话 → 回收站里才有本项目的条目 */
  await page.click('#view-sessions tbody input[type="checkbox"]');
  await page.waitForTimeout(300);
  await click(page.locator('#view-sessions .sel-bar button', { hasText: '移到回收站' }), '移到回收站');
  await page.waitForTimeout(1200);

  const trashHead = await page.$$eval('#sessions-trash thead th',
    (ths) => ths.map(th => th.textContent.trim()));
  assert.ok(trashHead.length > 0, '回收站表没渲染');
  assert.ok(!trashHead.includes('项目'), '单项目视图下回收站表还有「项目」列：' + trashHead.join('/'));
  assertNoErrors('回收站的列');
});

test('会话视图：回收站入口 → 定位到页面底部 → 恢复 → 清空', async () => {
  resetErrors();
  await gotoView('sessions');
  /* 回收站入口：有条目就定位到底部的面板；没条目就**不挂空面板**，
   * 只在状态行说一句话（2026-11-30 用户指出过"每个项目下面都挂提示"）。 */
  await click(page.locator('#view-sessions .toolbar button', { hasText: '回收站' }), '回收站入口');
  await page.waitForTimeout(900);

  if (await count('#sessions-trash') === 1) {
    const scrolled = await page.evaluate(() => window.scrollY);
    const maxScroll = await page.evaluate(() => document.body.scrollHeight - window.innerHeight);
    assert.ok(scrolled > 0 || maxScroll <= 0, '点了回收站没定位到页面底部（scrollY=' + scrolled + '）');
  } else {
    const st = await text('#view-sessions .hint');
    assert.ok(/回收站是空的|没有可恢复的条目/.test(st), '回收站为空时该给提示：' + st);
  }

  /* 恢复（有条目才点）——用 locator：恢复后面板会重渲染，旧的句柄会脱离 DOM */
  const restores = page.locator('#sessions-trash tbody button');
  if (await restores.count()) {
    await click(restores.first(), '恢复');
    await page.waitForTimeout(1200);
    const status = await text('#view-sessions .hint');
    assert.ok(!/失败/.test(status), '恢复失败：' + status);
  }

  /* 立即清空 */
  const empties = page.locator('#sessions-trash button.btn.danger');
  if (await empties.count()) {
    await click(empties.first(), '立即清空');
    await page.waitForTimeout(900);
    /* 清空后**面板整个消失**（没有条目就不挂空面板） */
    assert.equal(await count('#sessions-trash'), 0, '清空后不该还挂着回收站面板');
  }
  assertNoErrors('回收站');
});

test('回收站按项目过滤：项目视图只显示那个项目的条目', async () => {
  resetErrors();
  await gotoView('sessions');

  /* 先回到「全部」：项目项的点击是**切换**语义（再点一次取消选中），
   * 上一个用例结束时可能还选着某个项目 → 直接点会把它**取消**掉。
   *
   * 项目 ID 从**页面元素**上取（不要从新拉的 API 取）——
   * 删除会改变体积 → API 的项目排序会变 → 索引对不上（2026-11-30 实测踩到）。 */
  /* 用 locator（不是 elementHandle）：两次点击之间页面会重渲染，
   * 旧的句柄会脱离 DOM（Playwright 会一直等到超时）。 */
  const items = page.locator('#sidebar .side-item');
  await click(items.nth(0), '左栏「全部」（重置）');
  const projId = await items.nth(2).getAttribute('data-project-id');
  await click(items.nth(2), '左栏项目（第二个）');

  /* 项目视图里也有回收站入口 */
  assert.ok(await count('#view-sessions .toolbar button:has-text("回收站")') > 0,
    '项目视图该有回收站入口');
  assert.equal(await count('#view-sessions .toolbar button:has-text("删除整个项目")'), 1,
    '选中项目时该有「删除整个项目」按钮');

  /* 面板里的条目**只属于这个项目** */
  const rows = await page.$$eval('#sessions-trash tbody tr',
    (ns) => ns.map((n) => n.getAttribute('data-project-id')));
  for (const pid of rows) {
    assert.equal(pid, projId, '回收站面板里混进了别的项目的条目：' + pid);
  }
  assertNoErrors('回收站过滤');
});

test('恢复后修改时间不变（跨设备恢复走的是复制路径）', async () => {
  resetErrors();
  await gotoView('sessions');

  /* 从**页面表格**里挑一行（页面的状态与 API 可能差一拍）；
   * 时间从 API 取绝对值 —— 页面上的相对时间会随时钟变。 */
  const row = page.locator('#view-sessions tbody tr').first();
  const id0 = (await row.locator('td.mono').textContent()).trim();
  const api1 = await (await fetch(BASE + '/api/sessions?token=' + TOKEN)).json();
  const target = api1.sessions.find((s) => s.id === id0);
  assert.ok(target, 'API 里找不到页面上的会话 ' + id0);

  await row.locator('input[type=checkbox]').click();
  await page.waitForTimeout(200);
  await click(page.locator('#view-sessions .sel-bar button', { hasText: '移到回收站' }), '移到回收站');
  await page.waitForTimeout(1200);

  /* 恢复 */
  await click(page.locator('#view-sessions .toolbar button', { hasText: '回收站' }), '回收站入口');
  await page.waitForTimeout(800);
  await click(page.locator('#sessions-trash tbody button', { hasText: '恢复' }).first(), '恢复');
  await page.waitForTimeout(1500);

  /* 它回来了吗？mod_time 变了吗？ */
  const api2 = await (await fetch(BASE + '/api/sessions?token=' + TOKEN)).json();
  const back = api2.sessions.find((s) => s.id === target.id);
  assert.ok(back, '恢复后会话不在列表里');
  assert.equal(back.mod_time, target.mod_time,
    '恢复后"最后修改"变了：' + target.mod_time + ' → ' + back.mod_time);
  assertNoErrors('恢复后的时间');
});

test('项目视图里没有可恢复条目 → 不挂空面板', async () => {
  resetErrors();
  await gotoView('sessions');
  const items = page.locator('#sidebar .side-item');
  await click(items.nth(0), '左栏「全部」（重置）');
  await click(items.nth(3), '左栏项目（第三个）');

  const projId = await items.nth(3).getAttribute('data-project-id');
  const has = await page.$$eval('#sessions-trash tbody tr',
    (ns, id) => ns.some((n) => n.getAttribute('data-project-id') === id), projId);
  if (!has) {
    assert.equal(await count('#sessions-trash'), 0, '没有可恢复条目时不该挂一个空面板');
  }
  assertNoErrors('空回收站');
});

test('删了会话 → 它出现在所属项目下的回收站里', async () => {
  resetErrors();
  await gotoView('sessions');
  /* 进第二个项目（ID 从页面元素上取，见上） */
  /* 用 locator（不是 elementHandle）：两次点击之间页面会重渲染，
   * 旧的句柄会脱离 DOM（Playwright 会一直等到超时）。 */
  const items = page.locator('#sidebar .side-item');
  await click(items.nth(0), '左栏「全部」（重置）');
  const projId = await items.nth(2).getAttribute('data-project-id');
  await click(items.nth(2), '左栏项目（第二个）');

  /* 勾一个会话 → 删 */
  const boxes = await page.$$('#view-sessions tbody input[type=checkbox]');
  assert.ok(boxes.length > 0, '这个项目下没有会话');
  await boxes[0].click();
  await page.waitForTimeout(200);
  await click(page.locator('#view-sessions .sel-bar button', { hasText: '移到回收站' }), '移到回收站');
  await page.waitForTimeout(1000);

  /* 回收站面板里应该有它，且归属正确 */
  const rows = await page.$$eval('#sessions-trash tbody tr',
    (ns) => ns.map((n) => n.getAttribute('data-project-id')));
  assert.ok(rows.length > 0, '删完回收站面板该有条目');
  for (const pid of rows) {
    assert.equal(pid, projId, '回收站里混进了别的项目：' + pid);
  }
  assertNoErrors('删除后回收站');
});

test('遍历所有视图的所有按钮：点下去都不许报错', async () => {
  resetErrors();
  /* 这条是"怎么点都不出错"的兜底：把每个视图里**非破坏性**的按钮全点一遍。 */
  for (const view of ['usage', 'providers', 'claude', 'sessions']) {
    await gotoView(view);
    const n = await page.$$eval('#view-' + view + ' button', (ns) => ns.length);
    for (let i = 0; i < n; i++) {
      const btns = await page.$$('#view-' + view + ' button');
      if (i >= btns.length) { break; }
      const label = ((await btns[i].textContent()) || '').trim();
      if (DESTRUCTIVE.test(label)) { continue; }
      if (!(await btns[i].isVisible())) { continue; }
      /* 禁用的按钮用户也点不动 —— 跳过（Playwright 点 disabled 会一直等到超时） */
      if (!(await btns[i].isEnabled())) { continue; }
      /* 跳过**额度卡**里的按钮：测试造的 provider 没有额度接口，点「刷新」
       * 必然 400（"这个 provider 没有额度接口"）—— 那是既有行为，不是页面的
       * bug。详见上面「提供商视图：所有按钮点一遍都不报错」里的同一段说明。 */
      const inQuotaCard = await btns[i].evaluate((b) => !!b.closest('.quota-card'));
      if (inQuotaCard) { continue; }
      await btns[i].click();
      await page.waitForTimeout(150);
    }
  }
  assertNoErrors('遍历点击');
});

/* 工具栏与它下面的表格之间**必须有留白**。
 *
 * 之前 `.toolbar` 的 margin-bottom **漏了**（缺省 0）→ 刷新按钮直接压在表头上，
 * 而它上方的间距有 32px —— 工具栏孤零零悬着，上下完全不对称。CSS 注释拦不住
 * 这种漏写，断言才拦得住。
 */
test('会话视图：工具栏与它下面的表格之间有留白', async () => {
  resetErrors();
  await gotoView('sessions');
  /* 切回「全部」—— 项目视图下工具栏结构不同（没有阈值删除那组控件）。 */
  const sideItems = await page.$$('#sidebar .side-item');
  await click(sideItems[0], '左栏「全部」');
  await page.waitForTimeout(400);

  const gap = await page.evaluate(() => {
    const bar = document.querySelector('#view-sessions .toolbar');
    const card = document.querySelector('#view-sessions .card');
    if (!bar || !card) { return -1; }
    return Math.round(card.getBoundingClientRect().top - bar.getBoundingClientRect().bottom);
  });
  assert.ok(gap >= 12, '工具栏与表格贴太近（间距 ' + gap + 'px，期望 ≥ 12px）');
  assertNoErrors('会话视图布局');
});

/* 阈值删除的**预演 → 确认 → 删除**全链路。
 *
 * # 为什么这条用例自己造数据
 *
 * 之前的 e2e 对阈值删除**只测了按钮文案**，删除行为本身没测 —— 而「点了会不会
 * 真的删掉预演说的那批」正是最容易出错的地方（客户端曾经拿本地缓存算一遍，
 * 服务端自己重扫一遍，两边对不上）。
 *
 * 自己造一个「够老」的会话，就不必依赖前面用例留下的状态，也不会被它们影响。
 * （projects 目录在容器里是 bind mount，宿主写入对 daemon 可见。）
 */
test('会话视图：阈值删除先向服务端预演，确认框报的就是预演结果', { skip: !PROJECTS_DIR }, async () => {
  resetErrors();
  await gotoView('sessions');

  /* 切回「全部」——
   *
   * 切视图**不重置**项目筛选（projectFilter 是视图状态），而**项目视图**下工具栏
   * 是「删除整个项目」，**没有阈值删除按钮**（连 #prune-days 输入框都没有）。
   * 前面的用例可能把左栏停在某个项目上 → 不显式切回「全部」就找不到输入框。 */
  const sideItems = await page.$$('#sidebar .side-item');
  await click(sideItems[0], '左栏「全部」');
  await page.waitForTimeout(400);

  /* 造一个 10 天前的会话（days=5 就该命中它）。 */
  const projDir = '-tmp-e2e-prune';
  const dir = path.join(PROJECTS_DIR, projDir);
  fs.mkdirSync(dir, { recursive: true });
  const id = 'e2e-prune-sess';
  const file = path.join(dir, id + '.jsonl');
  fs.writeFileSync(file, JSON.stringify({ type: 'attachment', cwd: '/tmp/e2e-prune' }) + '\n');
  const old = new Date(Date.now() - 10 * 86400000);
  fs.utimesSync(file, old, old);

  /* ① 问服务端要预演 —— **服务端才是权威**。 */
  const pv = await postJSON('/api/sessions/prune', { days: 5, dry_run: true });
  assert.equal(pv.dry_run, true, '预演响应里 dry_run 应为 true');
  assert.ok(pv.would_delete >= 1, '预演没报出待删会话');
  assert.ok(pv.sessions.some((s) => s.id === id), '预演清单里没有我造的那个会话');

  /* ② 预演**不许删任何东西** —— 我造的那个还在。 */
  const afterPv = await getJSON('/api/sessions');
  assert.ok(afterPv.sessions.some((s) => s.id === id), '预演不该删会话');

  /* ③ 走 UI：确认框里的数字必须与预演**一致**。 */
  lastDialog = '';
  const input = page.locator('#prune-days');
  await input.fill('5');
  await page.waitForTimeout(150);
  await click(page.locator('#view-sessions .toolbar button.btn.danger'), '阈值删除');
  await page.waitForTimeout(1200);

  assert.ok(lastDialog.length > 0, '阈值删除没有确认框');
  assert.ok(new RegExp(pv.would_delete + ' 个会话').test(lastDialog),
    '确认框里的会话数（应为 ' + pv.would_delete + '）与预演不一致：' + lastDialog);
  assert.ok(/涉及项目/.test(lastDialog), '确认框没报涉及的项目：' + lastDialog);

  /* ④ 实际删掉的，就是预演说的那批 —— 我造的那个必须在回收站里。 */
  const trash = await getJSON('/api/sessions/trash');
  assert.ok(trash.entries.some((e) => e.session_id === id), '预演说的会话没进回收站');
  const gone = await getJSON('/api/sessions');
  assert.ok(!gone.sessions.some((s) => s.id === id), '老会话还在列表里');

  assertNoErrors('阈值删除（预演 → 确认 → 删除）');
});

/* ------------------------------------------------------------------------ */
/* 气泡排版（usage-custom-range-tooltip §D6/D7）                              */
/* ------------------------------------------------------------------------ */

/* dayOffset 返回相对浏览器本地"今天"偏移 n 天的 YYYY-MM-DD。
 *
 * 用**页面里**的 Date 而不是 Node 侧 —— 前端校验与 min/max 属性都按浏览器的
 * 本地时区算，测试必须跟它同源。 */
async function dayOffset(n) {
  return await page.evaluate((off) => {
    const p = (x) => (x < 10 ? '0' : '') + x;
    const d = new Date();
    d.setDate(d.getDate() + off);
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate());
  }, n);
}

/* hoverBucket 悬停第 idx 根柱子并等气泡出来。 */
async function hoverBucket(idx) {
  const bars = page.locator('#trend .bar .hit');
  const box = await bars.nth(idx).boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height * 0.5);
  await page.waitForTimeout(300);
}

test('用量气泡：总词元置顶并加粗、零值行不渲染、数值右对齐名称左对齐', async () => {
  resetErrors();
  await gotoView('usage');
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(800);
  await ensureChartVisible();

  const stats = await getJSON('/api/stats?window=7d');
  const buckets = stats.buckets || [];
  const idx = buckets.findIndex((b) => (b.input + b.output + b.cache_creation + b.cache_read) > 0);
  assert.ok(idx >= 0, '找不到有量的桶');
  await hoverBucket(idx);

  const rows = page.locator('#tooltip .tt-row');
  const n = await rows.count();
  assert.ok(n >= 2, '气泡行数太少：' + n);

  /* 首行必须是总词元（它是这一桶的主数），且加粗 */
  assert.equal((await rows.nth(0).locator('.tt-name').textContent()).trim(), '总词元',
    '首行应是总词元');
  const weight = await rows.nth(0).locator('.tt-val').evaluate((el) => getComputedStyle(el).fontWeight);
  assert.ok(Number(weight) >= 700, '总词元应加粗（font-weight >= 700），实测 ' + weight);

  /* 零值行整行不渲染：任何一行的数值都不是 "0" */
  const rights = [];
  const lefts = [];
  for (let i = 0; i < n; i++) {
    const val = (await rows.nth(i).locator('.tt-val').textContent()).trim();
    assert.notEqual(val, '0', '第 ' + i + ' 行是零值行，不该渲染');
    const vb = await rows.nth(i).locator('.tt-val').boundingBox();
    const nb = await rows.nth(i).locator('.tt-name').boundingBox();
    rights.push(vb.x + vb.width);
    lefts.push(nb.x);
  }

  /* 列对齐：数值右边缘一条竖线、名称左边缘一条竖线。
     断言用 < 1px 而不是相等 —— 不同渲染引擎有亚像素差异。 */
  const spread = (a) => Math.max(...a) - Math.min(...a);
  assert.ok(spread(rights) < 1, '数值右边缘没对齐：' + rights.join(','));
  assert.ok(spread(lefts) < 1, '名称左边缘没对齐：' + lefts.join(','));
  assertNoErrors('气泡排版');
});

test('用量气泡：占比图的气泡（共用 showTip）也是三列对齐', async () => {
  resetErrors();
  await gotoView('usage');
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(800);

  const hits = page.locator('#share-project .hit');
  assert.ok((await hits.count()) > 0, '占比图没有可悬停的行');
  const box = await hits.nth(0).boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.waitForTimeout(300);

  const rows = page.locator('#tooltip .tt-row');
  const n = await rows.count();
  assert.equal(n, 2, '占比气泡应有两行（词元 / 词元占比），实测 ' + n);

  const rights = [];
  const lefts = [];
  for (let i = 0; i < n; i++) {
    const vb = await rows.nth(i).locator('.tt-val').boundingBox();
    const nb = await rows.nth(i).locator('.tt-name').boundingBox();
    rights.push(vb.x + vb.width);
    lefts.push(nb.x);
  }
  const spread = (a) => Math.max(...a) - Math.min(...a);
  assert.ok(spread(rights) < 1, '占比气泡数值右边缘没对齐：' + rights.join(','));
  assert.ok(spread(lefts) < 1, '占比气泡名称左边缘没对齐：' + lefts.join(','));
  assertNoErrors('占比气泡');
});

test('用量气泡：整桶全 0 时退化成一行「无用量」', async () => {
  resetErrors();
  await gotoView('usage');
  /* 「今日」窗口有 24 个小时桶，绝大多数是空的 —— 空桶正是占位行的场景 */
  await page.click('.preset[data-window="today"]');
  await page.waitForTimeout(800);
  await ensureChartVisible();

  const stats = await getJSON('/api/stats?window=today');
  const buckets = stats.buckets || [];
  const idx = buckets.findIndex((b) =>
    (b.input + b.output + b.cache_creation + b.cache_read) === 0 && (b.sessions || 0) === 0);
  assert.ok(idx >= 0, '今日窗口里找不到全 0 的桶：' + JSON.stringify(buckets.map((b) => b.bucket_iso)));
  await hoverBucket(idx);

  assert.equal(await page.locator('#tooltip .tt-row').count(), 0, '全 0 桶不该有明细行');
  const emptyText = (await page.locator('#tooltip .tt-empty').textContent() || '').trim();
  assert.equal(emptyText, '无用量', '全 0 桶应显示「无用量」占位');
  assertNoErrors('空桶占位');
});

/* ------------------------------------------------------------------------ */
/* 区间框：单框 + 自写日历弹层                                               */
/* ------------------------------------------------------------------------ */

/* daySlash 把 'YYYY-MM-DD' 显示成 'YYYY/MM/DD'（区间框里的格式）。 */
function daySlash(s) { return String(s).replace(/-/g, '/'); }

/* rangeText 区间框里显示的文本。 */
async function rangeText() {
  return ((await page.textContent('#f-range-text')) || '').trim();
}

/* openRange 打开日历弹层。 */
async function openRange() {
  await page.click('#f-range');
  await page.waitForSelector('#range-pop:not([hidden])', { timeout: 5000 });
  await page.waitForTimeout(150);
}

/* showDayInCalendar 往前翻页直到某天出现在日历里。 */
async function showDayInCalendar(date) {
  for (let i = 0; i < 8; i++) {
    if (await page.locator('#range-grids .range-day[data-date="' + date + '"]').count() > 0) {
      return true;
    }
    await page.click('#range-prev');
    await page.waitForTimeout(120);
  }
  return (await page.locator('#range-grids .range-day[data-date="' + date + '"]').count()) > 0;
}

/* pickDay 在日历里点某一天。 */
async function pickDay(date) {
  await page.locator('#range-grids .range-day[data-date="' + date + '"]').click();
  await page.waitForTimeout(120);
}

/* pressedPresets 当前处于按下态的预设。 */
async function pressedPresets() {
  return await page.$$eval('.preset', (bs) =>
    bs.filter((b) => b.getAttribute('aria-pressed') === 'true').map((b) => b.dataset.window));
}

/* resetUsage 把页面重载回初始状态。
 *
 * 为什么每个用例都要重载：生效区间是**页面级**状态 —— 前一个用例把窗口切成了
 * 「今日」，后一个用例看到的还是那个区间。指望用例之间互不干扰，会写出**假的
 * 断言**（实测：前一个用例点了「今日」，下一个用例断言"区间框初始显示 7 天"
 * 就红了，而代码其实是对的）。 */
async function resetUsage() {
  await page.reload({ waitUntil: 'load' });
  /* 等 usage.js 把区间算出来（区间框的文本是 JS 写的，DOM 里一开始是 "—"）——
     不等的话，下一步点导航时页面可能还没初始化完。 */
  await page.waitForFunction(() => {
    const t = document.getElementById('f-range-text');
    return !!(t && t.textContent && t.textContent.indexOf('/') > 0);
  }, null, { timeout: 20000 });
  await gotoView('usage');
}

/* watchStats 收集 /api/stats 请求 URL（返回的数组带 stop()）。 */
function watchStats() {
  const reqs = [];
  const onReq = (r) => { if (r.url().includes('/api/stats')) { reqs.push(r.url()); } };
  page.on('request', onReq);
  reqs.stop = () => page.off('request', onReq);
  return reqs;
}

test('用量窗口：预设仍是今日/昨日/7 天/30 天；区间框初始显示 7 天的具体日期', async () => {
  resetErrors();
  await resetUsage();

  const wins = await page.$$eval('.preset', (bs) => bs.map((b) => b.dataset.window));
  assert.deepEqual(wins, ['today', 'yesterday', '7d', '30d'], '预设集合不对：' + wins.join(','));
  const labels = await page.$$eval('.preset', (bs) => bs.map((b) => b.textContent.trim()));
  assert.deepEqual(labels, ['今日', '昨日', '7 天', '30 天'], '预设文案不对：' + labels.join(','));

  /* 区间框显示的是**具体日期**：今天往前 6 天 ~ 今天（含今天共 7 天） */
  const from = await dayOffset(-6);
  const to = await dayOffset(0);
  assert.equal(await rangeText(), daySlash(from) + ' - ' + daySlash(to),
    '区间框应显示 7 天的具体日期');
  assert.deepEqual(await pressedPresets(), ['7d'], '默认 7 天应处于按下态');
  assertNoErrors('窗口控件');
});

test('用量窗口：点预设立即生效，并把该预设的具体日期填进区间框', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await page.click('.preset[data-window="30d"]');
  await page.waitForTimeout(900);
  reqs.stop();

  const from = await dayOffset(-29);
  const to = await dayOffset(0);
  assert.equal(await rangeText(), daySlash(from) + ' - ' + daySlash(to),
    '点 30 天后框里应显示那 30 天');
  assert.deepEqual(await pressedPresets(), ['30d'], '30 天应处于按下态');

  const last = reqs.filter((u) => u.includes('/api/stats')).pop() || '';
  assert.ok(last.includes('window=30d'), '请求应是 window=30d：' + last);
  assert.ok(!last.includes('from='), '预设请求不该带 from/to');
  assertNoErrors('预设切换');
});

test('用量窗口：单日区间只显示一个日期', async () => {
  resetErrors();
  await resetUsage();

  await page.click('.preset[data-window="yesterday"]');
  await page.waitForTimeout(700);
  const y = await dayOffset(-1);
  assert.equal(await rangeText(), daySlash(y), '单日区间不该把日期显示两遍');

  await page.click('.preset[data-window="today"]');
  await page.waitForTimeout(700);
  const t = await dayOffset(0);
  assert.equal(await rangeText(), daySlash(t), '今日应只显示一个日期');
  assertNoErrors('单日显示');
});

test('用量窗口：弹层里选区间 → 点确定才生效（请求 custom + 框里更新）', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await openRange();

  const from = await dayOffset(-3);
  const to = await dayOffset(-1);
  await pickDay(from);
  await pickDay(to);

  /* 还没点确定 → 不该发任何请求 */
  assert.equal(reqs.filter((u) => u.includes('/api/stats')).length, 0,
    '确定之前不该发请求');

  await page.click('#range-apply');
  await page.waitForTimeout(900);
  reqs.stop();

  assert.equal(await rangeText(), daySlash(from) + ' - ' + daySlash(to),
    '框里应显示选中的区间');
  assert.deepEqual(await pressedPresets(), [], '这个区间不命中任何预设');

  const custom = reqs.filter((u) => u.includes('window=custom'));
  assert.ok(custom.length > 0, '应发出 window=custom 的请求');
  const last = custom[custom.length - 1];
  assert.ok(last.includes('from=' + from), '请求应带 from=' + from + '：' + last);
  assert.ok(last.includes('to=' + to), '请求应带 to=' + to + '：' + last);

  /* 图表确实按新区间重画了（3 天区间 → 3 根柱） */
  await ensureChartVisible();
  const barCount = await page.locator('#trend .bar .hit').count();
  assert.equal(barCount, 3, '3 天区间应画 3 根柱，实测 ' + barCount);
  assertNoErrors('弹层选区间');
});

test('用量窗口：取消 / Esc 丢弃草稿，区间与请求一个字都不动', async () => {
  resetErrors();
  await resetUsage();

  const before = await rangeText();
  const reqs = watchStats();

  /* 取消 */
  await openRange();
  await pickDay(await dayOffset(-3));
  await pickDay(await dayOffset(-1));
  await page.click('#range-cancel');
  await page.waitForTimeout(600);
  assert.ok(await page.locator('#range-pop').isHidden(), '取消后弹层应关闭');
  assert.equal(await rangeText(), before, '取消后区间框应恢复原样');
  assert.equal(reqs.filter((u) => u.includes('/api/stats')).length, 0, '取消后不该发请求');

  /* Esc */
  await openRange();
  await pickDay(await dayOffset(-4));
  await page.keyboard.press('Escape');
  await page.waitForTimeout(600);
  assert.ok(await page.locator('#range-pop').isHidden(), 'Esc 后弹层应关闭');
  assert.equal(await rangeText(), before, 'Esc 后区间框应恢复原样');
  assert.equal(reqs.filter((u) => u.includes('/api/stats')).length, 0, 'Esc 后不该发请求');
  reqs.stop();

  /* Esc 关弹层不能把焦点丢在已销毁的元素上 → 焦点回到区间框 */
  const focused = await page.evaluate(() =>
    document.activeElement ? document.activeElement.id : '');
  assert.equal(focused, 'f-range', 'Esc 后焦点应回到区间框');
  assertNoErrors('丢弃草稿');
});

test('用量窗口：先点晚的再点早的 → 自动交换，不报错', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await openRange();
  const later = await dayOffset(-1);
  const earlier = await dayOffset(-3);
  await pickDay(later);      /* 第一次点 = 起点 */
  await pickDay(earlier);    /* 第二次点 = 终点（更早）→ 自动交换 */
  await page.click('#range-apply');
  await page.waitForTimeout(900);
  reqs.stop();

  assert.equal(await rangeText(), daySlash(earlier) + ' - ' + daySlash(later),
    '交换后应是早 → 晚');
  assert.ok(!(await page.locator('#range-msg').isVisible()), '不该报错');

  const last = reqs.filter((u) => u.includes('/api/stats')).pop() || '';
  assert.ok(last.includes('window=custom'), '应发 custom 请求：' + last);
  assert.ok(last.includes('from=' + earlier), 'from 应是交换后的早的一天：' + last);
  assert.ok(last.includes('to=' + later), 'to 应是交换后的晚的一天：' + last);
  assertNoErrors('交换起止');
});

test('用量窗口：手选出的区间正好等于 7 天 → 预设按下、请求用语义 window=7d', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await openRange();
  const from = await dayOffset(-6);
  const to = await dayOffset(0);
  await pickDay(from);
  await pickDay(to);
  await page.click('#range-apply');
  await page.waitForTimeout(900);
  reqs.stop();

  assert.deepEqual(await pressedPresets(), ['7d'], '7 天应处于按下态');
  const last = reqs.filter((u) => u.includes('/api/stats')).pop() || '';
  assert.ok(last.includes('window=7d'), '命中预设应发 window=7d：' + last);
  assert.ok(!last.includes('from='), '命中预设不该带 from/to');
  assertNoErrors('命中预设');
});

test('用量窗口：日历里保留期之外与未来的日子不可点', async () => {
  resetErrors();
  await resetUsage();
  await openRange();

  /* 未来：点「今天」跳到今天所在月，明天一定落在视图里 */
  await page.click('#range-today');
  await page.waitForTimeout(200);
  const tomorrow = await dayOffset(1);
  const t = page.locator('#range-grids .range-day[data-date="' + tomorrow + '"]');
  assert.ok(await t.count() > 0, '明天应该在视图里');
  assert.ok(await t.isDisabled(), '明天的日子应不可点');

  /* 保留期之外：往前翻到那一天，它不可点；最早可选日可点 */
  const tooEarly = await dayOffset(-90);
  assert.ok(await showDayInCalendar(tooEarly), '应能翻到保留期之外的日子');
  assert.ok(await page.locator('#range-grids .range-day[data-date="' + tooEarly + '"]').isDisabled(),
    '保留期之外的日子应不可点');

  const earliest = await dayOffset(-89);
  assert.ok(await page.locator('#range-grids .range-day[data-date="' + earliest + '"]').count() > 0,
    '最早可选日应该在视图里');
  assert.ok(!(await page.locator('#range-grids .range-day[data-date="' + earliest + '"]').isDisabled()),
    '最早可选日应可点');

  await page.click('#range-cancel');
  assertNoErrors('越界禁用');
});

test('用量窗口：框里显示的区间 == 后端返回桶覆盖的区间', async () => {
  resetErrors();
  await resetUsage();

  const from = await dayOffset(-4);
  const to = await dayOffset(-2);
  await openRange();
  await pickDay(from);
  await pickDay(to);
  await page.click('#range-apply');
  await page.waitForTimeout(900);

  /* 直接问后端同一段区间，比桶的首尾日期 —— 框里写的和后端算的必须一致 */
  const stats = await getJSON('/api/stats?window=custom&from=' + from + '&to=' + to);
  const buckets = stats.buckets || [];
  assert.ok(buckets.length > 0, '应有桶');
  const first = String(buckets[0].bucket_iso).slice(0, 10);
  const lastB = String(buckets[buckets.length - 1].bucket_iso).slice(0, 10);
  assert.equal(await rangeText(), daySlash(first) + ' - ' + daySlash(lastB),
    '框里的区间应与后端桶的首尾一致');
  assertNoErrors('区间与桶一致');
});

test('用量窗口：最早可选日那天能正常取数（前后端保留期常量没漂移）', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await openRange();
  const earliest = await dayOffset(-89);
  assert.ok(await showDayInCalendar(earliest), '应能翻到最早可选日');
  await pickDay(earliest);          /* 起点 */
  await page.click('#range-today');  /* 终点 = 今天（按钮顺带把视图跳回今天） */
  await page.click('#range-apply');
  await page.waitForTimeout(1500);
  reqs.stop();

  const all = reqs.filter((u) => u.includes('/api/stats'));
  assert.ok(all.length > 0, '应发出请求');
  const last = all[all.length - 1];
  assert.ok(last.includes('from=' + earliest), '请求应带最早可选日：' + last);
  /* 后端若因保留期不一致而 400，这里会因 errors 非空而红 */
  assertNoErrors('最早可选日');
});

test('用量窗口：弹层开着时点预设 → 预设立即生效，草稿被丢弃', async () => {
  resetErrors();
  await resetUsage();

  const reqs = watchStats();
  await openRange();
  await pickDay(await dayOffset(-3));   /* 选了起点，但还没点确定 */
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(900);
  reqs.stop();

  assert.ok(await page.locator('#range-pop').isHidden(), '点预设后弹层应关闭');
  assert.equal(await rangeText(),
    daySlash(await dayOffset(-6)) + ' - ' + daySlash(await dayOffset(0)),
    '框里应显示 7 天的区间');
  assert.deepEqual(await pressedPresets(), ['7d'], '7 天应处于按下态');

  const last = reqs.filter((u) => u.includes('/api/stats')).pop() || '';
  assert.ok(last.includes('window=7d'), '最后一次请求应是 window=7d：' + last);
  assert.ok(!last.includes('from='), '不该带 from/to');
  assertNoErrors('弹层中点预设');
});

/* ------------------------------------------------------------------------ */
/* 缓存占比（usage-cache-ratio change）                                     */
/* ------------------------------------------------------------------------ */

test('用量视图：缓存占比出现在 KPI 卡与明细表，占比图不显示', async () => {
  resetErrors();
  await gotoView('usage');
  await page.click('.preset[data-window="7d"]');
  await page.waitForTimeout(800);

  /* KPI 区有一张「缓存占比」卡，且**紧跟在「缓存读取」卡之后**
   * （缓存相关的卡聚在一起，读起来连贯）。 */
  const kpiLabels = await page.$$eval('#kpis .kpi .label',
    (els) => els.map((e) => e.textContent.trim()));
  assert.ok(kpiLabels.includes('缓存占比'),
    'KPI 区应有「缓存占比」卡：' + kpiLabels.join(','));
  const cacheReadIdx = kpiLabels.indexOf('缓存读取');
  const ratioIdx = kpiLabels.indexOf('缓存占比');
  assert.ok(cacheReadIdx >= 0, 'KPI 区应有「缓存读取」卡：' + kpiLabels.join(','));
  assert.equal(ratioIdx, cacheReadIdx + 1,
    '「缓存占比」卡应紧跟在「缓存读取」卡之后：' + kpiLabels.join(','));

  /* 会话明细表有「缓存占比」列，且**在末尾**（既有列的顺序不动）。 */
  const cols = await page.$$eval('#sessions table thead th',
    (els) => els.map((e) => e.textContent.trim()));
  assert.equal(cols[cols.length - 1], '缓存占比',
    '会话明细表最后一列应是「缓存占比」：' + cols.join(','));
  assert.ok(cols.includes('缓存读取'), '会话明细表应有「缓存读取」列：' + cols.join(','));

  /* 占比图**不显示**缓存占比 —— 它是单系列条形图（长度=该分组的词元数），
   * 回答的是"谁用得多"；要塞占比就得改成堆叠，那是另一个设计。 */
  const shareTexts = await page.$$eval('#view-usage .grid3',
    (els) => els.map((e) => e.textContent || ''));
  assert.ok(!shareTexts.join(' ').includes('缓存占比'),
    '占比图不该显示缓存占比（那是另一个设计）');

  assertNoErrors('缓存占比显示');
});

test('用量视图：内容区用满视口给的宽度（1440 视口下是 1400px）', async () => {
  resetErrors();
  await gotoView('usage');
  await page.waitForTimeout(400);

  /* 限宽从 1180 放宽到 1400 —— 这条是 CSS 改动，Go 单测验不到。
   * 1440 视口下 content 有 1400px，限宽正好不生效 → 内容区就是 1400px。
   * 断言给区间而不是精确值：像素级布局契约太脆（改个 padding 就红）。 */
  const w = await page.$eval('#view-usage', (el) => el.getBoundingClientRect().width);
  assert.ok(w > 1300,
    '用量视图的内容区不该还被限到 1180px（实际 ' + w + 'px）');
  assert.ok(w <= 1400,
    '用量视图的内容区不该超过 1400px（实际 ' + w + 'px）');

  assertNoErrors('内容区宽度');
});

/* ------------------------------------------------------------------------ */
/* 提供商视图的归档 / 恢复（provider-archive change）                       */
/* ------------------------------------------------------------------------ */

test('提供商视图：归档 / 恢复（[已归档] 后缀、恢复按钮、卡片说明）', async () => {
  resetErrors();
  const name = 'e2e-archive-test';
  const content = '{"env":{"ANTHROPIC_AUTH_TOKEN":"k"}}';
  const createStatus = await page.evaluate(async ([n, c]) => {
    const resp = await fetch('/api/providers', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: n, content: c }),
    });
    return resp.status;
  }, [name, content]);
  assert.equal(createStatus, 200, '造 provider 失败：HTTP ' + createStatus);

  try {
    await gotoView('providers');
    await page.waitForTimeout(300);
    assert.ok(await selectProviderExact(name), '左栏应有 ' + name);
    await page.waitForTimeout(500);

    /* 活跃项：默认列表含它，按钮顺序是 保存/复制/归档/删除 */
    let list = await getJSON('/api/providers');
    assert.ok(list.some((p) => p.name === name && p.archived === false),
      '默认列表应含活跃 ' + name);
    const actions0 = await page.$$eval('#view-providers .editor-head button',
      (els) => els.map((e) => (e.textContent || '').trim()));
    assert.deepEqual(actions0, ['保存', '复制', '归档', '删除'], '活跃项按钮顺序：' + actions0.join(','));

    /* 点归档（确认框由全局 dialog handler 自动接受） */
    await click(page.locator('#view-providers .editor-head button:has-text("归档")'), '归档按钮');
    await page.waitForFunction((n) => {
      const items = Array.from(document.querySelectorAll('#sidebar .side-item'));
      return items.some((it) => ((it.textContent || '').trim()) === n + ' [已归档]');
    }, name, { timeout: 5000 });

    /* 左栏 [已归档] 后缀 */
    const labels = await page.$$eval('#sidebar .side-item',
      (els) => els.map((e) => (e.textContent || '').trim()));
    assert.ok(labels.includes(name + ' [已归档]'), '左栏应有 [已归档] 后缀：' + labels.join(' | '));

    /* 标题行按钮：归档项用「恢复」取代「归档」，紧挨删除之前 */
    const actions = await page.$$eval('#view-providers .editor-head button',
      (els) => els.map((e) => (e.textContent || '').trim()));
    assert.deepEqual(actions, ['保存', '复制', '恢复', '删除'], '归档项按钮顺序：' + actions.join(','));

    /* 页面标题路径显示 archived/ 子目录 */
    const head = (await page.textContent('#view-providers .page-head')).trim();
    assert.ok(head.includes('providers/archived/' + name + '.json'),
      '归档项路径应显示 providers/archived/：' + head);

    /* 额度 / 用量卡显示已归档说明，且不提供刷新按钮 */
    const quotaText = (await page.textContent('#view-providers .quota-card')).trim();
    const usageText = (await page.textContent('#view-providers .usage-card')).trim();
    assert.ok(quotaText.includes('已归档'), '额度卡应说明已归档：' + quotaText);
    assert.ok(usageText.includes('已归档'), '用量卡应说明已归档：' + usageText);
    const cardBtns = await page.$$eval(
      '#view-providers .quota-card button, #view-providers .usage-card button',
      (els) => els.map((e) => (e.textContent || '').trim()));
    assert.deepEqual(cardBtns, [], '归档项卡片不应有刷新按钮：' + cardBtns.join(','));

    /* API：默认列表不含归档；include_archived=1 含且 archived=true */
    list = await getJSON('/api/providers');
    assert.ok(!list.some((p) => p.name === name), '默认列表不应含归档项 ' + name);
    const all = await getJSON('/api/providers?include_archived=1');
    const entry = all.find((p) => p.name === name);
    assert.ok(entry && entry.archived === true, 'include_archived=1 应含归档项且 archived=true');

    /* 点恢复：无需确认，后缀消失、按钮回到「归档」 */
    await click(page.locator('#view-providers .editor-head button:has-text("恢复")'), '恢复按钮');
    await page.waitForFunction((n) => {
      const items = Array.from(document.querySelectorAll('#sidebar .side-item'));
      return items.some((it) => ((it.textContent || '').trim()) === n);
    }, name, { timeout: 5000 });
    const actions2 = await page.$$eval('#view-providers .editor-head button',
      (els) => els.map((e) => (e.textContent || '').trim()));
    assert.deepEqual(actions2, ['保存', '复制', '归档', '删除'], '恢复后按钮顺序：' + actions2.join(','));
    list = await getJSON('/api/providers');
    assert.ok(list.some((p) => p.name === name && p.archived === false),
      '恢复后默认列表应含活跃 ' + name);

    assertNoErrors('归档/恢复');
  } finally {
    await fetch(BASE + '/api/providers/' + name + '?token=' + TOKEN, {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
    }).catch(() => {});
  }
});

/* ------------------------------------------------------------------------ */
/* 提供商视图的用量摘要表（provider-usage-summary change）                 */
/* ------------------------------------------------------------------------ */

test('提供商视图：用量表三行六列，数字与 API 一致，换 provider 跟着变', async () => {
  resetErrors();
  await gotoView('providers');

  /* 选 minimax —— 名字要与遥测种子对上，否则用量表全是占位符。 */
  assert.ok(await selectProvider('minimax'), '左栏应有 minimax 这个 provider');
  await page.waitForTimeout(700);

  /* 表头：第一列空（行名列），其余六列**顺序是契约** */
  const cols = await page.$$eval('#view-providers .usage-card thead th',
    (els) => els.map((e) => e.textContent.trim()));
  assert.deepEqual(cols, ['', '总量', '输入', '输出', '缓存读', '缓存写', '缓存占比'],
    '用量表的列应是 [行名列, 总量, 输入, 输出, 缓存读, 缓存写, 缓存占比]：' + cols.join(','));

  /* 行名：今日 / 昨日 / 本周 */
  const rows = await page.$$eval('#view-providers .usage-card tbody tr td:first-child',
    (els) => els.map((e) => e.textContent.trim()));
  assert.deepEqual(rows, ['今日', '昨日', '本周'],
    '用量表的行应是 [今日, 昨日, 本周]：' + rows.join(','));

  /* 表格里的数字必须与端点给的一致 —— 界面不能自己另算一套。 */
  const api = await getJSON('/api/providers/minimax/usage');
  const todayTotal = ((await page.textContent(
    '#view-providers .usage-card tbody tr:first-child td:nth-child(2)')) || '').trim();
  assert.ok(todayTotal && todayTotal !== '—',
    '今日的总量不该是占位符（seed 的数据就在今天）：' + todayTotal);
  assert.equal(todayTotal, fmtCompactForTest(api.windows.today.total),
    '界面的今日总量应与端点一致');

  /* 换 provider → 数字跟着变（不是上一个 provider 的） */
  const api2 = await getJSON('/api/providers/minimax-m3/usage');
  assert.notEqual(api.windows.today.total, api2.windows.today.total,
    '两个 provider 的今日总量应不同（种子把数据按 provider 分了），否则这条用例测不出东西');

  assert.ok(await selectProvider('minimax-m3'), '左栏应有 minimax-m3 这个 provider');
  await page.waitForTimeout(700);
  const todayTotal2 = ((await page.textContent(
    '#view-providers .usage-card tbody tr:first-child td:nth-child(2)')) || '').trim();
  assert.equal(todayTotal2, fmtCompactForTest(api2.windows.today.total),
    '切到 minimax-m3 后，界面应显示 minimax-m3 的今日总量');
  assert.notEqual(todayTotal2, todayTotal,
    '切换 provider 后用量数字必须跟着变（不是上一个 provider 的）');

  /* 两块卡**等宽等高**（各占一半）—— 这是 CSS 改动，Go 单测验不到。 */
  const boxes = await page.evaluate(() => {
    const q = document.querySelector('.quota-card').getBoundingClientRect();
    const u = document.querySelector('.usage-card').getBoundingClientRect();
    return {
      qw: Math.round(q.width), qh: Math.round(q.height),
      uw: Math.round(u.width), uh: Math.round(u.height),
    };
  });
  assert.equal(boxes.qw, boxes.uw,
    '额度卡与用量卡应等宽：' + boxes.qw + ' vs ' + boxes.uw);
  assert.equal(boxes.qh, boxes.uh,
    '额度卡与用量卡应等高：' + boxes.qh + ' vs ' + boxes.uh);

  assertNoErrors('提供商视图的用量表');
});

/* fmtCompactForTest 是网页端 fmtCompact 的**同一套进位规则**的复刻。
 *
 * 为什么复刻而不是 import：usageformat.js 是浏览器脚本（挂 window.CCL），
 * node 侧要用它得再走一遍 vm 沙箱；而 e2e 断言的是"界面上的字符串"，
 * 这里只需要把一个整数变成同样的字符串。
 */
function fmtCompactForTest(n) {
  n = Number(n) || 0;
  if (n < 1000) { return String(Math.round(n)); }
  const abs = Math.abs(n);
  const trim = (v) => (v < 10 ? v.toFixed(2) : (v < 100 ? v.toFixed(1) : v.toFixed(0)));
  if (abs < 999500) { return trim(n / 1e3) + 'K'; }
  if (abs < 1e6) { return (n / 1e6).toFixed(2) + 'M'; }
  if (abs < 999500000) { return trim(n / 1e6) + 'M'; }
  if (abs < 1e9) { return (n / 1e9).toFixed(2) + 'B'; }
  return trim(n / 1e9) + 'B';
}

/* ------------------------------------------------------------------------ */
/* Windows 路径的省略展示（fix-windows-path-ellipsis）                       */
/* ------------------------------------------------------------------------ */

test('会话视图：Windows 路径在左栏、右侧项目列与标题行都按反斜杠风格省略', { skip: !PROJECTS_DIR }, async () => {
  resetErrors();
  await gotoView('sessions');

  /* 回到「全部」——项目筛选下右表没有「项目」列，测不到右侧项目列。 */
  const sideItems = await page.$$('#sidebar .side-item');
  await click(sideItems[0], '左栏「全部」');
  await page.waitForTimeout(200);

  /* 造一个 Windows cwd 的项目（目录名是编码后的假名，cwd 只来自会话记录）。 */
  const winCwd = 'D:\\WuhuTech\\A2026HangYeDaShi\\branch_zhong_hai_you\\spark_industry_master';
  const projDir = '-e2e-win-path';
  const dir = path.join(PROJECTS_DIR, projDir);
  fs.mkdirSync(dir, { recursive: true });
  const id = 'e2e-win-sess';
  fs.writeFileSync(path.join(dir, id + '.jsonl'),
    JSON.stringify({ type: 'attachment', cwd: winCwd }) + '\n');

  try {
    await click(page.locator('#view-sessions .toolbar button', { hasText: '刷新' }), '刷新');
    await page.waitForFunction((cwd) => {
      const els = document.querySelectorAll('#sidebar .side-cwd');
      for (const e of els) {
        if (e.title === cwd) { return true; }
      }
      return false;
    }, winCwd, { timeout: 15000, polling: 100 });

    /* ① 左侧项目列表：...\spark_industry_master，不能是 .../D:\... */
    const sideWin = await page.$$eval('#sidebar .side-cwd', (els, cwd) => {
      const e = els.find((x) => x.title === cwd);
      return e ? { text: e.textContent, title: e.title } : null;
    }, winCwd);
    assert.ok(sideWin, '左侧项目列表里找不到刚造的 Windows 项目');
    assert.ok(sideWin.text.startsWith('...\\'), '左栏 Windows 路径应以 ...\\ 开头：' + sideWin.text);
    assert.ok(sideWin.text.endsWith('spark_industry_master'), '左栏应保留最后一段：' + sideWin.text);
    assert.ok(!sideWin.text.includes('/'), '左栏 Windows 路径不该混入正斜杠：' + sideWin.text);

    /* ② 右侧会话表的「项目」列：同一套规则 */
    const tableWin = await page.$$eval('#view-sessions tbody td.cell-project', (tds, cwd) => {
      const e = tds.find((x) => x.title === cwd);
      return e ? { text: e.textContent, title: e.title } : null;
    }, winCwd);
    assert.ok(tableWin, '右侧会话表的项目列里找不到刚造的 Windows 项目');
    assert.ok(tableWin.text.startsWith('...\\'), '右侧项目列应以 ...\\ 开头：' + tableWin.text);
    assert.ok(tableWin.text.endsWith('spark_industry_master'), '右侧项目列应保留最后一段：' + tableWin.text);
    assert.ok(!tableWin.text.includes('/'), '右侧项目列不该混入正斜杠：' + tableWin.text);

    /* ③ 点该项目 → 右侧标题行同样按 Windows 风格省略，完整路径放 title */
    const btns = await page.$$('#sidebar .side-item');
    let target = null;
    for (const b of btns) {
      const t = await b.$eval('.side-cwd', (e) => e.title || '').catch(() => '');
      if (t === winCwd) { target = b; break; }
    }
    assert.ok(target, '左侧项目列表里找不到可点击的 Windows 项目');
    await click(target, '左栏 Windows 项目');
    await page.waitForTimeout(300);

    const head = await text('#view-sessions .page-head .sub');
    assert.ok(head.startsWith('...\\'), '右侧标题行应以 ...\\ 开头：' + head);
    assert.ok(head.includes('spark_industry_master'), '右侧标题行应保留最后一段：' + head);
    assert.ok(!head.includes('D:\\WuhuTech'), '右侧标题行不该显示完整 Windows 路径：' + head);
    assert.equal(await page.getAttribute('#view-sessions .page-head .sub', 'title'), winCwd,
      '右侧标题行的 title 应是完整路径');

    assertNoErrors('Windows 路径省略展示');
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

/* ------------------------------------------------------------------------ */
/* 会话用量列与行内删除（web-session-usage-delete）                           */
/* ------------------------------------------------------------------------ */

test('会话视图：用量列（含 — 占位）与行内删除，两个视图同步', { skip: !PROJECTS_DIR }, async () => {
  resetErrors();
  await gotoView('sessions');

  /* 先归位到「全部」—— 用例共享页面，前一个用例可能停在项目视图 */
  await click((await page.$$('#sidebar .side-item'))[0], '左栏「全部」');
  await page.waitForTimeout(200);

  const projDir = '-e2e-usage-delete';
  const cwd = '/tmp/e2e-usage-delete';
  const dir = path.join(PROJECTS_DIR, projDir);
  fs.mkdirSync(dir, { recursive: true });
  const idA = 'e2e-usage-a';
  const idB = 'e2e-usage-b';
  const idGone = 'e2e-usage-gone';
  const attach = JSON.stringify({ type: 'attachment', cwd }) + '\n';
  /* idA：cost-state 给 total=900、cache_ratio=700/900≈0.7778 → "900 (77.8%)" */
  fs.writeFileSync(path.join(dir, idA + '.jsonl'),
    attach +
    JSON.stringify({
      type: 'cost-state', startTime: 1000,
      modelUsage: { m: { inputTokens: 100, outputTokens: 100, cacheReadInputTokens: 600, cacheCreationInputTokens: 100 } }
    }) + '\n');
  /* idB：没有 cost-state → usage null → 显示「—」 */
  fs.writeFileSync(path.join(dir, idB + '.jsonl'), attach);
  /* idGone：稍后从磁盘删掉，用来测 404 分支 */
  fs.writeFileSync(path.join(dir, idGone + '.jsonl'), attach);

  dialogDecision = 'accept';
  try {
    await click(page.locator('#view-sessions .toolbar button', { hasText: '刷新' }), '刷新');
    await page.waitForFunction((id) => {
      return [...document.querySelectorAll('#view-sessions tbody td.mono')]
        .some((e) => e.textContent.trim() === id);
    }, idA, { timeout: 15000, polling: 100 });

    const tableSel = '#view-sessions table.session-table:not(.trash-table)';
    /* findRow 按会话 id 找行，返回 **Locator**（ElementHandle 没有 .locator）。 */
    const findRow = async (id) => {
      const rows = page.locator(tableSel + ' tbody tr');
      const n = await rows.count();
      for (let i = 0; i < n; i++) {
        const r = rows.nth(i);
        const mono = ((await r.locator('td.mono').textContent().catch(() => '')) || '').trim();
        if (mono === id) { return r; }
      }
      return null;
    };

    /* ① 全部视图：表头有「用量」「操作」；用量文本与占位符正确 */
    const usageCol = await colIndex(tableSel, '用量');
    const actCol = await colIndex(tableSel, '操作');

    const rowA = await findRow(idA);
    assert.ok(rowA, '全部视图里找不到会话 ' + idA);
    const cellsA = await rowA.locator('td').allTextContents();
    assert.equal((cellsA[usageCol] || '').trim(), '900 (77.8%)',
      '用量列文本不对：' + cellsA[usageCol]);
    assert.equal(await rowA.locator('td').nth(usageCol).getAttribute('title'),
      '输入 100 · 输出 100 · 缓存读 600 · 缓存写 100', '用量列悬停分项不对');

    const rowB = await findRow(idB);
    assert.ok(rowB, '全部视图里找不到会话 ' + idB);
    const cellsB = await rowB.locator('td').allTextContents();
    assert.equal((cellsB[usageCol] || '').trim(), '—', '无用量时应显示占位符 —：' + cellsB[usageCol]);

    /* ② 单个项目视图：两列同样存在，用量文本一致 */
    const api = await getJSON('/api/sessions');
    const sessA = api.sessions.find((s) => s.id === idA);
    assert.ok(sessA, 'API 里找不到 ' + idA);
    await click(page.locator('#sidebar .side-item[data-project-id="' + sessA.project + '"]'), '左栏项目');
    await page.waitForTimeout(400);

    const head2 = await page.$$eval(tableSel + ' thead th', (ths) => ths.map((t) => t.textContent.trim()));
    assert.ok(head2.includes('用量'), '单项目视图缺少「用量」列：' + head2.join('/'));
    assert.ok(head2.includes('操作'), '单项目视图缺少「操作」列：' + head2.join('/'));
    assert.ok(!head2.includes('项目'), '单项目视图不该有「项目」列：' + head2.join('/'));
    const usageCol2 = await colIndex(tableSel, '用量');
    const rowA2 = await findRow(idA);
    assert.ok(rowA2, '单项目视图里找不到会话 ' + idA);
    const cellsA2 = await rowA2.locator('td').allTextContents();
    assert.equal((cellsA2[usageCol2] || '').trim(), '900 (77.8%)', '单项目视图用量列文本不对');

    /* ③ 取消确认：不删、不发请求 */
    dialogDecision = 'dismiss';
    lastDialog = '';
    await click(rowA2.locator('td.w-act button'), '行内删除（取消）');
    await page.waitForTimeout(400);
    assert.ok(lastDialog.includes(idA), '确认框没写明要删哪个会话：' + lastDialog);
    assert.ok(lastDialog.includes('7 天'), '确认框没说明 7 天内可恢复：' + lastDialog);
    let cur = await getJSON('/api/sessions');
    assert.ok(cur.sessions.some((s) => s.id === idA), '取消确认后会话被删了');
    assert.ok(await findRow(idA), '取消确认后行不该消失');

    /* ④ 确认删除：进回收站、列表与回收站刷新 */
    dialogDecision = 'accept';
    lastDialog = '';
    const rowA3 = await findRow(idA);
    await click(rowA3.locator('td.w-act button'), '行内删除（确认）');
    await page.waitForFunction(() => {
      const s = document.getElementById('sessions-status');
      return s && /已移到回收站/.test(s.textContent || '');
    }, null, { timeout: 15000, polling: 100 });
    await waitSidebarSynced();

    cur = await getJSON('/api/sessions');
    assert.ok(!cur.sessions.some((s) => s.id === idA), '确认后会话还在列表里');
    assert.ok(!(await findRow(idA)), '确认后行还在表格里');
    const trash = await getJSON('/api/sessions/trash');
    assert.ok(trash.entries.some((e) => e.session_id === idA), '会话没进回收站');

    /* ⑤ 会话已不存在（404）：状态行要报事实而不是成功 */
    fs.unlinkSync(path.join(dir, idGone + '.jsonl'));
    const rowGone = await findRow(idGone);
    assert.ok(rowGone, '找不到用来测 404 的行 ' + idGone);
    dialogDecision = 'accept';
    /* 这次**故意**触发 404 —— 不用 click helper（它会断言无新增错误）；
       只断言新增错误就是那一条 404，然后清掉，让最终 assertNoErrors 查其余。 */
    const errBefore = errors.length;
    await rowGone.locator('td.w-act button').click();
    await page.waitForFunction(() => {
      const s = document.getElementById('sessions-status');
      return s && /已经不在了/.test(s.textContent || '');
    }, null, { timeout: 15000, polling: 100 });
    await waitSidebarSynced();
    const newErrs = errors.slice(errBefore);
    assert.ok(newErrs.length > 0 && newErrs.every((e) => /404/.test(e)),
      '预期只出现 404，实际：' + newErrs.join(' | '));
    errors.length = errBefore;

    assertNoErrors('会话用量列与行内删除');
  } finally {
    dialogDecision = 'accept';
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
