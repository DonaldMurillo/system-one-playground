import * as monaco from 'monaco-editor'
import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import { registerSOSLanguage } from './sos.js'
import { installLanguageServices, diagnosticColumn } from './lsp.js'
import { commandLeaves, effectiveInputs, findByPath } from './commands.js'
import { normalizeCatalog } from './vocabulary.js'
import { createTabStore, isPreviewableDataPath } from './workbench_tabs.js'
import { renderPreviewTab } from './preview_view.js'
import { createCommandPalette } from './palette.js'
import { renderSidebarView } from './views_sidebar.js'
import { renderBottomPanel, renderAuxPanel } from './views_panels.js'
import './style.css'

self.MonacoEnvironment = { getWorker: () => new editorWorker() }

const TOKEN = window.__SOS_STUDIO_TOKEN__ || new URLSearchParams(location.search).get('token')
if (!TOKEN) {
  document.body.innerHTML =
    '<pre style="padding:2em;color:#f14c4c;font-family:monospace">Missing studio session token — start SysOneScript Studio via `sos studio`.</pre>'
  throw new Error('missing session token')
}
if (location.search) history.replaceState(null, '', location.pathname)

const $ = (id) => document.getElementById(id)
const tabStore = createTabStore()

const state = {
  session: null,
  theme: localStorage.getItem('sos.studio.theme') || 'dark',
  leftView: 'explorer',
  bottomPanel: 'problems',
  auxTab: 'chat',
  leftOpen: true,
  bottomOpen: true,
  rightOpen: true,
  running: false,
  analyzing: false,
  chatBusy: false,
  projectFiles: [],
  examples: [],
  discovery: { files: [], suggestions: [] },
  catalogTables: [],
  dag: { nodes: [], edges: [] },
  connectors: [],
  vocabulary: null,
  sandbox: { readOnly: false, autoSnapshot: true, denyNetwork: false, allowedWriteDirs: [] },
  snapshots: [],
  daemon: { jobs: [], history: [], alerts: [] },
  diagnostics: [],
  quickFixes: [],
  commandsTree: null,
  selectedCommandPath: [],
  commandArgs: {},
  lastRun: null,
  lastPreflight: null,
  streams: [],
  analysis: null,
  plan: null,
  chatMessages: [],
  activeTab: null,
}

