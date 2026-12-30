/* ccl 控制台 —— 提供商列表 / 归档 UI 的纯逻辑单测（providers.js 的 providerList）
 *
 * 契约点：
 *   - 归档项左栏名称必须带 [已归档] 后缀，活跃项不带；
 *   - 页面标题路径必须区分活跃与 archived/ 子目录；
 *   - 标题行按钮顺序：活跃 保存/复制/归档/删除；归档 保存/复制/恢复/删除
 *     （归档 / 恢复紧挨删除之前，保存排最前）。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SRC = path.join(HERE, '..', 'assets', 'providers.js');
const USAGE_FORMAT_SRC = path.join(HERE, '..', 'assets', 'usageformat.js');

function loadProviderList() {
  const sandbox = { window: {} };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(USAGE_FORMAT_SRC, 'utf8'), sandbox, { filename: USAGE_FORMAT_SRC });
  const src = fs.readFileSync(SRC, 'utf8');
  vm.runInContext(src, sandbox, { filename: SRC });
  return sandbox.window.CCL.providerList;
}

const pl = loadProviderList();

test('活跃 provider 的左栏名称不带归档后缀', () => {
  assert.equal(pl.sidebarLabel({ name: 'minimax', archived: false }), 'minimax');
});

test('归档 provider 的左栏名称追加 [已归档] 后缀', () => {
  assert.equal(pl.sidebarLabel({ name: 'minimax', archived: true }), 'minimax [已归档]');
});

test('活跃 provider 的标题路径是 providers/<name>.json', () => {
  assert.equal(
    pl.displayPath({ name: 'minimax', archived: false }),
    '~/.cc-launcher/providers/minimax.json'
  );
});

test('归档 provider 的标题路径是 providers/archived/<name>.json', () => {
  assert.equal(
    pl.displayPath({ name: 'minimax', archived: true }),
    '~/.cc-launcher/providers/archived/minimax.json'
  );
});

test('活跃 provider 的标题行按钮顺序：保存 / 复制 / 归档 / 删除', () => {
  assert.deepEqual(Array.from(pl.titleActions(false)), ['保存', '复制', '归档', '删除']);
});

test('归档 provider 的标题行按钮顺序：保存 / 复制 / 恢复 / 删除', () => {
  assert.deepEqual(Array.from(pl.titleActions(true)), ['保存', '复制', '恢复', '删除']);
});
