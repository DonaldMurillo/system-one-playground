// Pure multi-tab workbench state manager & command palette matcher.
// Supports both code editor tabs (.sos / text) and inline rich data preview tabs.

export function createTabStore() {
  const tabs = []
  let activeId = null
  let untitledSeq = 1

  function findById(id) {
    return tabs.find((t) => t.id === id) || null
  }

  function openEditorTab({ id, path = '', title, source = '', saved = source, revision = '', language = 'sos', isExample = false }) {
    const tabId = id || (path ? `file:${path}` : `untitled:${untitledSeq++}`)
    const existing = findById(tabId)
    if (existing) {
      if (source !== undefined && !existing.dirty && existing.source !== source) {
        existing.source = source
        existing.saved = saved
        existing.revision = revision
      }
      activeId = existing.id
      return existing
    }
    const tab = {
      id: tabId,
      kind: 'editor',
      path,
      title: title || (path ? path.split('/').pop() : `untitled-${untitledSeq - 1}.sos`),
      source,
      saved,
      revision,
      language,
      isExample,
      dirty: source !== saved,
    }
    tabs.push(tab)
    activeId = tab.id
    return tab
  }

  function openPreviewTab({ path, title, preview }) {
    const tabId = `preview:${path}`
    const existing = findById(tabId)
    if (existing) {
      existing.preview = preview
      activeId = existing.id
      return existing
    }
    const tab = {
      id: tabId,
      kind: 'preview',
      path,
      title: title || path.split('/').pop() || path,
      preview,
      dirty: false,
    }
    tabs.push(tab)
    activeId = tab.id
    return tab
  }

  function updateSource(id, nextSource) {
    const tab = findById(id)
    if (!tab || tab.kind !== 'editor') return null
    tab.source = nextSource
    tab.dirty = tab.source !== tab.saved
    return tab
  }

  function markSaved(id, { path, revision, source } = {}) {
    const tab = findById(id)
    if (!tab || tab.kind !== 'editor') return null
    if (path) {
      tab.path = path
      tab.title = path.split('/').pop()
      tab.id = `file:${path}`
      tab.isExample = false
      if (activeId === id) activeId = tab.id
    }
    if (source !== undefined) tab.source = source
    tab.saved = tab.source
    if (revision !== undefined) tab.revision = revision
    tab.dirty = false
    return tab
  }

  function closeTab(id) {
    const idx = tabs.findIndex((t) => t.id === id)
    if (idx === -1) return active()
    tabs.splice(idx, 1)
    if (activeId === id) {
      const next = tabs[Math.min(idx, tabs.length - 1)] || null
      activeId = next ? next.id : null
    }
    return active()
  }

  function setActive(id) {
    const tab = findById(id)
    if (!tab) return null
    activeId = tab.id
    return tab
  }

  function active() {
    return findById(activeId)
  }

  function list() {
    return tabs.slice()
  }

  return {
    openEditorTab,
    openPreviewTab,
    updateSource,
    markSaved,
    closeTab,
    setActive,
    active,
    list,
    findById,
  }
}

export function isPreviewableDataPath(path) {
  const lower = String(path || '').toLowerCase()
  return /\.(csv|tsv|xlsx|mbox|eml|ics|pdf|docx|pptx|html|htm|svg)$/.test(lower)
}

export function filterPaletteItems(items, query) {
  const tokens = String(query || '').trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (!tokens.length) return items.slice(0, 40)
  const scored = []
  for (const item of items) {
    const hay = `${item.label || ''} ${item.category || ''} ${item.detail || ''}`.toLowerCase()
    if (!tokens.every((t) => hay.includes(t))) continue
    const labelLower = String(item.label || '').toLowerCase()
    const score = tokens.reduce((acc, t) => acc + (labelLower.startsWith(t) ? 10 : labelLower.includes(t) ? 5 : 1), 0)
    scored.push({ item, score })
  }
  scored.sort((a, b) => b.score - a.score || String(a.item.label).localeCompare(String(b.item.label)))
  return scored.slice(0, 40).map((s) => s.item)
}