async function api(path, body, method = 'POST', signal) {
  const active = tabStore.active()
  if (body && typeof body.source === 'string' && active?.kind === 'editor' && active.path?.endsWith('.sos') && !body.path) {
    body = { ...body, path: active.path }
  }
  const actualMethod = body !== undefined ? 'POST' : method
  const headers = { 'X-Studio-Token': TOKEN }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch(path, {
    method: actualMethod,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
    signal,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const err = new Error((data.error && data.error.message) || res.statusText || 'Request failed')
    err.status = res.status
    err.kind = data.error?.kind
    err.analysis = data.analysis
    throw err
  }
  return data
}

// ---- Monaco Setup & Authentic VS Code Dark+ / Light+ Themes ----
registerSOSLanguage(monaco)
const languageServices = installLanguageServices(
  monaco,
  (p, b, m, sig) => api(p, b, m, sig),
  () => ({}),
  () => state.analysis?.analysis || null,
)

monaco.editor.defineTheme('sos-dark-plus', {
  base: 'vs-dark',
  inherit: true,
  semanticHighlighting: true,
  rules: [
    { token: 'keyword', foreground: '569cd6' },
    { token: 'connector', foreground: '9cdcfe' },
    { token: 'operator', foreground: 'd4d4d4' },
    { token: 'judgment', foreground: 'dcdcaa', fontStyle: 'bold' },
    { token: 'type', foreground: '4ec9b0' },
    { token: 'literal', foreground: '569cd6' },
    { token: 'string', foreground: 'ce9178' },
    { token: 'number', foreground: 'b5cea8' },
    { token: 'variable', foreground: '9cdcfe' },
    { token: 'parameter', foreground: '9cdcfe' },
    { token: 'function', foreground: 'dcdcaa' },
    { token: 'namespace', foreground: '4ec9b0' },
    { token: 'comment', foreground: '6a9955', fontStyle: 'italic' },
  ],
  colors: {
    'editor.background': '#1e1e1e',
    'editor.foreground': '#d4d4d4',
    'editor.lineHighlightBackground': '#282828',
    'editorLineNumber.foreground': '#858585',
    'editorLineNumber.activeForeground': '#c6c6c6',
    'editor.selectionBackground': '#264f78',
    'editorCursor.foreground': '#aeafad',
  },
})

monaco.editor.defineTheme('sos-light-plus', {
  base: 'vs',
  inherit: true,
  semanticHighlighting: true,
  rules: [
    { token: 'keyword', foreground: '0000ff' },
    { token: 'connector', foreground: '001080' },
    { token: 'judgment', foreground: '795e26', fontStyle: 'bold' },
    { token: 'type', foreground: '267f99' },
    { token: 'string', foreground: 'a31515' },
    { token: 'number', foreground: '098658' },
    { token: 'function', foreground: '795e26' },
    { token: 'comment', foreground: '008000', fontStyle: 'italic' },
  ],
  colors: {
    'editor.background': '#ffffff',
    'editor.foreground': '#1e1e1e',
    'editor.lineHighlightBackground': '#f5f5f5',
  },
})

let suppressEditorChange = false
const editor = monaco.editor.create($('editor-host'), {
  value: '',
  language: 'sos',
  theme: state.theme === 'light' ? 'sos-light-plus' : 'sos-dark-plus',
  fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Cascadia Code", monospace',
  fontSize: 13,
  lineHeight: 20,
  minimap: { enabled: false },
  wordWrap: 'on',
  automaticLayout: true,
  tabSize: 2,
  scrollBeyondLastLine: false,
  padding: { top: 8 },
  fixedOverflowWidgets: true,
  'semanticHighlighting.enabled': true,
})

function applyTheme(next) {
  state.theme = next === 'light' ? 'light' : 'dark'
  document.documentElement.setAttribute('data-theme', state.theme)
  monaco.editor.setTheme(state.theme === 'light' ? 'sos-light-plus' : 'sos-dark-plus')
  localStorage.setItem('sos.studio.theme', state.theme)
}
applyTheme(state.theme)

// ---- Status & Layout Renderers ----
function setRunStatus(text) {
  $('status-run').textContent = text
}

function updateSafetyUI() {
  const sb = state.sandbox || {}
  const pill = $('btn-safety-pill')
  const label = $('safety-pill-label')
  const st = $('status-safety')
  pill.classList.remove('readonly', 'unprotected')
  if (sb.readOnly) {
    pill.classList.add('readonly')
    label.textContent = 'Read-Only'
    st.textContent = 'Sandbox: Read-Only'
  } else if (sb.autoSnapshot) {
    label.textContent = sb.denyNetwork ? 'Snapshot · Offline' : 'Auto-Snapshot'
    st.textContent = sb.denyNetwork ? 'Snapshot: ON · No Net' : 'Snapshot: ON'
  } else {
    pill.classList.add('unprotected')
    label.textContent = sb.denyNetwork ? 'Offline Mode' : 'Direct Write'
    st.textContent = 'Snapshot: OFF'
  }
}

function updateLayoutVisibility() {
  $('left-sidebar').hidden = !state.leftOpen
  $('resizer-left').hidden = !state.leftOpen
  $('bottom-panel').hidden = !state.bottomOpen
  $('resizer-bottom').hidden = !state.bottomOpen
  $('right-sidebar').hidden = !state.rightOpen
  $('resizer-right').hidden = !state.rightOpen
  $('toggle-left').classList.toggle('active', state.leftOpen)
  $('toggle-left').setAttribute('aria-pressed', String(state.leftOpen))
  $('toggle-bottom').classList.toggle('active', state.bottomOpen)
  $('toggle-bottom').setAttribute('aria-pressed', String(state.bottomOpen))
  $('toggle-right').classList.toggle('active', state.rightOpen)
  $('toggle-right').setAttribute('aria-pressed', String(state.rightOpen))
  document.querySelectorAll('.panel-tab[data-panel]').forEach((b) => {
    b.classList.toggle('active', b.dataset.panel === state.bottomPanel)
  })
  document.querySelectorAll('.aux-tab[data-aux]').forEach((b) => {
    b.classList.toggle('active', b.dataset.aux === state.auxTab)
  })
  editor.layout()
}

function renderTabs() {
  const host = $('editor-tabs')
  host.replaceChildren()
  const active = tabStore.active()
  state.activeTab = active

  for (const tab of tabStore.list()) {
    const el = document.createElement('div')
    el.className = 'editor-tab' + (active && active.id === tab.id ? ' active' : '')
    el.setAttribute('role', 'tab')
    el.setAttribute('aria-selected', String(Boolean(active && active.id === tab.id)))
    el.title = tab.path || tab.title
    el.onclick = () => switchToTab(tab.id)

    const badge = document.createElement('span')
    badge.className = 'tab-kind-badge' + (tab.kind === 'preview' ? ' data' : '')
    badge.textContent = tab.kind === 'preview' ? (tab.preview?.format || 'data').slice(0, 4) : 'sos'

    const title = document.createElement('span')
    title.className = 'tab-title'
    title.textContent = tab.title

    el.append(badge, title)
    if (tab.dirty) {
      const dot = document.createElement('span')
      dot.className = 'tab-dirty-dot'
      dot.title = 'Unsaved changes'
      el.append(dot)
    }

    const closeBtn = document.createElement('button')
    closeBtn.type = 'button'
    closeBtn.className = 'tab-close'
    closeBtn.textContent = '×'
    closeBtn.title = 'Close tab'
    closeBtn.onclick = (e) => {
      e.stopPropagation()
      const next = tabStore.closeTab(tab.id)
      if (!next) {
        tabStore.openEditorTab({ title: 'untitled.sos', source: '' })
      }
      syncActiveTabToStage()
    }
    el.append(closeBtn)
    host.append(el)
  }
}

function syncActiveTabToStage() {
  const tab = tabStore.active()
  state.activeTab = tab
  renderTabs()
  renderSidebar()

  if (!tab) return

  if (tab.kind === 'preview') {
    $('editor-host').hidden = true
    $('preview-host').hidden = false
    $('breadcrumb-path').textContent = `${tab.path} (Preview)`
    $('breadcrumb-meta').textContent = tab.preview?.kind === 'table' ? `${tab.preview.totalRows} rows` : (tab.preview?.format || '')
    $('command-runbar').hidden = true
    renderPreviewTab($('preview-host'), tab, {
      onCreateWorkflow: (preview) => createWorkflowFromPreview(preview),
      onRefresh: (path) => openPreviewTab(path),
    })
    return
  }

  $('preview-host').hidden = true
  $('editor-host').hidden = false
  $('breadcrumb-path').textContent = tab.path || tab.title
  $('breadcrumb-meta').textContent = tab.dirty ? 'Modified' : (tab.path ? 'Saved' : 'Buffer')

  suppressEditorChange = true
  const model = editor.getModel()
  if (model && model.getValue() !== tab.source) {
    model.setValue(tab.source)
  }
  const lang = tab.path?.endsWith('.json') ? 'json' : (!tab.path || tab.path.endsWith('.sos')) ? 'sos' : 'plaintext'
  if (model) monaco.editor.setModelLanguage(model, lang)
  suppressEditorChange = false
  editor.layout()
  scheduleCheck()
}

function switchToTab(id) {
  const current = tabStore.active()
  if (current?.kind === 'editor') {
    tabStore.updateSource(current.id, editor.getValue())
  }
  tabStore.setActive(id)
  syncActiveTabToStage()
}

function getActiveSource() {
  const tab = tabStore.active()
  if (tab?.kind === 'editor') {
    const val = editor.getValue()
    tabStore.updateSource(tab.id, val)
    return val
  }
  const firstEditor = tabStore.list().find((t) => t.kind === 'editor')
  return firstEditor ? firstEditor.source : ''
}

function ensureEditorTabActive() {
  const tab = tabStore.active()
  if (tab?.kind === 'editor') return tab
  const existing = tabStore.list().find((t) => t.kind === 'editor')
  if (existing) {
    tabStore.setActive(existing.id)
    syncActiveTabToStage()
    return existing
  }
  const created = tabStore.openEditorTab({ title: 'workflow.sos', source: '' })
  syncActiveTabToStage()
  return created
}

// ---- Check, Diagnostics & Quick Fixes ----
let checkTimer = null
function scheduleCheck() {
  clearTimeout(checkTimer)
  checkTimer = setTimeout(() => runCheck().catch(() => {}), 260)
}

async function runCheck() {
  const tab = tabStore.active()
  if (!tab || tab.kind !== 'editor') return
  if (tab.path && !tab.path.endsWith('.sos')) return
  const source = editor.getValue()
  const res = await api('/api/check', { source, path: tab.path || '' })
  state.diagnostics = res.diagnostics || []
  state.quickFixes = res.quickFixes || []
  state.commandsTree = res.commands || null
  renderCommandRunbar()

  const model = editor.getModel()
  if (model) {
    monaco.editor.setModelMarkers(
      model,
      'sos',
      state.diagnostics.map((d) => {
        const line = Math.max(1, d.line || 1)
        const col = Math.max(1, diagnosticColumn(source, d))
        const isWarn = String(d.severity || '').toLowerCase() === 'warning'
        return {
          startLineNumber: line,
          startColumn: col,
          endLineNumber: line,
          endColumn: Math.max(col + 1, model.getLineMaxColumn(Math.min(line, model.getLineCount()))),
          message: d.message || 'Diagnostic',
          severity: isWarn ? monaco.MarkerSeverity.Warning : monaco.MarkerSeverity.Error,
        }
      }),
    )
  }

  const errCount = state.diagnostics.filter((d) => String(d.severity || '').toLowerCase() !== 'warning').length
  const warnCount = state.diagnostics.length - errCount
  $('status-problems').textContent = `${errCount} Error${errCount === 1 ? '' : 's'} · ${warnCount} Warning${warnCount === 1 ? '' : 's'}`
  const badge = $('badge-problems')
  badge.textContent = String(state.diagnostics.length + state.quickFixes.length)
  badge.classList.toggle('has-errors', errCount > 0)

  if (state.bottomPanel === 'problems') renderBottom()
}

function renderCommandRunbar() {
  const bar = $('command-runbar')
  bar.replaceChildren()
  if (!state.commandsTree) {
    bar.hidden = true
    state.selectedCommandPath = []
    state.commandArgs = {}
    return
  }
  const leaves = commandLeaves(state.commandsTree, [], [])
  if (!leaves.length) {
    bar.hidden = true
    return
  }
  bar.hidden = false
  const sel = document.createElement('select')
  leaves.forEach((leaf, idx) => {
    const opt = document.createElement('option')
    opt.value = String(idx)
    opt.textContent = leaf.path.join(' ')
    sel.append(opt)
  })
  const updateSelected = () => {
    const leaf = leaves[Number(sel.value) || 0]
    state.selectedCommandPath = leaf.path
    const ancestors = []
    for (let i = 1; i < leaf.path.length; i++) {
      const n = findByPath(state.commandsTree, leaf.path.slice(0, i))
      if (n) ancestors.push(n)
    }
    const inputs = effectiveInputs(leaf.node, ancestors)
    while (bar.children.length > 1) bar.removeChild(bar.lastChild)
    state.commandArgs = {}
    for (const inp of inputs) {
      const box = document.createElement('input')
      box.placeholder = inp.name
      box.oninput = () => { state.commandArgs[inp.name] = box.value }
      bar.append(box)
    }
  }
  sel.onchange = updateSelected
  bar.append(sel)
  updateSelected()
}

function applyQuickFix(fx) {
  const tab = ensureEditorTabActive()
  let src = editor.getValue()
  if (fx.original && fx.replacement && src.includes(fx.original)) {
    src = src.replace(fx.original, fx.replacement)
    editor.setValue(src)
    tabStore.updateSource(tab.id, src)
    renderTabs()
    setRunStatus(`Applied quick fix: ${fx.replacement}`)
    scheduleCheck()
  }
}

// ---- Actions & API Flows ----
async function refreshWorkspace() {
  try {
    const [treeRes, discRes] = await Promise.all([
      api('/api/project', { action: 'tree' }).catch(() => ({ files: [] })),
      api('/api/discover', undefined, 'GET').catch(() => ({ files: [], suggestions: [] })),
    ])
    state.projectFiles = treeRes.files || []
    state.discovery = { files: discRes.files || [], suggestions: discRes.suggestions || [] }
    renderSidebar()
  } catch (e) {
    setRunStatus(`Refresh failed: ${e.message}`)
  }
}

async function openProjectFile(path) {
  const existing = tabStore.findById(`file:${path}`)
  if (existing) {
    switchToTab(existing.id)
    return
  }
  const r = await api('/api/project', { action: 'read', path })
  tabStore.openEditorTab({ path, source: r.source, saved: r.source, revision: r.revision })
  syncActiveTabToStage()
}

async function openPreviewTab(path) {
  try {
    setRunStatus(`Previewing ${path}…`)
    const res = await api(`/api/preview?path=${encodeURIComponent(path)}`, undefined, 'GET')
    tabStore.openPreviewTab({ path, preview: res.preview })
    syncActiveTabToStage()
    setRunStatus(`Preview ready: ${path}`)
  } catch (e) {
    setRunStatus(`Preview error: ${e.message}`)
  }
}

function createWorkflowFromPreview(preview) {
  const existingSug = (state.discovery?.suggestions || []).find((s) => s.files?.includes(preview.path))
  const readFmt = preview.format === 'jsonl' ? 'lines of json' : (preview.format || 'csv')
  const prompt = existingSug
    ? existingSug.prompt
    : `read ${JSON.stringify(preview.path)} as ${readFmt} called rows\nshow rows`
  const stem = preview.path.split('/').pop().replace(/\.[^.]+$/, '')
  tabStore.openEditorTab({
    title: `${stem}_workflow.sos`,
    source: prompt,
    saved: '',
  })
  syncActiveTabToStage()
  setRunStatus(`Created workflow for ${preview.path}`)
}

function openSuggestedWorkflow(sg) {
  const slug = sg.id.replace(/[^a-zA-Z0-9_-]+/g, '_').slice(0, 32)
  tabStore.openEditorTab({
    title: `${slug}.sos`,
    source: sg.prompt,
    saved: '',
  })
  syncActiveTabToStage()
  setRunStatus(`Loaded workflow: ${sg.title}`)
}

async function saveActiveFile() {
  const tab = tabStore.active()
  if (!tab || tab.kind !== 'editor') return
  const source = editor.getValue()
  tabStore.updateSource(tab.id, source)

  let path = tab.path
  if (!path) {
    path = window.prompt('Save as workspace-relative file path:', tab.title.endsWith('.sos') ? tab.title : 'workflow.sos')
    if (!path) return
  }
  const res = await api('/api/project', { action: 'write', path, source, revision: tab.revision || '' })
  tabStore.markSaved(tab.id, { path, revision: res.revision, source })
  syncActiveTabToStage()
  await refreshWorkspace()
  setRunStatus(`Saved ${path}`)
}

async function formatActive() {
  const tab = ensureEditorTabActive()
  const res = await api('/api/format', { source: editor.getValue() })
  if (typeof res.source === 'string') {
    editor.setValue(res.source)
    tabStore.updateSource(tab.id, res.source)
    renderTabs()
    setRunStatus('Formatted')
  }
}

async function runPreflight() {
  const source = getActiveSource()
  setRunStatus('Running Pre-Flight Dry-Run…')
  state.bottomOpen = true
  state.bottomPanel = 'preflight'
  updateLayoutVisibility()
  try {
    const res = await api('/api/preflight', { source })
    state.lastPreflight = res
    const rep = res.preflight || {}
    const total = (rep.filesCreated?.length || 0) + (rep.filesOverwritten?.length || 0) + (rep.violations?.length || 0)
    const b = $('badge-preflight')
    b.hidden = false
    b.textContent = String(total)
    b.classList.toggle('has-errors', (rep.violations?.length || 0) > 0)
    renderBottom()
    setRunStatus((rep.violations?.length || 0) > 0 ? 'Pre-Flight blocked by sandbox' : 'Pre-Flight ready')
  } catch (e) {
    state.lastPreflight = { error: e.message }
    renderBottom()
    setRunStatus(`Pre-Flight error: ${e.message}`)
  }
}

let streamPollTimer = null
async function runActive() {
  if (state.running) return
  const source = getActiveSource()
  state.running = true
  $('btn-run').hidden = true
  $('btn-stop').hidden = false
  state.bottomOpen = true
  state.bottomPanel = 'output'
  updateLayoutVisibility()
  setRunStatus('Running…')

  clearInterval(streamPollTimer)
  streamPollTimer = setInterval(async () => {
    try {
      const sRes = await api('/api/streams?since=0', undefined, 'GET')
      state.streams = sRes.streams || []
      if (state.bottomPanel === 'streams') renderBottom()
    } catch {}
  }, 500)

  try {
    const res = await api('/api/run', {
      source,
      commandPath: state.selectedCommandPath,
      args: state.commandArgs,
      snapshot: Boolean(state.sandbox?.autoSnapshot),
    })
    state.lastRun = res
    state.streams = res.streams || []
    if (res.diagnostics?.length) state.diagnostics = res.diagnostics
    renderBottom()
    setRunStatus(res.ok ? `Finished in ${res.durationMs || 0} ms` : 'Run failed')
    await Promise.all([refreshWorkspace(), refreshSafety(), refreshCatalog()])
  } catch (e) {
    state.lastRun = { ok: false, error: { kind: e.kind || 'runtime', message: e.message } }
    renderBottom()
    setRunStatus(`Run error: ${e.message}`)
  } finally {
    clearInterval(streamPollTimer)
    state.running = false
    $('btn-run').hidden = false
    $('btn-stop').hidden = true
  }
}

async function stopActiveRun() {
  try {
    await api('/api/cancel', {})
    setRunStatus('Stopping run…')
  } catch {}
}

async function analyzeActive() {
  if (state.analyzing) return
  state.analyzing = true
  state.rightOpen = true
  state.auxTab = 'intent'
  updateLayoutVisibility()
  renderAux()
  setRunStatus('Analyzing Intent Graph…')
  try {
    const res = await api('/api/analyze', {
      source: getActiveSource(),
      commandPath: state.selectedCommandPath,
      args: state.commandArgs,
    })
    state.analysis = res
    languageServices.refreshCodeLenses?.()
    setRunStatus('Intent Graph ready')
  } catch (e) {
    setRunStatus(`Analyze: ${e.message}`)
  } finally {
    state.analyzing = false
    renderAux()
  }
}

async function buildPlan() {
  state.rightOpen = true
  state.auxTab = 'plan'
  updateLayoutVisibility()
  try {
    const res = await api('/api/plan', { source: getActiveSource() })
    state.plan = res
    renderAux()
    setRunStatus('Plan updated (0.0s)')
  } catch (e) {
    setRunStatus(`Plan error: ${e.message}`)
  }
}

async function applyPlanAnswers(answers) {
  const tab = ensureEditorTabActive()
  const res = await api('/api/plan/apply', { source: editor.getValue(), answers })
  if (typeof res.source === 'string') {
    editor.setValue(res.source)
    tabStore.updateSource(tab.id, res.source)
    renderTabs()
  }
  state.plan = res
  renderAux()
  setRunStatus('Applied plan answers')
}

async function splitBookScript() {
  const res = await api('/api/plan/split', { source: getActiveSource() })
  await refreshWorkspace()
  setRunStatus(`Split into ${(res.files || []).length} modular file(s)`)
}

async function sendChatRefine(instruction) {
  state.chatBusy = true
  state.chatMessages.push({ role: 'user', text: instruction })
  renderAux()
  try {
    const res = await api('/api/refine', { source: getActiveSource(), instruction })
    if (!res.ok) {
      state.chatMessages.push({ role: 'assistant', text: res.error || 'Could not refine script.' })
    } else {
      state.chatMessages.push({
        role: 'assistant',
        text: (res.changes && res.changes.length) ? res.changes.join(' · ') : 'Proposed local refinement:',
        diff: res.diff || '',
        refined: res.refined || '',
      })
    }
  } catch (e) {
    state.chatMessages.push({ role: 'assistant', text: `Refine error: ${e.message}` })
  } finally {
    state.chatBusy = false
    renderAux()
  }
}

function applyRefined(nextSource, andRun) {
  const tab = ensureEditorTabActive()
  editor.setValue(nextSource)
  tabStore.updateSource(tab.id, nextSource)
  renderTabs()
  scheduleCheck()
  if (andRun) runActive()
}

// ---- Secondary Data Loaders ----
async function refreshCatalog() {
  try {
    const res = await api('/api/catalog', undefined, 'GET')
    state.catalogTables = res.tables || []
    if (state.leftView === 'catalog') renderSidebar()
  } catch {}
}

async function inspectCatalogTable(name) {
  const res = await api(`/api/catalog?table=${encodeURIComponent(name)}`, undefined, 'GET')
  if (!res.ok) return setRunStatus(res.error || 'Catalog read failed')
  const rows = res.rows || []
  const cols = rows.length ? Object.keys(rows[0]) : []
  tabStore.openPreviewTab({
    path: `catalog:${name}`,
    title: `table:${name}`,
    preview: { path: `catalog:${name}`, format: 'catalog', kind: 'table', columns: cols, rows, totalRows: res.rowCount || rows.length },
  })
  syncActiveTabToStage()
}

async function dropCatalogTable(name) {
  await api('/api/catalog', { action: 'drop', table: name })
  await refreshCatalog()
  setRunStatus(`Dropped table ${name}`)
}

async function refreshDAG() {
  try {
    const res = await api('/api/dag', undefined, 'GET')
    state.dag = { nodes: res.nodes || [], edges: res.edges || [] }
    if (state.leftView === 'dag') renderSidebar()
  } catch {}
}

async function refreshRecipes() {
  try {
    const [cRes, vRes] = await Promise.all([
      api('/api/connectors', undefined, 'GET').catch(() => ({ connectors: [] })),
      api('/api/lsp', { method: 'sos/vocabulary', source: getActiveSource() }).catch(() => ({})),
    ])
    state.connectors = cRes.connectors || []
    if (vRes.result) state.vocabulary = normalizeCatalog(vRes.result)
    if (state.leftView === 'recipes') renderSidebar()
  } catch {}
}

async function installConnector({ name, spec }) {
  if (!name || !spec) return setRunStatus('Provide connector name and OpenAPI spec')
  const res = await api('/api/connectors', { name, spec })
  if (!res.ok) return setRunStatus(res.error || 'Connector install failed')
  state.connectors = res.connectors || []
  renderSidebar()
  await refreshWorkspace()
  setRunStatus(`Installed connector ${res.name} (${res.actionCount} actions)`)
}

async function scaffoldRecipe({ packageName, actionName }) {
  if (!packageName || !actionName) return setRunStatus('Provide package and action name')
  const res = await api('/api/recipes/scaffold', { package: packageName, action: actionName })
  if (!res.ok) return setRunStatus(res.error || 'Scaffold failed')
  await refreshWorkspace()
  if (res.path) await openProjectFile(res.path)
  setRunStatus(`Created recipe ${res.path}`)
}

async function refreshSafety() {
  try {
    const [sbRes, snRes, dRes] = await Promise.all([
      api('/api/sandbox', undefined, 'GET').catch(() => ({})),
      api('/api/snapshots', undefined, 'GET').catch(() => ({ snapshots: [] })),
      api('/api/daemon', undefined, 'GET').catch(() => ({ jobs: [], history: [], alerts: [] })),
    ])
    if (sbRes.sandbox) state.sandbox = sbRes.sandbox
    state.snapshots = snRes.snapshots || []
    state.daemon = dRes
    updateSafetyUI()
    if (state.leftView === 'safety') renderSidebar()
  } catch {}
}

async function updateSandbox(policy) {
  const res = await api('/api/sandbox', policy)
  if (res.sandbox) state.sandbox = res.sandbox
  updateSafetyUI()
  renderSidebar()
  setRunStatus('Updated workspace sandbox policy')
}

async function rollbackSnapshot(id) {
  const res = await api('/api/rollback', { snapshotId: id })
  if (!res.ok) return setRunStatus(res.error || 'Rollback failed')
  await Promise.all([refreshSafety(), refreshWorkspace()])
  setRunStatus(`Rolled back workspace to ${id}`)
}

async function tickDaemon() {
  const res = await api('/api/daemon', { action: 'tick' })
  state.daemon = res
  renderSidebar()
  setRunStatus(`Daemon tick ran ${(res.ran || []).length} job(s)`)
}

// ---- Render Dispatchers ----
function renderSidebar() {
  renderSidebarView({
    view: state.leftView,
    titleEl: $('sidebar-title'),
    actionsEl: $('sidebar-actions'),
    contentEl: $('sidebar-content'),
    state,
    actions: {
      newProjectFile: async () => {
        const path = window.prompt('New workspace-relative .sos file path:', 'workflow.sos')
        if (!path) return
        await api('/api/project', { action: 'write', path, source: '# New SysOneScript workflow\n', revision: '' })
        await refreshWorkspace()
        await openProjectFile(path)
      },
      refreshWorkspace,
      openFile: openProjectFile,
      openPreview: openPreviewTab,
      openSuggestedWorkflow,
      refreshCatalog,
      inspectCatalogTable,
      dropCatalogTable,
      refreshDAG,
      refreshRecipes,
      installConnector,
      scaffoldRecipe,
      refreshSafety,
      updateSandbox,
      rollbackSnapshot,
      tickDaemon,
    },
  })
}

function renderBottom() {
  renderBottomPanel({
    panel: state.bottomPanel,
    host: $('bottom-content'),
    state,
    actions: {
      jumpToLine: (line, col = 1) => {
        ensureEditorTabActive()
        editor.revealLineInCenter(line)
        editor.setPosition({ lineNumber: line, column: col })
        editor.focus()
      },
      applyQuickFix,
      runActive,
      stopStream: async (id) => {
        await api('/api/streams/stop', { id, runId: state.lastRun?.runId || 0 })
      },
    },
  })
}

function renderAux() {
  renderAuxPanel({
    tab: state.auxTab,
    host: $('aux-content'),
    state,
    actions: {
      sendChatRefine,
      applyRefined,
      buildPlan,
      applyPlanAnswers,
      splitBookScript,
      analyzeActive,
    },
  })
}

// ---- Command Palette ----
const palette = createCommandPalette({
  backdrop: $('palette-backdrop'),
  input: $('palette-input'),
  listEl: $('palette-list'),
  getItems: () => {
    const cmds = [
      { id: 'run', category: 'Workflow', label: 'Run Active Script', shortcut: 'Ctrl+Enter', run: runActive },
      { id: 'preflight', category: 'Safety', label: 'Pre-Flight Dry-Run Diff', shortcut: 'Ctrl+Shift+Enter', run: runPreflight },
      { id: 'save', category: 'File', label: 'Save Active Script', shortcut: 'Ctrl+S', run: saveActiveFile },
      { id: 'format', category: 'Editor', label: 'Format SysOneScript', shortcut: 'Shift+Alt+F', run: formatActive },
      { id: 'analyze', category: 'Assistant', label: 'Analyze English & Intent Graph', run: analyzeActive },
      { id: 'plan', category: 'Assistant', label: 'Build Who/What/Where/How Plan', run: buildPlan },
      { id: 'theme', category: 'Preferences', label: `Switch to ${state.theme === 'dark' ? 'Light+' : 'Dark+'} Theme`, run: () => applyTheme(state.theme === 'dark' ? 'light' : 'dark') },
      { id: 'folder', category: 'Workspace', label: 'Open Workspace Folder…', run: openFolderPicker },
      { id: 'view:explorer', category: 'View', label: 'Show Explorer & Discovered Data', run: () => selectSidebarView('explorer') },
      { id: 'view:catalog', category: 'View', label: 'Show Data Catalog Tables', run: () => selectSidebarView('catalog') },
      { id: 'view:dag', category: 'View', label: 'Show Pipeline DAG', run: () => selectSidebarView('dag') },
      { id: 'view:recipes', category: 'View', label: 'Show Connectors, Recipes & Vocabulary', run: () => selectSidebarView('recipes') },
      { id: 'view:safety', category: 'View', label: 'Show Safety, Sandbox & Snapshots', run: () => selectSidebarView('safety') },
    ]
    const fileItems = (state.projectFiles || [])
      .filter((f) => !f.directory)
      .map((f) => ({
        id: `file:${f.path}`,
        category: isPreviewableDataPath(f.path) ? 'Preview' : 'Open File',
        label: f.path,
        run: () => isPreviewableDataPath(f.path) ? openPreviewTab(f.path) : openProjectFile(f.path),
      }))
    const sugItems = (state.discovery?.suggestions || []).map((sg) => ({
      id: `sug:${sg.id}`,
      category: 'Suggested Workflow',
      label: sg.title,
      run: () => openSuggestedWorkflow(sg),
    }))
    return [...cmds, ...sugItems, ...fileItems]
  },
})

function selectSidebarView(view) {
  if (state.leftView === view && state.leftOpen) {
    state.leftOpen = false
  } else {
    state.leftView = view
    state.leftOpen = true
  }
  document.querySelectorAll('.activity-item[data-view]').forEach((el) => {
    el.classList.toggle('active', state.leftOpen && el.dataset.view === state.leftView)
  })
  updateLayoutVisibility()
  renderSidebar()
  if (view === 'catalog') refreshCatalog()
  else if (view === 'dag') refreshDAG()
  else if (view === 'recipes') refreshRecipes()
  else if (view === 'safety') refreshSafety()
}

// ---- Folder & Settings Dialogs ----
async function openFolderPicker() {
  const dlg = $('folder-dialog')
  let current = state.session?.dir || ''
  let parent = current
  async function browse(path) {
    $('folder-status').textContent = 'Loading…'
    const r = await api('/api/project', { action: 'browseFolders', path })
    current = r.path
    parent = r.parent
    $('folder-location').textContent = current
    $('folder-up').disabled = parent === current
    const list = $('folder-list')
    list.replaceChildren()
    for (const f of r.folders || []) {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.textContent = `▸ ${f.name}`
      btn.onclick = () => browse(f.path)
      list.append(btn)
    }
    $('folder-status').textContent = r.folders?.length ? '' : 'No subfolders.'
  }
  $('folder-up').onclick = () => browse(parent)
  $('folder-close').onclick = () => dlg.close()
  $('folder-cancel').onclick = () => dlg.close()
  $('folder-select').onclick = async () => {
    const r = await api('/api/project', { action: 'openProject', path: current })
    dlg.close()
    await loadWorkspaceSession(r.root)
  }
  dlg.showModal()
  browse(current).catch((e) => { $('folder-status').textContent = e.message })
}

async function openSettingsDialog() {
  const dlg = $('settings-dialog')
  $('settings-status').textContent = ''
  $('build-status').textContent = ''
  $('settings-close').onclick = () => dlg.close()
  const loadEnv = async () => {
    const r = await api('/api/project', { action: 'environment' })
    const list = $('environment-list')
    list.replaceChildren()
    for (const v of r.variables || []) {
      const row = document.createElement('div')
      row.className = 'muted-note'
      row.textContent = `${v.name} · ${v.configured ? 'configured' : 'not set'} (${v.origin})`
      list.append(row)
    }
  }
  $('environment-form').onsubmit = async (e) => {
    e.preventDefault()
    try {
      await api('/api/project', { action: 'setEnvironment', name: $('environment-name').value, value: $('environment-value').value })
      $('environment-value').value = ''
      $('settings-status').textContent = 'Saved.'
      await loadEnv()
    } catch (err) {
      $('settings-status').textContent = err.message
    }
  }
  $('btn-build-native').onclick = async () => {
    const tab = tabStore.active()
    if (!tab || tab.kind !== 'editor' || !tab.path?.endsWith('.sos')) {
      $('build-status').textContent = 'Open and save a .sos file first.'
      return
    }
    try {
      $('build-status').textContent = 'Building native CLI…'
      const r = await api('/api/build', { path: tab.path, output: $('build-output-name').value.trim() || 'app' })
      $('build-status').textContent = `Built ${r.output || 'executable'}`
      await refreshWorkspace()
    } catch (err) {
      $('build-status').textContent = err.message
    }
  }
  dlg.showModal()
  loadEnv().catch((e) => { $('settings-status').textContent = e.message })
}

// ---- Resizable Splitters ----
function installResizer(handle, onMove) {
  handle.addEventListener('pointerdown', (e) => {
    e.preventDefault()
    handle.classList.add('dragging')
    const move = (ev) => { onMove(ev); editor.layout() }
    const up = () => {
      handle.classList.remove('dragging')
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  })
}

installResizer($('resizer-left'), (e) => {
  const w = Math.max(180, Math.min(520, e.clientX - 48))
  $('left-sidebar').style.width = `${w}px`
})
installResizer($('resizer-right'), (e) => {
  const w = Math.max(240, Math.min(580, window.innerWidth - e.clientX))
  $('right-sidebar').style.width = `${w}px`
})
installResizer($('resizer-bottom'), (e) => {
  const h = Math.max(110, Math.min(window.innerHeight * 0.65, window.innerHeight - 24 - e.clientY))
  $('bottom-panel').style.height = `${h}px`
})

// ---- Wire Controls & Keyboard Shortcuts ----
editor.onDidChangeModelContent(() => {
  if (suppressEditorChange) return
  const tab = tabStore.active()
  if (tab?.kind === 'editor') {
    tabStore.updateSource(tab.id, editor.getValue())
    renderTabs()
    scheduleCheck()
  }
})

editor.onDidChangeCursorPosition((e) => {
  $('status-cursor').textContent = `Ln ${e.position.lineNumber}, Col ${e.position.column}`
})

document.querySelectorAll('.activity-item[data-view]').forEach((btn) => {
  btn.onclick = () => selectSidebarView(btn.dataset.view)
})

document.querySelectorAll('.panel-tab[data-panel]').forEach((btn) => {
  btn.onclick = () => {
    state.bottomPanel = btn.dataset.panel
    state.bottomOpen = true
    document.querySelectorAll('.panel-tab').forEach((b) => b.classList.toggle('active', b === btn))
    updateLayoutVisibility()
    renderBottom()
  }
})

document.querySelectorAll('.aux-tab[data-aux]').forEach((btn) => {
  btn.onclick = () => {
    state.auxTab = btn.dataset.aux
    state.rightOpen = true
    document.querySelectorAll('.aux-tab').forEach((b) => b.classList.toggle('active', b === btn))
    updateLayoutVisibility()
    renderAux()
  }
})

$('btn-workspace').onclick = openFolderPicker
$('status-folder').onclick = openFolderPicker
$('btn-env-settings').onclick = openSettingsDialog
$('btn-palette').onclick = () => palette.open()
$('btn-safety-pill').onclick = () => selectSidebarView('safety')
$('status-safety').onclick = () => selectSidebarView('safety')
$('status-problems').onclick = () => {
  state.bottomOpen = true
  state.bottomPanel = 'problems'
  document.querySelectorAll('.panel-tab').forEach((b) => b.classList.toggle('active', b.dataset.panel === 'problems'))
  updateLayoutVisibility()
  renderBottom()
}
$('btn-preflight').onclick = runPreflight
$('btn-run').onclick = runActive
$('btn-stop').onclick = stopActiveRun
$('btn-format').onclick = formatActive
$('btn-analyze').onclick = analyzeActive
$('btn-save').onclick = saveActiveFile
$('btn-new-file').onclick = () => {
  tabStore.openEditorTab({ source: '' })
  syncActiveTabToStage()
  editor.focus()
}
$('btn-clear-output').onclick = () => { state.lastRun = null; renderBottom() }
$('btn-close-bottom').onclick = () => { state.bottomOpen = false; updateLayoutVisibility() }
$('toggle-left').onclick = () => { state.leftOpen = !state.leftOpen; updateLayoutVisibility() }
$('toggle-bottom').onclick = () => { state.bottomOpen = !state.bottomOpen; updateLayoutVisibility() }
$('toggle-right').onclick = () => { state.rightOpen = !state.rightOpen; updateLayoutVisibility() }
$('btn-theme').onclick = () => applyTheme(state.theme === 'dark' ? 'light' : 'dark')

$('example-picker').onchange = async (e) => {
  const name = e.target.value
  if (!name) return
  e.target.value = ''
  const r = await api('/api/open', { name })
  tabStore.openEditorTab({ id: `example:${name}`, title: `${name}.sos`, source: r.source, saved: r.source, isExample: true })
  syncActiveTabToStage()
}

window.addEventListener('keydown', (e) => {
  const mod = e.ctrlKey || e.metaKey
  if (mod && e.shiftKey && e.key.toLowerCase() === 'p') { e.preventDefault(); palette.open(); return }
  if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'b') { e.preventDefault(); state.leftOpen = !state.leftOpen; updateLayoutVisibility(); return }
  if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'j') { e.preventDefault(); state.bottomOpen = !state.bottomOpen; updateLayoutVisibility(); return }
  if (mod && e.altKey && e.key.toLowerCase() === 'b') { e.preventDefault(); state.rightOpen = !state.rightOpen; updateLayoutVisibility(); return }
  if (mod && !e.shiftKey && e.key.toLowerCase() === 's') { e.preventDefault(); saveActiveFile(); return }
  if (mod && e.shiftKey && e.key === 'Enter') { e.preventDefault(); runPreflight(); return }
  if (mod && !e.shiftKey && e.key === 'Enter') { e.preventDefault(); runActive(); return }
  if (e.shiftKey && e.altKey && e.key.toLowerCase() === 'f') { e.preventDefault(); formatActive(); return }
})

