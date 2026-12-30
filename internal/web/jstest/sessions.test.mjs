/* ccl 控制台 —— 会话视图的格式化单测
 *
 * 为什么单独测：
 *
 *   会话表里"体积"与"最后修改"两列是**用户判断该不该删**的依据。44.9 MB 与
 *   "2月前" 说错一点，用户对"这条会话占多大、多久没动"的判断就错了 —— 而
 *   这个错在界面上**看不出来**（都是数字），只有断言能守住。
 *
 * 只测**纯函数**（格式化）。选择集 / 筛选 / 阈值判定都在服务端
 * （POST /api/sessions/prune），前端没有可测的纯逻辑。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SRC = path.join(HERE, '..', 'assets', 'sessions.js');
const USAGE_SRC = path.join(HERE, '..', 'assets', 'usageformat.js');

/* loadFormat 在 vm 沙箱里加载 usageformat.js + sessions.js，取它导出的纯逻辑。
 *
 * sessions.js 顶层只定义函数 + 挂 window.CCL，**不碰 document**（DOM 只在
 * 渲染时用），所以沙箱里给个空 window 就够。usageformat.js 必须先加载 ——
 * fmtUsage 复用它的进位与占位符规则（与页面里 script 顺序一致）。
 */
function loadFormat() {
  const sandbox = { window: {} };
  vm.createContext(sandbox);
  const usageSrc = fs.readFileSync(USAGE_SRC, 'utf8');
  vm.runInContext(usageSrc, sandbox, { filename: USAGE_SRC });
  const src = fs.readFileSync(SRC, 'utf8');
  vm.runInContext(src, sandbox, { filename: SRC });
  return sandbox.window.CCL.sessionsFormat;
}

const sf = loadFormat();

const MIN = 60 * 1000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

/* ago 造一个"距今 n 毫秒"的 RFC 3339 时间戳。 */
function ago(ms) {
  return new Date(Date.now() - ms).toISOString();
}

test('fmtSize：字节 → 可读体积', () => {
  assert.equal(sf.fmtSize(0), '0 B');
  assert.equal(sf.fmtSize(512), '512 B');
  assert.equal(sf.fmtSize(1023), '1023 B');
  assert.equal(sf.fmtSize(1024), '1.0 KB');
  /* 44.9 MB —— design 里的真实例子（单个最大会话 44.9 MB） */
  assert.equal(sf.fmtSize(44.9 * 1024 * 1024), '44.9 MB');
  assert.equal(sf.fmtSize(8.1 * 1024 * 1024), '8.1 MB');
  assert.equal(sf.fmtSize(1024 * 1024 * 1024), '1.0 GB');
});

test('fmtSize：非法输入不炸', () => {
  assert.equal(sf.fmtSize(-1), '--');
  assert.equal(sf.fmtSize(NaN), '--');
  assert.equal(sf.fmtSize(undefined), '--');
  assert.equal(sf.fmtSize('44.9 MB'), '--');
});

test('fmtAgo：最后修改时间 → 相对时间', () => {
  assert.equal(sf.fmtAgo(ago(30 * 1000)), '刚刚');
  assert.equal(sf.fmtAgo(ago(5 * MIN)), '5分钟前');
  assert.equal(sf.fmtAgo(ago(HOUR)), '1小时前');
  assert.equal(sf.fmtAgo(ago(3 * DAY)), '3天前');
  /* 62 天 → 2 个月（30 天一个月） */
  assert.equal(sf.fmtAgo(ago(62 * DAY)), '2月前');
  assert.equal(sf.fmtAgo(ago(400 * DAY)), '1年前');
});

test('fmtAgo：非法输入不炸', () => {
  assert.equal(sf.fmtAgo(''), '--');
  assert.equal(sf.fmtAgo(null), '--');
  assert.equal(sf.fmtAgo('not a date'), '--');
});

test('fmtSelection：汇总条文字', () => {
  assert.equal(sf.fmtSelection(0, 0), '已选 0 项 · 0 B');
  assert.equal(sf.fmtSelection(3, 44.9 * 1024 * 1024), '已选 3 项 · 44.9 MB');
});

test('fmtUsage：总词元（缓存占比），复用 usageformat 的进位规则', () => {
  assert.equal(sf.fmtUsage({
    total: 83656086, input: 555661, output: 330792,
    cache_read: 82769633, cache_creation: 0, cache_ratio: 0.9879
  }), '83.7M (98.8%)');
  /* 总量非零、占比真的是 0 → 0.0%，不是占位符 */
  assert.equal(sf.fmtUsage({
    total: 500, input: 500, output: 0,
    cache_read: 0, cache_creation: 0, cache_ratio: 0
  }), '500 (0.0%)');
});

test('fmtUsage：无数据或总量为零 → 占位符「—」', () => {
  assert.equal(sf.fmtUsage(null), '—');
  assert.equal(sf.fmtUsage(undefined), '—');
  assert.equal(sf.fmtUsage({ total: 0, input: 0, output: 0, cache_read: 0, cache_creation: 0 }), '—');
  assert.equal(sf.fmtUsage({}), '—');
});

test('usageTitle：悬停分项', () => {
  assert.equal(sf.usageTitle({
    total: 83656086, input: 555661, output: 330792,
    cache_read: 82769633, cache_creation: 0, cache_ratio: 0.9879
  }), '输入 556K · 输出 331K · 缓存读 82.8M · 缓存写 0');
  assert.equal(sf.usageTitle(null), '');
  assert.equal(sf.usageTitle({ total: 0, input: 0, output: 0, cache_read: 0, cache_creation: 0 }), '');
});

