/* ccl 控制台 —— 用量表的纯逻辑单测（providers.js 的 providerUsage）
 *
 * 为什么单独测：
 *
 *   **列名与行名的顺序是契约**，不是实现细节 —— 用户看到的就是
 *   "总量 / 输入 / 输出 / 缓存读 / 缓存写 / 缓存占比" 与
 *   "今日 / 昨日 / 本周" 这两组词与它们的顺序。改错了界面不会报错、
 *   只会"看起来不对"，只有断言能守住。
 *
 *   另一条是**占位符规则**：窗口总量为零时整行是「—」，而不是 0。
 *   0 说的是"测到了、值正好是 0"，「—」说的是"这一格没有数据" ——
 *   搞混了用户会以为功能坏了。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SRC = path.join(HERE, '..', 'assets', 'providers.js');
/* usageformat.js 必须**先**加载：providers.js 顶层就取 window.CCL.usageFormat
 * （与生产环境的加载顺序一致 —— 见 index.html）。 */
const USAGE_FORMAT_SRC = path.join(HERE, '..', 'assets', 'usageformat.js');

/* loadProviderUsage 在 vm 沙箱里加载 usageformat.js + providers.js。 */
function loadProviderUsage() {
  const sandbox = { window: {} };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(USAGE_FORMAT_SRC, 'utf8'), sandbox, { filename: USAGE_FORMAT_SRC });
  const src = fs.readFileSync(SRC, 'utf8');
  vm.runInContext(src, sandbox, { filename: SRC });
  return sandbox.window.CCL.providerUsage;
}

const pu = loadProviderUsage();

/* 一个有量的窗口（口径与后端一致：总量 = 四类之和）。 */
const usedWindow = {
  total: 37428623,
  input: 989239,
  output: 56044,
  cache_read: 36383340,
  cache_creation: 0,
  cache_ratio: 0.972063,
};

/* 一个没有量的窗口：总量为零 → 整行占位符。 */
const emptyWindow = {
  total: 0,
  input: 0,
  output: 0,
  cache_read: 0,
  cache_creation: 0,
  cache_ratio: null,
};

/* --------------------------------------------------------------------- */
/* 列名与行名（契约）                                                     */
/* --------------------------------------------------------------------- */

/* 注意：数组一律用 Array.from 搬到宿主 realm ——
 * 沙箱里造的 Array 的原型与宿主不同，assert/strict 的 deepEqual
 * (= deepStrictEqual) 会因**原型不同**而报红（内容一模一样也红）。 */
test('列名与顺序：总量 / 输入 / 输出 / 缓存读 / 缓存写 / 缓存占比', () => {
  assert.deepEqual(Array.from(pu.USAGE_COLS),
    ['总量', '输入', '输出', '缓存读', '缓存写', '缓存占比']);
});

test('行名与顺序：今日 / 昨日 / 本周', () => {
  assert.deepEqual(Array.from(pu.USAGE_ROWS, (r) => r.label),
    ['今日', '昨日', '本周']);
});

test('行键：today / yesterday / week（对应端点响应的三个窗口）', () => {
  assert.deepEqual(Array.from(pu.USAGE_ROWS, (r) => r.key),
    ['today', 'yesterday', 'week']);
});

/* --------------------------------------------------------------------- */
/* 单元格文本                                                             */
/* --------------------------------------------------------------------- */

test('有量时：各列渲染成进位写法 / 一位小数百分比', () => {
  assert.equal(pu.usageCellText(usedWindow, 'total'), '37.4M');
  assert.equal(pu.usageCellText(usedWindow, 'input'), '989K');
  assert.equal(pu.usageCellText(usedWindow, 'output'), '56.0K');
  assert.equal(pu.usageCellText(usedWindow, 'cache_read'), '36.4M');
  assert.equal(pu.usageCellText(usedWindow, 'cache_creation'), '0');
  assert.equal(pu.usageCellText(usedWindow, 'cache_ratio'), '97.2%');
});

test('总量为零时：每一格都是占位符「—」（不是 0）', () => {
  for (const key of ['total', 'input', 'output', 'cache_read', 'cache_creation', 'cache_ratio']) {
    assert.equal(pu.usageCellText(emptyWindow, key), '—',
      key + ' 在总量为零时应该是占位符');
  }
});

test('窗口缺失（null）时也是占位符，不炸', () => {
  assert.equal(pu.usageCellText(null, 'total'), '—');
  assert.equal(pu.usageCellText(undefined, 'cache_ratio'), '—');
});

test('未知列名 → 占位符（不返回 undefined）', () => {
  assert.equal(pu.usageCellText(usedWindow, 'no_such_column'), '—');
});