// ---- Boot ----
async function loadWorkspaceSession(dirOverride) {
  const session = await api('/api/session', undefined, 'GET')
  state.session = session
  const dir = dirOverride || session.dir || ''
  const folderName = dir.split(/[\\/]/).filter(Boolean).pop() || 'Workspace'
  $('workspace-label').textContent = folderName
  $('status-folder').textContent = folderName

  const lm = session.localModel || {}
  $('status-neural').textContent = lm.installed ? `Pass-2 Local: ${lm.name}` : 'Pass-1 Local (0.0s)'

  const exRes = await api('/api/examples', undefined, 'GET').catch(() => ({ examples: [] }))
  state.examples = exRes.examples || []
  const picker = $('example-picker')
  picker.replaceChildren(Object.assign(document.createElement('option'), { value: '', textContent: 'Examples…' }))
  for (const ex of state.examples) {
    picker.append(Object.assign(document.createElement('option'), { value: ex.name, textContent: ex.title || ex.name }))
  }

  await Promise.all([refreshWorkspace(), refreshSafety(), refreshCatalog()])

  if (!tabStore.list().length) {
    const firstSos = (state.projectFiles || []).find((f) => !f.directory && f.path.endsWith('.sos'))
    if (firstSos) {
      await openProjectFile(firstSos.path)
    } else if (state.discovery?.suggestions?.length) {
      openSuggestedWorkflow(state.discovery.suggestions[0])
    } else if (state.examples.length) {
      const r = await api('/api/open', { name: state.examples[0].name })
      tabStore.openEditorTab({ id: `example:${state.examples[0].name}`, title: `${state.examples[0].name}.sos`, source: r.source, saved: r.source, isExample: true })
      syncActiveTabToStage()
    } else {
      tabStore.openEditorTab({ title: 'welcome.sos', source: '# Write plain English or canonical SysOneScript here\nshow "Hello from SysOneScript Studio"\n' })
      syncActiveTabToStage()
    }
  }
  renderBottom()
  renderAux()
  updateLayoutVisibility()
}

loadWorkspaceSession().catch((e) => setRunStatus(`Init error: ${e.message}`))
