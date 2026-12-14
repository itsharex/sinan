import { test } from 'node:test';
import assert from 'node:assert/strict';
import { applySearchUpdate, shouldShowResultsPanel } from '../src/searchState.ts';

test('首次输入尚未返回时不展开空结果面板，返回后立即展示', () => {
  assert.equal(shouldShowResultsPanel(false, 0, false), false);
  assert.equal(shouldShowResultsPanel(true, 0, false), false);
  assert.equal(shouldShowResultsPanel(true, 0, true), true);
  assert.equal(shouldShowResultsPanel(true, 2, false), true);
});

test('连续输入时保留上次结果，慢 Provider 空中间帧不清空列表', () => {
  const previous = {
    items: [{ key: 'app/safari' }, { key: 'app/slack' }],
    selection: { key: 'app/slack', manual: true },
    settled: true,
    failures: 0,
    lastAppliedQueryId: '10',
  };
  const emptyPartial = applySearchUpdate(previous, { queryId: '11', items: [], failures: [], done: false }, '11');
  assert.equal(emptyPartial.applied, false);
  assert.deepEqual(emptyPartial.items, previous.items);

  const stale = applySearchUpdate(previous, { queryId: '10', items: [{ key: 'old' }], failures: [], done: true }, '11');
  assert.equal(stale.applied, false);
});

test('新查询有效结果覆盖旧结果并重置选区，同查询增量更新保留手动选区', () => {
  const previous = {
    items: [{ key: 'app/safari' }, { key: 'app/slack' }],
    selection: { key: 'app/slack', manual: true },
    settled: true,
    failures: 0,
    lastAppliedQueryId: '10',
  };
  const firstBatch = applySearchUpdate(previous, { queryId: '11', items: [{ key: 'cmd/settings' }], failures: [], done: false }, '11');
  assert.equal(firstBatch.applied, true);
  assert.deepEqual(firstBatch.items, [{ key: 'cmd/settings' }]);
  assert.deepEqual(firstBatch.selection, { key: 'cmd/settings', manual: false });

  const userMoved = { ...firstBatch, selection: { key: 'cmd/settings', manual: true } };
  const secondBatch = applySearchUpdate(userMoved, { queryId: '11', items: [{ key: 'app/safari' }, { key: 'cmd/settings' }], failures: ['x'], done: true }, '11');
  assert.equal(secondBatch.applied, true);
  assert.deepEqual(secondBatch.selection, { key: 'cmd/settings', manual: true });
  assert.equal(secondBatch.settled, true);
  assert.equal(secondBatch.failures, 1);
});

test('最终无结果时覆盖为空列表并标记 settled', () => {
  const previous = {
    items: [{ key: 'app/safari' }],
    selection: { key: 'app/safari', manual: false },
    settled: true,
    failures: 0,
    lastAppliedQueryId: '10',
  };
  const emptyFinal = applySearchUpdate(previous, { queryId: '11', items: [], failures: [], done: true }, '11');
  assert.equal(emptyFinal.applied, true);
  assert.deepEqual(emptyFinal.items, []);
  assert.deepEqual(emptyFinal.selection, { key: '', manual: false });
  assert.equal(emptyFinal.settled, true);
});
