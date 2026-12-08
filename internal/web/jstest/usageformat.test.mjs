/* ccl 控制台 —— 用量纯逻辑的单测（usageformat.js）
 *
 * 为什么单独测：
 *
 *   "缓存占比的占位符规则"是**看不见**的契约 —— 界面上「—」与「0.0%」的
 *   差别肉眼可见，但"哪个格该显示哪个"只有断言能守住。而这两个格背后的
 *   口径是反的：
 *
 *     总量为零            → 「—」   （这一格没有数据）
 *     总量非零、占比为 0  → 「0.0%」（测到了，缓存命中确实是 0）
 *
 *   把两者搞混的后果：用户看到「—」以为是"没数据"，实际是"没有缓存命中"；
 *   或者看到「0.0%」以为是"没数据"，实际是"这一格确实测到了 0"。
 *
 *   另有一条：**totalTokens 是缓存占比的分母**，它必须与后端
 *   （internal/stats 的 TotalTokens）**逐字一致** —— 分母口径错了，界面上的
 *   占比就与后端报的 cache_ratio 对不上（两个数字在同一页上打架）。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SRC = path.join(HERE, '..', 'assets', 'usageformat.js');

/* loadUsageFormat 在 vm 沙箱里加载 usageformat.js，取它导出的纯逻辑。
 *
 * usageformat.js 顶层只定义函数 + 挂 window.CCL，**不碰 document**
 * （DOM 全在 usage.js 里），所以沙箱里给个空 window 就够。
 */
function loadUsageFormat() {
  const src = fs.readFileSync(SRC, 'utf8');
  const sandbox = { window: {} };
  vm.createContext(sandbox);
  vm.runInContext(src, sandbox, { filename: SRC });
  return sandbox.window.CCL.usageFormat;
}

const uf = loadUsageFormat();

/* --------------------------------------------------------------------- */
/* totalTokens：四类之和，且是缓存占比的分母                                */
/* --------------------------------------------------------------------- */

test('totalTokens：四类词元之和', () => {
  const t = { input: 989239, output: 56044, cache_creation: 0, cache_read: 36383340 };
  assert.equal(uf.totalTokens(t), 989239 + 56044 + 0 + 36383340);
});

test('totalTokens：缺字段按 0 算，null 不炸', () => {
  assert.equal(uf.totalTokens({ input: 10, output: 5 }), 15);
  assert.equal(uf.totalTokens({}), 0);
  assert.equal(uf.totalTokens(null), 0);
  assert.equal(uf.totalTokens(undefined), 0);
});

/* --------------------------------------------------------------------- */
/* fmtPct：一位小数                                                        */
/* --------------------------------------------------------------------- */

test('fmtPct：一位小数百分比', () => {
  assert.equal(uf.fmtPct(0.972063), '97.2%');
  assert.equal(uf.fmtPct(1), '100.0%');
  assert.equal(uf.fmtPct(0), '0.0%');
  assert.equal(uf.fmtPct(undefined), '0.0%');
});

/* --------------------------------------------------------------------- */
/* cacheRatioText：两种「零」必须可区分                                    */
/* --------------------------------------------------------------------- */

test('cacheRatioText：总量为零 → 占位符「—」', () => {
  assert.equal(uf.cacheRatioText({ input: 0, output: 0, cache_read: 0, cache_ratio: 0 }), '—');
  assert.equal(uf.cacheRatioText({}), '—');
  assert.equal(uf.cacheRatioText(null), '—');
});

test('cacheRatioText：总量非零、占比为 0 → 「0.0%」而不是占位符', () => {
  /* 有输入输出、就是没命中缓存 —— 这是**测到了 0**，不是"没有数据"。
   * 把它显示成「—」会让用户以为这一格没测过。 */
  assert.equal(
    uf.cacheRatioText({ input: 1000, output: 200, cache_read: 0, cache_ratio: 0 }),
    '0.0%'
  );
});

test('cacheRatioText：正常值 → 一位小数百分比', () => {
  assert.equal(
    uf.cacheRatioText({ input: 989239, output: 56044, cache_read: 36383340, cache_ratio: 0.972063 }),
    '97.2%'
  );
  assert.equal(
    uf.cacheRatioText({ input: 0, output: 0, cache_read: 500, cache_ratio: 1 }),
    '100.0%'
  );
});

test('cacheRatioText：cache_ratio 缺失但总量非零 → 0.0%（不是占位符）', () => {
  assert.equal(uf.cacheRatioText({ input: 100, output: 10 }), '0.0%');
});
