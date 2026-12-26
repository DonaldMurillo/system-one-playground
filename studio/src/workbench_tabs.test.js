import test from 'node:test'
import assert from 'node:assert/strict'
import { createTabStore, filterPaletteItems, isPreviewableDataPath } from './workbench_tabs.js'

test('tab store manages editor and preview tabs cleanly', () => {
  const store = createTabStore()
  const t1 = store.openEditorTab({ path: 'report.sos', source: 'show "hi"' })
  assert.equal(store.active().id, t1.id)
  assert.equal(t1.dirty, false)

  store.updateSource(t1.id, 'show "updated"')
  assert.equal(store.active().dirty, true)

  const p1 = store.openPreviewTab({ path: 'sales.csv', preview: { kind: 'table', totalRows: 3 } })
  assert.equal(store.active().id, p1.id)
  assert.equal(store.list().length, 2)

  // Re-opening same preview tab focuses without duplicating.
  store.openPreviewTab({ path: 'sales.csv', preview: { kind: 'table', totalRows: 4 } })
  assert.equal(store.list().length, 2)
  assert.equal(store.active().preview.totalRows, 4)

  // Closing active preview tab falls back to editor tab.
  store.closeTab(p1.id)
  assert.equal(store.active().id, t1.id)

  store.markSaved(t1.id, { revision: 'rev-2' })
  assert.equal(store.active().dirty, false)
  assert.equal(store.active().revision, 'rev-2')
})

test('previewable data path detection and palette filtering', () => {
  assert.equal(isPreviewableDataPath('q4/sales.csv'), true)
  assert.equal(isPreviewableDataPath('inbox.mbox'), true)
  assert.equal(isPreviewableDataPath('deck.pptx'), true)
  assert.equal(isPreviewableDataPath('pipeline.sos'), false)

  const items = [
    { id: 'run', label: 'Run Active Script', category: 'Workflow' },
    { id: 'preflight', label: 'Pre-Flight Dry-Run Diff', category: 'Safety' },
    { id: 'open:sales.csv', label: 'sales.csv', category: 'Preview Data' },
  ]
  const res = filterPaletteItems(items, 'pre')
  assert.equal(res[0].id, 'preflight')
  assert.equal(res.length, 2)
})