test('fmtWhen：1 小时内给相对时间，超过 1 小时给具体日期时间', () => {
  const now = Date.now();
  assert.equal(sf.fmtWhen(new Date(now - 30 * 1000).toISOString()), '刚刚');
  assert.equal(sf.fmtWhen(new Date(now - 5 * 60 * 1000).toISOString()), '5分钟前');
  assert.equal(sf.fmtWhen(new Date(now - 30 * 60 * 1000).toISOString()), '30分钟前');

  /* 超过 1 小时 → 具体日期时间 */
  const old = new Date(now - 3 * 60 * 60 * 1000);
  assert.match(sf.fmtWhen(old.toISOString()), /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
  assert.equal(sf.fmtWhen(old.toISOString()), sf.fmtDateTime(old.toISOString()));

  assert.equal(sf.fmtWhen(''), '--');
  assert.equal(sf.fmtWhen('not a date'), '--');
});

test('fmtDateTime：绝对日期时间', () => {
  const d = new Date(2026, 10, 27, 16, 6, 0);
  assert.equal(sf.fmtDateTime(d.toISOString()), '2026-11-27 16:06');
  assert.equal(sf.fmtDateTime(''), '--');
});

test('ellipsisPath：长路径从**开头**省，保留最后一个路径节点', () => {
  /* 短路径原样 */
  assert.equal(sf.ellipsisPath('~/workspace/ops'), '~/workspace/ops');
  assert.equal(sf.ellipsisPath(''), '');

  /* 长路径 → 「.../最后一段」 */
  assert.equal(sf.ellipsisPath('~/workspace/community-management'), '.../community-management');
  assert.equal(sf.ellipsisPath('~/workspace/community-management', 40), '~/workspace/community-management');
  assert.equal(sf.ellipsisPath('~/workspace/golang/daily-report-notice'), '.../daily-report-notice');

  /* 最后一段永远保留（用户唯一认得出来的东西） */
  const long = '/home/user/very/deep/nested/path/to/some/project-name';
  const out = sf.ellipsisPath(long);
  assert.ok(out.startsWith('.../'), '长路径该以 .../ 开头：' + out);
  assert.ok(out.endsWith('project-name'), '最后一段该保留：' + out);
  assert.ok(out.length < long.length, '省略后该更短');
});

test('ellipsisPath：Windows 路径按反斜杠切段，省略号也保持原风格', () => {
  /* 短路径原样（保留反斜杠，不乱改风格） */
  assert.equal(sf.ellipsisPath('D:\\work\\proj'), 'D:\\work\\proj');

  /* 长路径 → 「...\最后一段」，不能出现正斜杠 */
  const win = 'D:\\WuhuTech\\A2026HangYeDaShi\\branch_zhong_hai_you\\spark_industry_master';
  assert.equal(sf.ellipsisPath(win), '...\\spark_industry_master');
  assert.equal(sf.ellipsisPath(win, 40), '...\\spark_industry_master');
  assert.equal(sf.ellipsisPath(win, 60),
    '...\\branch_zhong_hai_you\\spark_industry_master');

  /* 最后一段永远保留，且整串确实变短了 */
  const out = sf.ellipsisPath(win, 24);
  assert.ok(out.startsWith('...\\'), '长路径该以 ...\\ 开头：' + out);
  assert.ok(out.endsWith('spark_industry_master'), '最后一段该保留：' + out);
  assert.ok(out.indexOf('/') === -1, 'Windows 路径不该混入正斜杠：' + out);
  assert.ok(out.length < win.length, '省略后该更短');
});

test('ellipsisPath：盘符与混合分隔符路径不丢段', () => {
  /* 盘符段含冒号，不能被当成空段或切坏 */
  assert.equal(sf.ellipsisPath('D:\\work\\proj', 12), 'D:\\work\\proj');
  assert.equal(sf.ellipsisPath('D:\\work\\proj', 11), '...\\proj');

  /* 混合分隔符：只要含反斜杠就按 Windows 风格输出，两种分隔符都能切段 */
  assert.equal(sf.ellipsisPath('D:\\work/proj/sub', 10), '...\\sub');
});

test('ellipsisPathToWidth：量不出宽度时退回按字符数（vm 沙箱里没有 canvas）', () => {
  /* 沙箱里没有 document → 量宽度返回 0 → 走降级路径 */
  assert.equal(sf.ellipsisPathToWidth('~/workspace/ops', 300, '14px sans-serif'), '~/workspace/ops');
  assert.equal(sf.ellipsisPathToWidth('', 300, '14px sans-serif'), '');
  /* 宽度为 0（量不出来）时退回 ellipsisPath 的字符数策略 */
  assert.equal(sf.ellipsisPathToWidth('~/workspace/community-management', 0),
    sf.ellipsisPath('~/workspace/community-management'));
  /* Windows 路径同样退回原风格（反斜杠切段 + ...\） */
  const win = 'D:\\WuhuTech\\A2026HangYeDaShi\\branch_zhong_hai_you\\spark_industry_master';
  assert.equal(sf.ellipsisPathToWidth(win, 0), sf.ellipsisPath(win));
  assert.ok(sf.ellipsisPathToWidth(win, 0).startsWith('...\\'));
});

test('selKey：选择集的键含项目与 id', () => {
  assert.equal(sf.selKey('abcd1234', 'S1'), 'abcd1234/S1');
  /* 不同项目的同名 id 不该撞 */
  assert.notEqual(sf.selKey('abcd1234', 'S1'), sf.selKey('ffff0000', 'S1'));
});
