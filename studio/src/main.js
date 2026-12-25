import { installProjects } from './projects.js'
import { usageLine } from './usage.js'
import { commandLeaves, effectiveInputs, findByPath } from './commands.js'
import { normalizeCatalog, searchEntries, searchLibraries, enabledView, libraryView, libraryEnabled, importPreview, entrySignature, needsJev, diagnosticsFor } from './vocabulary.js'
import { installLanguageServices, diagnosticColumn } from './lsp.js'
import { actionFailureContracts, failureOutput } from './failures.js'
import { streamCanStop, streamElapsed, streamSubtitle, streamSummary } from './streams.js'
import { normalizeIntentPayload, intentGraphSteps, intentGraphEntities, intentNodeRelations, intentNodeMatches, intentPlannerBadge, intentStatusBadge, summarizePlanBrief } from './intent_graph.js'
import * as monaco from 'monaco-editor'
import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import { registerSOSLanguage } from './sos.js'
import './style.css'

// Monaco bundled locally (no CDN): vite compiles the worker to a same-origin asset.
self.MonacoEnvironment = { getWorker: () => new editorWorker() }

// Token arrives either injected into the document (desktop shell) or via the
// one-time localhost URL the browser shell prints (and we strip from history).
const TOKEN = window.__SOS_STUDIO_TOKEN__ || new URLSearchParams(location.search).get('token')
if (!TOKEN) {
  document.body.innerHTML =
    '<pre style="padding:2em;color:#e2788a;font-family:monospace">missing session token — start SysOneScript Studio via the sos-studio command or the desktop app</pre>'
  throw new Error('missing session token')
}
if (location.search) history.replaceState(null, '', location.pathname)

const $ = (id) => document.getElementById(id)
const state = { session: null, running: false, diagnostics: [], actions: [], analyzing: false, analysisAbort: null, analysis: null }

let activeProjectPath = ''
let projects

async function api(path, body, method = 'POST', signal) {
  if (body && typeof body.source === 'string' && activeProjectPath.endsWith('.sos')) body = {...body, path: activeProjectPath}
  const res = await fetch(path, {
    method: body !== undefined || method === 'POST' ? 'POST' : 'GET',
    headers: { 'X-Studio-Token': TOKEN, 'Content-Type': 'application/json' },
    body: body !== undefined ? JSON.stringify(body) : undefined,
    signal
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    const msg = (data.error && data.error.message) || res.statusText
    const err = new Error(msg)
    err.status = res.status
    err.kind = data.error && data.error.kind
    err.analysis = data.analysis
    throw err
  }
  return data
}


registerSOSLanguage(monaco)
const languageServices = installLanguageServices(monaco, api, () => ({}), () => state.analysis?.result?.analysis)
monaco.editor.defineTheme('sos-dark', {
  base: 'vs-dark',
  inherit: true,
  semanticHighlighting: true,
  rules: [
    { token: 'keyword', foreground: 'e0a458' },
    { token: 'macro', foreground: 'b99ce8' },
    { token: 'enumMember', foreground: '82c7b6' },
    { token: 'connector', foreground: 'b08d5f' },
    { token: 'judgment', foreground: 'd98f4a', fontStyle: 'bold' },
    { token: 'type', foreground: '7fb3d0' },
    { token: 'literal', foreground: 'c792c7' },
    { token: 'string', foreground: '9dc197' },
    { token: 'number', foreground: 'c792c7' },
    { token: 'variable', foreground: 'd6dae1' },
    { token: 'parameter', foreground: 'e8c78e' },
    { token: 'function', foreground: '82c7b6' },
    { token: 'namespace', foreground: 'a9a2db' },
    { token: 'operator', foreground: 'e0a458' },
    { token: 'comment', foreground: '78828c', fontStyle: 'italic' }
  ],
  colors: {
    'editor.background': '#14161a',
    'editor.foreground': '#d6dae1',
    'editor.lineHighlightBackground': '#1a1d22',
    'editorLineNumber.foreground': '#5a6068',
    'editorLineNumber.activeForeground': '#e0a458',
    'editorCursor.foreground': '#e0a458',
    'editor.selectionBackground': '#3d3423',
    'editorIndentGuide.background1': '#23262c',
    'editorWidget.background': '#1a1d22',
    'editorWidget.border': '#23262c',
    'editorHoverWidget.background': '#1a1d22',
    'editorSuggestWidget.selectedBackground': '#2a2318',
    'focusBorder': '#e0a458'
  }
})

const editor = monaco.editor.create($('editor-host'), {
  value: '',
  language: 'sos',
  theme: 'sos-dark',
  fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
  fontSize: 13,
  lineHeight: 19,
  minimap: { enabled: false },
  wordWrap: 'on',
  automaticLayout: true,
  tabSize: 2,
  scrollBeyondLastLine: false,
  padding: { top: 8 },
  renderWhitespace: 'selection',
  fixedOverflowWidgets: true,
  'semanticHighlighting.enabled': true,
  inlayHints: { enabled: 'on', fontSize: 11, padding: true },
  quickSuggestions: { other: true, comments: false, strings: false }
})

editor.onDidChangeCursorPosition((e) => {
  $('cursor-pos').textContent = `Ln ${e.position.lineNumber}, Col ${e.position.column}`
})

function setMarkers(diagnostics) {
  state.diagnostics = diagnostics || []
  monaco.editor.setModelMarkers(editor.getModel(), 'sos', state.diagnostics.filter(d => d.severity !== 'information').map((d) => {
    const line=editor.getValue().split("\n")[Math.max(0,d.line-1)] || ""
    const column=diagnosticColumn(line,d.column)
    return ({
    startLineNumber: Math.max(1, d.line),
    startColumn: column,
    endLineNumber: Math.max(1, d.line),
    endColumn: column + 1,
    message: d.message,
    severity: d.severity === 'information' ? monaco.MarkerSeverity.Info : monaco.MarkerSeverity.Error
  })}))
  const n = state.diagnostics.filter(d => d.severity !== 'information').length
  const pending = state.diagnostics.length - n
  const badge = $('diag-count')
  badge.textContent = n ? String(n) : ''
  badge.className = 'count' + (n ? '' : ' is-clear')
  $('check-state').textContent = n ? `${n} issue${n === 1 ? '' : 's'}` : pending ? `${pending} awaiting interpretation` : 'no issues'
  renderDiagnostics()
}

function renderDiagnostics() {
  const ul = $('diagnostics')
  ul.innerHTML = ''
  const fixes = state.quickFixes || []
  if (fixes.length) {
    const bar = document.createElement('li')
    bar.className = 'quick-fixes'
    bar.style.display = 'flex'
    bar.style.flexWrap = 'wrap'
    bar.style.gap = '6px'
    bar.style.alignItems = 'center'
    const lbl = document.createElement('span')
    lbl.className = 'loc'
    lbl.textContent = 'Quick fix'
    bar.appendChild(lbl)
    for (const fx of fixes) {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'btn-secondary'
      btn.style.fontSize = '12px'
      btn.style.padding = '2px 8px'
      btn.textContent = fx.label
      btn.title = fx.message || fx.label
      btn.addEventListener('click', (ev) => {
        ev.stopPropagation()
        const cur = editor.getValue()
        if (fx.find && fx.replace && cur.includes(fx.find)) {
          editor.setValue(cur.replace(fx.find, fx.replace))
        } else if (fx.replace) {
          editor.setValue(cur ? `${cur.trimEnd()} ${fx.replace}` : `Read ${fx.replace}`)
        }
        editor.focus()
        scheduleCheck()
      })
      bar.appendChild(btn)
    }
    ul.appendChild(bar)
  }
  if (!state.diagnostics.length) {
    if (!fixes.length) {
      const li = document.createElement('li')
      li.className = 'none'
      li.textContent = 'No diagnostics.'
      ul.appendChild(li)
    }
    return
  }
  for (const d of state.diagnostics) {
    const li = document.createElement('li')
    li.innerHTML = `<span class="loc">${d.line}:${d.column}</span><span class="msg"></span>`
    li.querySelector('.msg').textContent = d.message
    li.addEventListener('click', () => {
      editor.setPosition({ lineNumber: d.line, column: d.column })
      editor.focus()
      editor.revealPositionInCenter({ lineNumber: d.line, column: d.column })
    })
    ul.appendChild(li)
  }
}

let checkTimer = null
let diagnosticEpoch = 0
editor.onDidChangeModelContent(() => { scheduleCheck(); invalidateAnalysis(); scheduleVocabulary(); scheduleIntentGraph() })
function scheduleCheck() {
  clearTimeout(checkTimer)
  checkTimer = setTimeout(async () => {
    if (projects && !projects.hasDocument()) return
    if (state.running || (activeProjectPath && !activeProjectPath.endsWith('.sos'))) return
    try {
      const version = editor.getModel().getVersionId()
      const epoch = diagnosticEpoch
      const r = await api('/api/check', { source: editor.getValue() })
      if (version === editor.getModel().getVersionId() && epoch === diagnosticEpoch) {
        state.quickFixes = r.quickFixes || []
        setMarkers(r.diagnostics)
        state.actions = r.actions || []
        renderCommands(r.commands || null)
        if (vocab.data) renderVocabulary()
      }
    } catch { /* transient */ }
  }, 350)
}

async function refreshCommands() {
  const model = editor.getModel()
  const version = model.getVersionId()
  const result = await api('/api/check', { source: model.getValue() })
  if (version !== model.getVersionId()) throw new Error('Source changed; try again')
  state.actions = result.actions || []
  renderCommands(result.commands || null)
}

function setRunning(running, label) {
  state.running = running
  $('run').disabled = running || Boolean(activeProjectPath && !activeProjectPath.endsWith('.sos'))
  $('stop').disabled = !running
  const el = $('run-state')
  el.className = running ? 'is-running' : label || ''
  el.textContent = label || (running ? 'running…' : 'idle')
}

function showOutput(text, error) {
  $('output').textContent = [error ? `Error: ${error}` : '', text || (error ? '' : '(no output)')].filter(Boolean).join('\n\n')
}

function renderTraces(traces, usage) {
  const host = $('trace'); host.innerHTML = ''
  if (usage) {
    const summary = document.createElement('p'); summary.className = 'interp-usage'
    summary.textContent = usageLine(usage); host.appendChild(summary)
  }
  if (!traces?.length) { host.appendChild(document.createTextNode('No judgment traces.')); return }
  for (const t of traces) {
    const entry = document.createElement('article'); entry.className = 'trace-entry'
    const jump = document.createElement('button'); jump.className='trace-jump'; jump.textContent=`Line ${t.line}`
    jump.addEventListener('click',()=>{editor.revealLineInCenter(t.line);editor.setPosition({lineNumber:t.line,column:1});editor.focus()})
    const meta=document.createElement('span');meta.className='trace-meta';meta.textContent=`${t.model} · ${t.milliseconds} ms · ${t.inputTokens} tokens${t.replay?' · replay':''}`
    const question=document.createElement('p');question.textContent=t.question
    const answer=document.createElement('pre');answer.textContent=JSON.stringify(t.answer,null,2)
    entry.append(jump,meta)
    if (t.decision) {
      const decision=document.createElement('p'); decision.textContent=`${t.decision.toUpperCase()} — ${t.reason}`
      const item=document.createElement('pre'); item.textContent=JSON.stringify(t.item,null,2)
      entry.append(decision,item)
    }
    entry.append(question,answer);host.appendChild(entry)
  }
}

const streamHistory = new Map()
const streamStopErrors = new Map()
function renderStreams(streams = [], events = []) {
  for (const event of events) {
    const history = streamHistory.get(event.id) || []
    history.push(event); streamHistory.set(event.id, history.slice(-50))
  }
  const host = $('streams')
  const expanded = new Set([...host.querySelectorAll('details[open][data-stream-id]')].map(item => item.dataset.streamId))
  host.innerHTML = ''
  const active = streams.filter(streamCanStop).length
  $('stream-count').textContent = active ? String(active) : ''
  $('stream-count').classList.toggle('is-clear', active === 0)
  if (!streams.length) {
    host.textContent = state.running ? 'Waiting for a stream to open…' : 'No streams were opened during this run.'
    return
  }
  for (const stream of streams) {
    const card = document.createElement('article'); card.className = `stream-card is-${stream.state}`
    const head = document.createElement('div'); head.className = 'stream-head'
    const name = document.createElement('strong'); name.textContent = stream.binding || stream.id
    const status = document.createElement('span'); status.className = 'stream-state'; status.textContent = stream.state
    head.append(name, status)
    const producer = document.createElement('p'); producer.className = 'stream-producer'; producer.textContent = streamSubtitle(stream)
    const metrics = document.createElement('p'); metrics.className = 'stream-metrics'; metrics.textContent = `${streamSummary(stream)} · ${streamElapsed(stream)}`
    card.append(head, producer, metrics)
    if (stream.failure?.message) {
      const failure = document.createElement('p'); failure.className = 'stream-failure'; failure.textContent = stream.failure.message; card.appendChild(failure)
    }
    const history = streamHistory.get(stream.id) || []
    if (history.length) {
      const details = document.createElement('details'); details.className = 'stream-history'; details.dataset.streamId = stream.id; details.open = expanded.has(stream.id)
      const summary = document.createElement('summary'); summary.textContent = `Lifecycle · ${history.length} events`
      const lines = document.createElement('pre'); lines.textContent = history.map(event => `${new Date(event.updatedAt).toISOString().slice(11,23)}  ${event.event}  ${event.itemsReceived || 0} received${event.reason ? ` · ${event.reason}` : ''}`).join('\n')
      details.append(summary, lines); card.appendChild(details)
    }
    if (streamCanStop(stream)) {
      const stop = document.createElement('button'); stop.className = 'btn stream-stop'; stop.type = 'button'; stop.textContent = 'Stop stream'
      stop.addEventListener('click', async () => {
        stop.disabled = true
        try { streamStopErrors.delete(stream.id); await api('/api/streams/stop', {id:stream.id, runId:streamRunId}); await refreshStreams() } catch (error) { streamStopErrors.set(stream.id, error.message); renderStreams(streams) }
      })
      card.appendChild(stop)
    }
    if (streamStopErrors.has(stream.id)) {
      const failure = document.createElement('p'); failure.className = 'stream-failure'; failure.textContent = streamStopErrors.get(stream.id); card.appendChild(failure)
    }
    host.appendChild(card)
  }
}

function showStreamHistoryLimit(truncated) {
  $('stream-history-limit')?.remove()
  if (!truncated) return
  const warning = document.createElement('p')
  warning.id = 'stream-history-limit'
  warning.className = 'stream-failure'
  warning.textContent = 'Lifecycle history reached its safety limit; current stream state remains accurate.'
  $('streams').appendChild(warning)
}

let streamPollActive = false, streamRunId = 0, streamCursor = 0, streamRenderEpoch = 0
async function refreshStreams() {
  if (streamPollActive) return
  streamPollActive = true
  const epoch = streamRenderEpoch
  try {
    const result = await api(`/api/streams?since=${streamCursor}`, undefined, 'GET')
    if (epoch !== streamRenderEpoch) return
    if (result.runId !== streamRunId) { streamRunId = result.runId; streamCursor = 0 }
    streamCursor = result.next || 0
    renderStreams(result.streams || [], result.events || [])
    showStreamHistoryLimit(result.eventsTruncated)
  } catch { /* run may be changing */ }
  finally { streamPollActive = false }
}

// ---- command selection ----

// Command scripts run one selected leaf: the picker is built from the
// declaration metadata the core returns with /api/check (never re-parsed in
// the browser), and input fields come from the declared inputs of that leaf
// plus its inherited options. Changing command or inputs invalidates any
// cached interpretation: it was resolved for a different selection.
const commandState = { tree: null, path: null, values: {} }



function renderCommands(tree) {
  const changedTree = JSON.stringify(tree) !== JSON.stringify(commandState.tree)
  if (!changedTree) return
  commandState.tree = tree
  const plain = $('plain-args'), bar = $('command-args')
  if (!tree) {
    bar.hidden = true
    plain.hidden = false
    commandState.path = null
    commandState.values = {}
    return
  }
  plain.hidden = true
  bar.hidden = false
  const leaves = commandLeaves(tree, [], [])
  const sel = $('command')
  sel.innerHTML = ''
  leaves.forEach((leaf, i) => {
    const o = document.createElement('option')
    o.value = String(i)
    o.textContent = leaf.path.join(' › ')
    sel.appendChild(o)
  })
  const previous = commandState.path
  const keep = previous && leaves.find((l) => l.path.join(' ') === previous)
  sel.value = keep ? String(leaves.indexOf(keep)) : '0'
  renderCommandInputs()
}

function renderCommandInputs() {
  const tree = commandState.tree
  const sel = $('command')
  const leaves = commandLeaves(tree, [], [])
  const leaf = leaves[Number(sel.value)] || leaves[0]
  if (!leaf) return
  const newPath = leaf.path.join(' ')
  if (newPath !== commandState.path) {
    commandState.path = newPath
    commandState.values = {}
    invalidateAnalysis()
  }
  $('command-desc').textContent = leaf.node.description || ''
  const host = $('command-inputs')
  host.innerHTML = ''
  // Ancestor commands for inherited inputs: every node above the leaf.
  const chain = []
  for (let i = 1; i < leaf.path.length; i++) chain.push(findByPath(tree, leaf.path.slice(0, i)))
  for (const input of effectiveInputs(leaf.node, chain)) {
    const field = document.createElement('span')
    field.className = 'cmd-field'
    const label = document.createElement('label')
    label.textContent = input.name
    if (input.required) { const req = document.createElement('span'); req.className = 'req'; req.textContent = ' *'; label.appendChild(req) }
    label.title = `${input.kind} as ${input.type}` + (input.description ? ` — ${input.description}` : '')
    field.appendChild(label)
    field.appendChild(commandInputControl(input))
    host.appendChild(field)
  }
  if (!host.childElementCount) {
    const none = document.createElement('span')
    none.className = 'cmd-desc'
    none.textContent = 'no declared inputs'
    host.appendChild(none)
  }
}


function commandInputControl(input) {
  const key = commandState.path + '/' + input.name
  const stored = () => commandState.values[key]
  let control
  if (input.choices?.length) {
    control = document.createElement('select')
    control.className = 'select'
    for (const choice of input.choices) {
      const o = document.createElement('option')
      o.value = choice
      o.textContent = choice
      control.appendChild(o)
    }
    if (!input.default) {
      const prompt = document.createElement('option')
      prompt.value = ''
      prompt.textContent = 'Choose…'
      control.prepend(prompt)
    }
    control.value = stored() ?? input.default ?? ''
    control.addEventListener('change', () => { commandState.values[key] = control.value; invalidateAnalysis() })
  } else if (input.kind === 'switch') {
    control = document.createElement('input')
    control.type = 'checkbox'
    control.checked = stored() ?? (input.default === 'true' || input.default === 'on')
    control.addEventListener('change', () => { commandState.values[key] = control.checked; invalidateAnalysis() })
  } else {
    control = document.createElement('input')
    control.className = 'input'
    control.spellcheck = false
    control.placeholder = input.default ?? ''
    control.value = stored() ?? ''
    control.addEventListener('input', () => { commandState.values[key] = control.value; invalidateAnalysis() })
  }
  control.setAttribute('aria-label', input.name)
  return control
}

// Selected command path (array of names) and declared input values. Empty
// value fields are omitted so defaults and required-input errors come from
// the core, not from a second opinion in the browser.
function commandSelection() {
  if (!commandState.tree || !commandState.path) return null
  const leaves = commandLeaves(commandState.tree, [], [])
  const leaf = leaves.find((l) => l.path.join(' ') === commandState.path)
  if (!leaf) return null
  const args = {}
  const chain = []
  for (let i = 1; i < leaf.path.length; i++) chain.push(findByPath(commandState.tree, leaf.path.slice(0, i)))
  for (const input of effectiveInputs(leaf.node, chain)) {
    const raw = commandState.values[commandState.path + '/' + input.name]
    if (input.kind === 'switch') { if (raw !== undefined) args[input.name] = Boolean(raw); continue }
    if (typeof raw === 'string' && raw.trim() === '') continue
    if (raw !== undefined) args[input.name] = raw
  }
  // Options.CommandPath carries child names only; the root is implicit.
  return { commandPath: leaf.path.slice(1), args }
}

$('arguments').addEventListener('input', invalidateAnalysis)

document.addEventListener('change', (e) => {
  if (e.target.id === 'command') { commandState.values = {}; renderCommandInputs() }
})

// ---- on-demand interpretation ----

// A stale analysis must never speak for a newer document: any edit aborts the
// in-flight request (the server may still finish and spend budget; its result
// is discarded) and marks what is on screen as stale.
function invalidateAnalysis() {
  if (state.analyzing && state.analysisAbort) state.analysisAbort.abort()
  if (state.analysis) {
    state.analysis = null
    languageServices.refreshCodeLenses()
    markInterpretationStale()
  }
}

function markInterpretationStale() {
  const host = $('interpretation')
  if (!host.childElementCount || host.classList.contains('is-stale')) return
  host.classList.add('is-stale')
  const note = document.createElement('p')
  note.className = 'interp-stale'
  note.textContent = 'source or command inputs changed — analyze again'
  host.prepend(note)
}

function setAnalyzing(analyzing) {
  state.analyzing = analyzing
  $('analyze').disabled = analyzing
  $('analyze').textContent = analyzing ? 'Analyzing…' : 'Analyze'
}

async function runAnalyze() {
  if (projects && !projects.hasDocument()) return
  if (state.analyzing) return
  try { await refreshCommands() } catch (e) { renderInterpretationError(e); return }
  if (state.analyzing) return
  document.querySelector('.tab[data-tab="interpretation"]')?.click()
  const model = editor.getModel()
  const version = model.getVersionId()
  const epoch = documentEpoch
  const abort = new AbortController()
  state.analysisAbort = abort
  setAnalyzing(true)
  const host = $('interpretation')
  host.classList.remove('is-stale')
  host.textContent = 'analyzing…'
  try {
    const originalSource = model.getValue()
    const selection = commandSelection()
    const r = await api('/api/analyze', {
      source: originalSource,
      commandPath: selection ? selection.commandPath : [],
      args: selection ? selection.args : {}
    }, 'POST', abort.signal)
    r.originalSource = originalSource
    if (abort.signal.aborted) return
    if (epoch !== documentEpoch || model !== editor.getModel() || model.getVersionId() !== version) { markInterpretationStale(); return }
    diagnosticEpoch++
    setMarkers(r.analysis?.diagnostics || [])
    state.analysis = { version, result: r }
    languageServices.refreshCodeLenses()
    renderInterpretation(r, version)
  } catch (e) {
    if (e.name === 'AbortError') return
    renderInterpretationError(e)
  } finally {
    if (state.analysisAbort === abort) state.analysisAbort = null
    setAnalyzing(false)
  }
}

function renderInterpretationError(e) {
  const host = $('interpretation')
  host.classList.remove('is-stale')
  host.innerHTML = ''
  const el = document.createElement('p')
  el.className = 'interp-error'
  el.textContent = e.kind ? `${e.kind}: ${e.message}` : (e.message || 'analysis failed')
  host.appendChild(el)
  if (e.analysis) {
    const u = document.createElement('p')
    u.className = 'interp-usage'
    u.textContent = usageLine(e.analysis.usage)
    host.appendChild(u)
    for (const d of e.analysis.diagnostics || []) host.appendChild(interpDiagnostic(d))
    if (e.analysis.intent_graph) updateIntentGraphFromPayload({ intentGraph: e.analysis.intent_graph })
  }
}

function renderInterpretation(result, version) {
  const host = $('interpretation')
  host.classList.remove('is-stale')
  host.innerHTML = ''
  const a = result.analysis || {}
  if (result.intentGraph || a.intent_graph) {
    updateIntentGraphFromPayload({ intentGraph: result.intentGraph || a.intent_graph, intentSummary: result.intentSummary })
  }
  const meta = document.createElement('p')
  meta.className = 'interp-meta'
  const bits = []
  if (a.model) bits.push(`model ${a.model}`)
  if (result.promoted) bits.push('canonical policy promoted to assisted — entries are suggestions')
  if (result.reused) bits.push('cache reuse · no new resolution')
  meta.textContent = bits.join(' · ') || 'analysis complete'
  host.appendChild(meta)
  const usage = usageLine(a.usage)
  if (usage) {
    const u = document.createElement('p')
    u.className = 'interp-usage'
    u.textContent = usage
    host.appendChild(u)
  }
  const decisions = a.decisions || []
  if (!decisions.length) {
    const none = document.createElement('p')
    none.className = 'interp-none'
    none.textContent = 'No interpretation decisions.'
    host.appendChild(none)
  }
  if (decisions.length && a.canonical && a.canonical !== result.originalSource) {
    const all = document.createElement('button')
    all.className = 'interp-apply'
    all.textContent = 'Make all canonical'
    all.addEventListener('click', () => {
      const model = editor.getModel()
      if (!model || model.getVersionId() !== version) { renderInterpretationError(new Error('document changed since analysis — analyze again')); return }
      editor.pushUndoStop()
      editor.executeEdits('sysonescript.canonicalize', [{range:model.getFullModelRange(),text:a.canonical,forceMoveMarkers:true}])
      editor.pushUndoStop()
      editor.focus()
    })
    host.appendChild(all)
  }
  const originalLines = (result.originalSource || '').split(/\r?\n/)
  for (const d of decisions) host.appendChild(interpEntry(d, version, originalLines[d.line - 1]))
  for (const d of a.diagnostics || []) host.appendChild(interpDiagnostic(d))
}


function interpEntry(d, version, originalLine) {
  const entry = document.createElement('article')
  entry.className = 'interp-entry'
  const head = document.createElement('div')
  head.className = 'interp-head'
  const jump = document.createElement('button')
  jump.className = 'trace-jump'
  jump.textContent = `Line ${d.line}`
  jump.addEventListener('click', () => {
    editor.revealLineInCenter(d.line)
    editor.setPosition({ lineNumber: d.line, column: 1 })
    editor.focus()
  })
  const method = document.createElement('span')
  method.className = 'interp-method'
  method.textContent = d.method || 'unresolved'
  head.append(jump, method)
  if (typeof d.confidence === 'number') {
    const conf = document.createElement('span')
    conf.className = 'interp-conf'
    conf.textContent = `${Math.round(d.confidence * 100)}%`
    head.appendChild(conf)
  } else if (d.confidence) {
    const conf = document.createElement('span')
    conf.className = 'interp-conf'
    conf.textContent = String(d.confidence)
    head.appendChild(conf)
  }
  entry.appendChild(head)
  if (d.source) {
    const src = document.createElement('p')
    src.className = 'interp-src'
    src.textContent = d.source
    entry.appendChild(src)
  }
  if (d.canonical && d.canonical.trim() && d.method !== 'criterion' && d.canonical !== d.source) {
    const canon = document.createElement('p')
    canon.className = 'interp-canon'
    canon.textContent = d.canonical
    entry.appendChild(canon)
    const apply = document.createElement('button')
    apply.className = 'interp-apply'
    apply.textContent = 'Apply precise form'
    apply.addEventListener('click', () => applyInterpretation(d, version, originalLine))
    entry.appendChild(apply)
  }
  if (Array.isArray(d.matches) && d.matches.length) {
    const matches = document.createElement('div')
    matches.className = 'interp-matches'
    matches.setAttribute('aria-label', 'Dictionary matches')
    for (const match of d.matches) {
      if (!match || !match.phrase || !match.definition) continue
      const item = document.createElement('span')
      item.className = 'interp-match'
      const phrase = document.createElement('span')
      phrase.className = 'interp-match-phrase'
      phrase.textContent = match.phrase
      const arrow = document.createElement('span')
      arrow.className = 'interp-match-arrow'
      arrow.textContent = '→'
      const definition = document.createElement('span')
      definition.className = 'interp-match-definition'
      definition.textContent = match.definition
      item.append(phrase, arrow, definition)
      matches.appendChild(item)
    }
    if (matches.childElementCount) entry.appendChild(matches)
  }
  if (d.explanation) {
    const ex = document.createElement('p')
    ex.className = 'interp-explain'
    ex.textContent = d.explanation
    entry.appendChild(ex)
  }
  return entry
}

function interpDiagnostic(d) {
  const el = document.createElement('p')
  el.className = 'interp-diag'
  const loc = document.createElement('button')
  loc.className = 'interp-diag-loc'
  loc.textContent = `${d.line}:${d.column}`
  loc.addEventListener('click', () => {
    editor.revealLineInCenter(d.line)
    editor.setPosition({ lineNumber: d.line, column: d.column })
    editor.focus()
  })
  el.append(loc, ` ${d.message}`)
  return el
}

// Applying a precise form is never automatic: the document version must still
// be the analyzed one and the line must still carry the analyzed source.
function applyInterpretation(d, version, originalLine) {
  const model = editor.getModel()
  if (!model) return
  if (model.getVersionId() !== version) {
    renderInterpretationError(new Error('document changed since analysis — analyze again'))
    return
  }
  const line = d.line
  if (!Number.isInteger(line) || line < 1 || line > model.getLineCount()) {
    renderInterpretationError(new Error('line no longer exists — analyze again'))
    return
  }
  const current = model.getLineContent(line)
  if (typeof originalLine !== 'string' || current !== originalLine) {
    renderInterpretationError(new Error('source line changed since analysis — analyze again'))
    return
  }
  const precise = d.canonical.split('\n')
  model.pushEditOperations([], [{
    range: { startLineNumber: line, startColumn: 1, endLineNumber: line, endColumn: current.length + 1 },
    text: precise.join('\n')
  }], () => null)
}

// ---- vocabulary dictionary ----

// One catalog per source context, fetched from the shared sos/vocabulary
// method through the LSP bridge. Search is local (typing never round-trips);
// source edits mark the catalog dirty and refresh is debounced while the
// tab is open. A stale response never renders: each request carries a
// sequence number and aborts its predecessor.
const vocab = { seq: 0, timer: null, abort: null, view: 'enabled', data: null, error: null, loading: false, dirty: true, library: '' }

const vocabTabButton = () => document.querySelector('.tab[data-tab="vocabulary"]')
const vocabPanelActive = () => $('panel-vocabulary').classList.contains('is-active')

function scheduleVocabulary() {
  vocab.dirty = true
  if (!vocabPanelActive()) return
  clearTimeout(vocab.timer)
  vocab.timer = setTimeout(refreshVocabulary, 350)
}

async function refreshVocabulary() {
  clearTimeout(vocab.timer)
  const seq = ++vocab.seq
  const abort = new AbortController()
  if (vocab.abort) vocab.abort.abort()
  vocab.abort = abort
  vocab.dirty = false
  vocab.loading = true
  vocab.error = null
  renderVocabulary()
  try {
    const r = await api('/api/lsp', { source: editor.getValue(), method: 'sos/vocabulary' }, 'POST', abort.signal)
    if (seq !== vocab.seq) return
    vocab.data = normalizeCatalog(r && r.result)
    if (!vocab.data) vocab.error = new Error('unrecognized vocabulary catalog')
  } catch (e) {
    if (seq !== vocab.seq || e.name === 'AbortError') return
    vocab.error = e
  } finally {
    if (seq === vocab.seq) {
      vocab.loading = false
      vocab.abort = null
      renderVocabulary()
    }
  }
}

function renderVocabulary() {
  const body = $('vocab-body')
  const conflicts = $('vocab-conflicts')
  body.innerHTML = ''
  conflicts.innerHTML = ''
  body.setAttribute('aria-busy', vocab.loading ? 'true' : 'false')
  if (vocab.loading && !vocab.data) {
    const note = document.createElement('p')
    note.className = 'vocab-note'
    note.textContent = 'loading vocabulary…'
    body.appendChild(note)
    return
  }
  if (vocab.error) {
    const el = document.createElement('p')
    el.className = 'vocab-error'
    el.textContent = `vocabulary unavailable: ${vocab.error.message || 'request failed'}`
    body.appendChild(el)
    const retry = document.createElement('button')
    retry.className = 'interp-apply'
    retry.type = 'button'
    retry.textContent = 'Retry'
    retry.addEventListener('click', refreshVocabulary)
    body.appendChild(retry)
    return
  }
  if (!vocab.data) return
  renderVocabDiagnostics(conflicts)
  const query = $('vocab-search').value
  if (vocab.view === 'enabled') renderVocabEnabled(body, query)
  else renderVocabExplorer(body, query)
}

function renderVocabDiagnostics(host) {
  const list = diagnosticsFor(vocab.data.diagnostics, vocab.library)
  if (!list.length) return
  const box = document.createElement('div')
  box.className = 'vocab-conflict'
  const title = document.createElement('p')
  title.className = 'vocab-conflict-title'
  title.textContent = 'Vocabulary problems — check/build/lint report these deterministically'
  box.appendChild(title)
  for (const d of list) {
    const row = document.createElement('p')
    row.className = 'vocab-conflict-row'
    if (Number.isInteger(d.line) && d.line >= 1) {
      const loc = document.createElement('button')
      loc.className = 'vocab-declared'
      loc.type = 'button'
      loc.textContent = `${d.line}:${d.column || 1}`
      loc.addEventListener('click', () => {
        editor.revealLineInCenter(d.line)
        editor.setPosition({ lineNumber: d.line, column: d.column || 1 })
        editor.focus()
      })
      row.appendChild(loc)
      row.append(' ')
    }
    row.append(d.message)
    box.appendChild(row)
  }
  host.appendChild(box)
}

// Enabled here: entries whose vocabulary the current source + config
// actually enable, grouped by their libraries with provenance.
function renderVocabEnabled(body, query) {
  const view = enabledView(vocab.data)
  const contracts = actionFailureContracts(state.actions)
  if (contracts.length && !vocab.library && !query.trim()) {
    const section = document.createElement('article')
    section.className = 'vocab-lib-card is-enabled'
    const title = document.createElement('div')
    title.className = 'vocab-lib'
    title.textContent = 'Actions declared here'
    section.appendChild(title)
    for (const contract of contracts) {
      const row = document.createElement('p')
      row.className = 'vocab-preview'
      row.textContent = `${contract.name} may fail with ${contract.failures.join(', ')}`
      section.appendChild(row)
    }
    body.appendChild(section)
  }
  const entries = searchEntries(view.entries, query)
  const byPath = new Map()
  for (const e of entries) {
    if (!byPath.has(e.library)) byPath.set(e.library, [])
    byPath.get(e.library).push(e)
  }
  const headerMatch = new Set(searchLibraries(view.libraries, query).map((l) => l.path))
  const rows = view.libraries.filter((l) =>
    (!vocab.library || l.path === vocab.library) &&
    (!query.trim() || headerMatch.has(l.path) || byPath.has(l.path)))
  if (!rows.length) { body.appendChild(vocabEmpty(query)); return }
  for (const lib of rows) {
    body.appendChild(vocabLibraryHeader(lib, byPath.get(lib.path) || []))
    for (const e of byPath.get(lib.path) || []) body.appendChild(vocabEntry(e))
  }
}

// Library explorer: every catalog library with an import preview of what
// each import form enables, per the agreed semantics.
function renderVocabExplorer(body, query) {
  const scoped = vocab.library
    ? { ...vocab.data, libraries: vocab.data.libraries.filter((l) => l.path === vocab.library) }
    : vocab.data
  const groups = libraryView(scoped, query)
  if (!groups.length) { body.appendChild(vocabEmpty(query)); return }
  for (const group of groups) {
    const lib = group.library
    const live = libraryEnabled(lib)
    const card = document.createElement('article')
    card.className = 'vocab-lib-card' + (live ? ' is-enabled' : '')
    card.appendChild(vocabLibraryHeader(lib, group.entries))
    const preview = document.createElement('p')
    preview.className = 'vocab-preview'
    const forms = importPreview(lib, group.sampleWords)
    preview.textContent = `${forms.open}\n${forms.aliased}`
    if (live) preview.append(`\nenabled here — ${lib.bare ? `bare vocabulary active (${lib.alias} qualified calls also valid)` : `${lib.alias}. prefix required`}`)
    else if (lib.error) preview.append(`\nresolution problem: ${lib.error}`)
    card.appendChild(preview)
    if (group.entries.length) {
      for (const e of group.entries) {
        const entry = vocabEntry(e)
        if (!live && e.enabled !== true) {
          const hint = document.createElement('span')
          hint.className = 'vocab-chip is-muted'
          hint.textContent = e.import ? 'import to enable' : 'not enabled here'
          entry.querySelector('.vocab-entry-head').appendChild(hint)
        }
        card.appendChild(entry)
      }
    } else {
      const none = document.createElement('p')
      none.className = 'vocab-empty'
      none.textContent = 'no registered vocabulary entries'
      card.appendChild(none)
    }
    body.appendChild(card)
  }
}

function vocabEmpty(query) {
  const el = document.createElement('p')
  el.className = 'vocab-empty'
  if (query.trim()) {
    el.textContent = `No matches for “${query.trim()}”.`
    const clear = document.createElement('button')
    clear.className = 'interp-apply'
    clear.type = 'button'
    clear.style.marginLeft = '8px'
    clear.textContent = 'Clear search'
    clear.addEventListener('click', () => { $('vocab-search').value = ''; renderVocabulary() })
    el.appendChild(clear)
  } else if (!vocab.data.libraries.length) {
    el.textContent = 'No libraries found for this workspace.'
  } else {
    el.textContent = 'Nothing enabled here yet — import a library or configure language.libraries.'
  }
  return el
}

function vocabOriginClass(origin) {
  const value = String(origin || '')
  if (value === 'import') return 'is-origin-imported'
  if (value.startsWith('config')) return 'is-origin-configured'
  if (value === 'standard library') return 'is-origin-builtin'
  if (value.startsWith('local')) return 'is-origin-local'
  return 'is-origin-unknown'
}

function vocabLibraryHeader(lib, ownEntries) {
  const head = document.createElement('div')
  head.className = 'vocab-lib'
  const path = document.createElement('span')
  path.className = 'vocab-lib-path'
  path.textContent = lib.path
  head.appendChild(path)
  const originLabel = String(lib.origin || '').startsWith('config ') ? 'Configured' : lib.origin === 'import' ? 'Imported here' : String(lib.origin || '').startsWith('local ') ? 'Local library' : lib.origin || 'Unknown origin'
  head.appendChild(vocabChip(originLabel, vocabOriginClass(lib.origin)))
  if (lib.bare) head.appendChild(vocabChip(`bare words + ${lib.alias}. qualified`, ''))
  else if (lib.alias) head.appendChild(vocabChip(`requires ${lib.alias}. prefix`, 'is-alias'))
  const detail = document.createElement('p')
  detail.className = 'vocab-lib-detail'
  const count = ownEntries.length ? ` · ${ownEntries.length} word${ownEntries.length === 1 ? '' : 's'}` : ''
  detail.textContent = `${lib.origin || 'unknown origin'}${count}`
  head.appendChild(detail)
  return head
}

function vocabChip(text, className) {
  const chip = document.createElement('span')
  chip.className = 'vocab-chip' + (className ? ' ' + className : '')
  chip.textContent = text
  return chip
}

function vocabEntry(entry) {
  const el = document.createElement('article')
  el.className = 'vocab-action'
  const head = document.createElement('div')
  head.className = 'vocab-entry-head'
  const name = document.createElement('span')
  name.className = 'vocab-action-name'
  name.textContent = entry.name
  head.appendChild(name)
  const sig = document.createElement('span')
  sig.className = 'vocab-sig'
  sig.textContent = entrySignature(entry)
  head.appendChild(sig)
  if (needsJev(entry)) {
    const jev = document.createElement('span')
    jev.className = 'vocab-jev'
    jev.textContent = 'needs provider (Jev)'
    head.appendChild(jev)
  }
  el.appendChild(head)
  const patterns = (Array.isArray(entry.patterns) ? entry.patterns : []).filter(Boolean)
  if (patterns.length) {
    const forms = document.createElement('p')
    forms.className = 'vocab-example'
    forms.textContent = patterns.join('\n')
    el.appendChild(forms)
  }
  if (entry.description) {
    const desc = document.createElement('p')
    desc.className = 'vocab-desc'
    desc.textContent = entry.description
    el.appendChild(desc)
  }
  const effects = (Array.isArray(entry.effects) ? entry.effects : []).filter(Boolean)
  if (effects.length) {
    const row = document.createElement('p')
    row.className = 'vocab-syn'
    row.textContent = `effects: ${effects.join(', ')}`
    el.appendChild(row)
  } else {
    // Unknown is not "no effects": the catalog not proving effects never
    // reads as a Jev-free guarantee.
    const row = document.createElement('p')
    row.className = 'vocab-syn'
    row.textContent = 'effects: unknown'
    el.appendChild(row)
  }
  const synonyms = (Array.isArray(entry.synonyms) ? entry.synonyms : []).filter(Boolean)
  if (synonyms.length) {
    const row = document.createElement('p')
    row.className = 'vocab-syn'
    row.textContent = `also matches: ${synonyms.join(', ')}`
    el.appendChild(row)
  }
  return el
}

for (const button of [$('vocab-view-enabled'), $('vocab-view-library')]) {
  button.addEventListener('click', () => {
    vocab.view = button.id === 'vocab-view-enabled' ? 'enabled' : 'library'
    for (const b of [$('vocab-view-enabled'), $('vocab-view-library')]) {
      b.classList.toggle('is-active', b === button)
      b.setAttribute('aria-pressed', String(b === button))
    }
    renderVocabulary()
  })
}

let vocabSearchTimer = null
$('vocab-search').addEventListener('input', () => {
  clearTimeout(vocabSearchTimer)
  vocabSearchTimer = setTimeout(renderVocabulary, 120)
})

function renderVocabLibraryChip() {
  const chip = $('vocab-library-clear')
  if (!vocab.library) { chip.hidden = true; return }
  chip.hidden = false
  chip.textContent = `library: ${vocab.library} ✕`
  chip.setAttribute('aria-label', `Scoped to library ${vocab.library}; activate to clear`)
}
$('vocab-library-clear').addEventListener('click', () => {
  vocab.library = ''
  renderVocabLibraryChip()
  renderVocabulary()
})

vocabTabButton()?.addEventListener('click', () => {
  renderVocabLibraryChip()
  if ((vocab.dirty || !vocab.data) && !vocab.loading) refreshVocabulary()
})

// Right-clicking an import line (or any word) opens the dictionary scoped
// to that library or searched for that word.
editor.addAction({
  id: 'sos.openVocabulary',
  label: 'Open Vocabulary for Library at Cursor',
  contextMenuGroupId: 'navigation',
  contextMenuOrder: 1,
  run() {
    const position = editor.getPosition()
    const model = editor.getModel()
    if (!model || !position) return
    const line = model.getLineContent(position.lineNumber)
    const imported = line.match(/^\s*import\s+"([^"]+)"/)
    if (imported) openVocabularyFor(imported[1])
    else {
      const word = model.getWordAtPosition(position)
      openVocabularyFor(null, word ? word.word : '')
    }
  }
})

function openVocabularyFor(library, query = '') {
  vocabTabButton()?.click()
  vocab.library = library || ''
  if (query) $('vocab-search').value = query
  renderVocabLibraryChip()
  if ((vocab.dirty || !vocab.data) && !vocab.loading) refreshVocabulary()
  else renderVocabulary()
}

// Import lines announce the dictionary in hover; Monaco merges this with
// the language server's own hover contents.
monaco.languages.registerHoverProvider('sos', {
  provideHover(model, position) {
    const line = model.getLineContent(position.lineNumber)
    const imported = line.match(/^\s*import\s+"([^"]+)"/)
    if (!imported) return null
    return { contents: [{ value: `---\n**Vocabulary:** dictionary for \`${imported[1]}\` — right-click → *Open Vocabulary for Library at Cursor*.` }] }
  }
})

function renderDryRunEffects(effects, isDryRun) {
  const host = $('dry-run-effects')
  if (!host) return
  if (!isDryRun && !(effects && effects.length)) {
    host.hidden = true
    host.textContent = ''
    return
  }
  host.hidden = false
  host.textContent = ''
  const title = document.createElement('div')
  title.className = 'wf-card-title'
  title.textContent = `Dry-Run Preview · ${(effects || []).length} planned effect(s) (no files written)`
  host.append(title)
  if (!effects || !effects.length) {
    const empty = document.createElement('p')
    empty.textContent = 'No mutating file or network effects.'
    host.append(empty)
    return
  }
  const ul = document.createElement('ul')
  ul.className = 'wf-effects-list'
  for (const eff of effects) {
    const li = document.createElement('li')
    li.textContent = `Ln ${eff.line} [${eff.kind}] ${eff.summary} — ${eff.target}`
    ul.append(li)
  }
  host.append(ul)
}

function renderExplainTimeline(steps, snapshotId) {
  const host = $('explain-timeline')
  if (!host) return
  if ((!steps || !steps.length) && !snapshotId) {
    host.hidden = true
    host.textContent = ''
    return
  }
  host.hidden = false
  host.textContent = ''
  const hdr = document.createElement('div')
  hdr.className = 'wf-card-title'
  hdr.textContent = `Execution Explain Timeline · ${(steps || []).length} step(s)`
  host.append(hdr)
  if (steps && steps.length) {
    const ul = document.createElement('ul')
    ul.className = 'wf-effects-list'
    for (const st of steps) {
      const li = document.createElement('li')
      const delta = st.delta > 0 ? ` (+${st.delta})` : st.delta < 0 ? ` (${st.delta})` : ''
      const rej = st.rejected > 0 ? ` · rejected=${st.rejected}` : ''
      li.textContent = `Ln ${st.line} [${st.kind}] ${st.summary} (${st.rowsBefore} → ${st.rowsAfter}${delta}${rej}, ${st.durationMs}ms)`
      ul.append(li)
    }
    host.append(ul)
  }
  if (snapshotId) {
    const undoBtn = document.createElement('button')
    undoBtn.className = 'btn'
    undoBtn.type = 'button'
    undoBtn.textContent = `Undo Run (${snapshotId})`
    undoBtn.addEventListener('click', async () => {
      const rb = await api('/api/rollback', { snapshotId })
      if (rb.ok) {
        undoBtn.textContent = `Rolled back ${snapshotId}`
        undoBtn.disabled = true
        refreshOpsPanel()
      }
    })
    host.append(undoBtn)
  }
}

async function refreshOpsPanel() {
  const snapHost = $('ops-snapshots')
  const daemonHost = $('ops-daemon')
  if (!snapHost && !daemonHost) return
  try {
    if (snapHost) {
      const sr = await api('/api/snapshots')
      snapHost.textContent = ''
      const snaps = sr.snapshots || []
      if (!snaps.length) {
        snapHost.textContent = 'No snapshots recorded yet.'
      } else {
        for (const s of snaps.slice(0, 8)) {
          const row = document.createElement('div')
          row.className = 'wf-conn-item'
          const txt = document.createElement('span')
          txt.textContent = `${s.id} · ${(s.files || []).length} file(s) · ${s.rolledBack ? 'rolled back' : 'active'}`
          row.append(txt)
          if (!s.rolledBack) {
            const btn = document.createElement('button')
            btn.className = 'btn'
            btn.type = 'button'
            btn.textContent = 'Rollback'
            btn.addEventListener('click', async () => {
              await api('/api/rollback', { snapshotId: s.id })
              refreshOpsPanel()
            })
            row.append(btn)
          }
          snapHost.append(row)
        }
      }
    }
    if (daemonHost) {
      const dr = await api('/api/daemon')
      daemonHost.textContent = ''
      const jobs = dr.jobs || []
      const alerts = dr.alerts || []
      if (!jobs.length && !alerts.length) {
        daemonHost.textContent = 'No daemon jobs registered.'
      } else {
        for (const j of jobs) {
          const row = document.createElement('div')
          row.className = 'wf-conn-item'
          row.textContent = `${j.id} [${j.kind}${j.cron ? ' ' + j.cron : ''}] · ${j.lastStatus || 'pending'} · ${j.script}`
          daemonHost.append(row)
        }
        for (const a of alerts.slice(0, 3)) {
          const row = document.createElement('div')
          row.className = 'wf-conn-item'
          row.textContent = `Alert [${a.jobId}]: ${a.message}`
          daemonHost.append(row)
        }
      }
    }
    const catHost = $('ops-catalog')
    if (catHost) {
      const cr = await api('/api/catalog')
      catHost.textContent = ''
      const tables = cr.tables || []
      if (!tables.length) {
        catHost.textContent = 'No local catalog tables stored yet.'
      } else {
        for (const t of tables) {
          const row = document.createElement('div')
          row.className = 'wf-conn-item'
          const txt = document.createElement('span')
          txt.textContent = `${t.name} · ${t.rowCount} row(s)${t.keyColumn ? ' · key=' + t.keyColumn : ''} · [${(t.columns || []).slice(0, 4).join(', ')}]`
          row.append(txt)
          const inspectBtn = document.createElement('button')
          inspectBtn.className = 'btn'
          inspectBtn.type = 'button'
          inspectBtn.textContent = 'Inspect'
          inspectBtn.addEventListener('click', async () => {
            const ir = await api(`/api/catalog?table=${encodeURIComponent(t.name)}`)
            if (ir.ok) {
              showOutput(`Catalog table ${ir.table} (${ir.rowCount} rows):\n` + JSON.stringify(ir.rows || [], null, 2), null)
              document.querySelector('[data-tab="output"]')?.click()
            }
          })
          const dropBtn = document.createElement('button')
          dropBtn.className = 'btn'
          dropBtn.type = 'button'
          dropBtn.textContent = 'Drop'
          dropBtn.addEventListener('click', async () => {
            await api('/api/catalog', { action: 'drop', table: t.name })
            refreshOpsPanel()
          })
          row.append(inspectBtn, dropBtn)
          catHost.append(row)
        }
      }
    }
  } catch (_) {}
}

if ($('ops-refresh')) $('ops-refresh').addEventListener('click', () => refreshOpsPanel())
if ($('ops-daemon-tick')) $('ops-daemon-tick').addEventListener('click', async () => {
  await api('/api/daemon', { action: 'tick' })
  refreshOpsPanel()
})
if ($('ops-recipe-form')) $('ops-recipe-form').addEventListener('submit', async (e) => {
  e.preventDefault()
  const pkg = $('recipe-pkg')?.value.trim() || ''
  const action = $('recipe-action')?.value.trim() || ''
  const status = $('ops-status')
  if (!pkg || !action) return
  const r = await api('/api/recipes/scaffold', { package: pkg, action })
  if (status) status.textContent = r.ok ? `Created ${r.path}` : (r.error || 'Failed')
})
const opsTabBtn = document.querySelector('[data-tab="ops"]')
if (opsTabBtn) opsTabBtn.addEventListener('click', () => refreshOpsPanel())

// ---- Conversational Multi-Turn Script Refiner (Wave 21) ----
const chatHistory = []
function renderChatThread() {
  const host = $('chat-thread')
  if (!host) return
  host.textContent = ''
  if (!chatHistory.length) {
    host.textContent = 'Ask for follow-up edits in plain English (e.g. "exclude Canceled rows", "sort by amount descending", "save to deck.pptx instead").'
    return
  }
  for (let i = 0; i < chatHistory.length; i++) {
    const turn = chatHistory[i]
    const card = document.createElement('div')
    card.className = 'wf-conn-card'
    const head = document.createElement('div')
    head.className = 'wf-card-title'
    head.textContent = `Turn ${i + 1}: ${turn.instruction}`
    const meta = document.createElement('div')
    meta.className = 'wf-conn-meta'
    meta.textContent = (turn.changes || []).join(' · ') || 'Preview only'
    const diffPre = document.createElement('pre')
    diffPre.className = 'ig-lowering'
    diffPre.textContent = turn.diff || '(no diff)'
    const bar = document.createElement('div')
    bar.className = 'wf-conn-actions'
    if (turn.refined) {
      const applyBtn = document.createElement('button')
      applyBtn.type = 'button'
      applyBtn.className = 'btn btn-accent'
      applyBtn.textContent = 'Apply & Run'
      applyBtn.addEventListener('click', () => {
        editor.setValue(turn.refined)
        scheduleCheck()
        document.querySelector('[data-tab="output"]')?.click()
        executeScript(false)
      })
      bar.append(applyBtn)
    }
    if (turn.original) {
      const revBtn = document.createElement('button')
      revBtn.type = 'button'
      revBtn.className = 'btn'
      revBtn.textContent = 'Revert'
      revBtn.addEventListener('click', () => {
        editor.setValue(turn.original)
        scheduleCheck()
      })
      bar.append(revBtn)
    }
    card.append(head, meta, diffPre, bar)
    host.append(card)
  }
}

async function runChatTurn(applyAndRun) {
  const input = $('chat-input')
  const status = $('chat-status')
  const instruction = input ? input.value.trim() : ''
  if (!instruction) return
  if (status) status.textContent = 'Refining…'
  try {
    const original = editor.getValue()
    const r = await api('/api/refine', { source: original, instruction })
    if (!r.ok) {
      if (status) status.textContent = r.error || 'Refinement failed'
      return
    }
    chatHistory.push({ instruction, original, refined: r.refined, diff: r.diff, changes: r.changes || [] })
    renderChatThread()
    if (input) input.value = ''
    if (status) status.textContent = `Applied ${(r.changes || []).length} change(s)`
    if (applyAndRun && r.refined) {
      editor.setValue(r.refined)
      scheduleCheck()
      document.querySelector('[data-tab="output"]')?.click()
      await executeScript(false)
    }
  } catch (e) {
    if (status) status.textContent = e.message
  }
}
if ($('chat-form')) $('chat-form').addEventListener('submit', (e) => { e.preventDefault(); runChatTurn(false) })
if ($('chat-apply-run')) $('chat-apply-run').addEventListener('click', () => runChatTurn(true))
if ($('chat-clear')) $('chat-clear').addEventListener('click', () => { chatHistory.length = 0; renderChatThread() })

// ---- Visual Workspace Module & Pipeline DAG (Wave 21) ----
async function refreshWorkspaceDAG() {
  const canvas = $('dag-canvas')
  const summary = $('dag-summary')
  if (!canvas) return
  try {
    const r = await api('/api/dag')
    if (summary) summary.textContent = r.summary || ''
    const nodes = r.nodes || []
    const edges = r.edges || []
    canvas.textContent = ''
    if (!nodes.length) {
      canvas.textContent = 'No .sos scripts, local modules, or catalog tables found in this workspace yet.'
      return
    }
    // Group into columns: data/catalog inputs -> modules -> scripts -> data/catalog outputs
    const outTargets = new Set(edges.filter(e => e.label === 'save' || e.label === 'store').map(e => e.to))
    const cols = [[], [], [], []]
    for (const n of nodes) {
      if (n.kind === 'module') cols[1].push(n)
      else if (n.kind === 'script') cols[2].push(n)
      else if (outTargets.has(n.id)) cols[3].push(n)
      else cols[0].push(n)
    }
    const nonEmptyCols = cols.filter(c => c.length > 0)
    const colW = 190, rowH = 54, padX = 16, padY = 24
    const maxRows = Math.max(...nonEmptyCols.map(c => c.length), 1)
    const width = Math.max(460, nonEmptyCols.length * colW + padX * 2)
    const height = Math.max(160, maxRows * rowH + padY * 2)
    const pos = new Map()
    nonEmptyCols.forEach((col, ci) => {
      col.forEach((n, ri) => {
        pos.set(n.id, { x: padX + ci * colW, y: padY + ri * rowH, w: 158, h: 36, node: n })
      })
    })
    const svgNS = 'http://www.w3.org/2000/svg'
    const svg = document.createElementNS(svgNS, 'svg')
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`)
    svg.setAttribute('width', '100%')
    svg.style.background = '#11161d'
    svg.style.borderRadius = '8px'
    svg.style.border = '1px solid #263140'
    const defs = document.createElementNS(svgNS, 'defs')
    const marker = document.createElementNS(svgNS, 'marker')
    marker.setAttribute('id', 'dag-arrow')
    marker.setAttribute('markerWidth', '8')
    marker.setAttribute('markerHeight', '8')
    marker.setAttribute('refX', '7')
    marker.setAttribute('refY', '3.5')
    marker.setAttribute('orient', 'auto')
    const poly = document.createElementNS(svgNS, 'polygon')
    poly.setAttribute('points', '0 0, 8 3.5, 0 7')
    poly.setAttribute('fill', '#6e86a8')
    marker.appendChild(poly)
    defs.appendChild(marker)
    svg.appendChild(defs)

    for (const e of edges) {
      const a = pos.get(e.from)
      const b = pos.get(e.to)
      if (!a || !b) continue
      const x1 = a.x + a.w
      const y1 = a.y + a.h / 2
      const x2 = b.x
      const y2 = b.y + b.h / 2
      const line = document.createElementNS(svgNS, 'path')
      const mx = (x1 + x2) / 2
      line.setAttribute('d', `M ${x1} ${y1} C ${mx} ${y1}, ${mx} ${y2}, ${x2} ${y2}`)
      line.setAttribute('fill', 'none')
      line.setAttribute('stroke', e.label === 'import' ? '#f59e0b' : '#6e86a8')
      line.setAttribute('stroke-width', '1.6')
      line.setAttribute('marker-end', 'url(#dag-arrow)')
      svg.appendChild(line)
    }

    const fillFor = { script: '#1e3a5f', module: '#3b2e5a', data: '#1f3b32', catalog: '#4a3219' }
    for (const p of pos.values()) {
      const g = document.createElementNS(svgNS, 'g')
      const rect = document.createElementNS(svgNS, 'rect')
      rect.setAttribute('x', String(p.x))
      rect.setAttribute('y', String(p.y))
      rect.setAttribute('width', String(p.w))
      rect.setAttribute('height', String(p.h))
      rect.setAttribute('rx', '6')
      rect.setAttribute('fill', fillFor[p.node.kind] || '#243040')
      rect.setAttribute('stroke', '#475a73')
      const txt = document.createElementNS(svgNS, 'text')
      txt.setAttribute('x', String(p.x + 8))
      txt.setAttribute('y', String(p.y + 22))
      txt.setAttribute('fill', '#e6edf3')
      txt.setAttribute('font-size', '11')
      txt.setAttribute('font-family', 'ui-monospace, monospace')
      const lbl = p.node.label || p.node.id
      txt.textContent = lbl.length > 21 ? lbl.slice(0, 20) + '…' : lbl
      const title = document.createElementNS(svgNS, 'title')
      title.textContent = `${p.node.kind}: ${lbl}${(p.node.actions || []).length ? ' (' + p.node.actions.join(', ') + ')' : ''}`
      g.append(title, rect, txt)
      svg.appendChild(g)
    }
    canvas.appendChild(svg)
  } catch (e) {
    canvas.textContent = 'Could not load DAG: ' + e.message
  }
}
if ($('dag-refresh')) $('dag-refresh').addEventListener('click', () => refreshWorkspaceDAG())
const dagTabBtn = document.querySelector('[data-tab="dag"]')
if (dagTabBtn) dagTabBtn.addEventListener('click', () => refreshWorkspaceDAG())

function renderHTMLPreviews(previews) {
  const host = $('html-previews')
  if (!host) return
  if (!previews || !previews.length) {
    host.hidden = true
    host.textContent = ''
    return
  }
  host.hidden = false
  host.textContent = ''
  for (const p of previews) {
    const card = document.createElement('div')
    card.className = 'wf-preview-card'
    const hdr = document.createElement('div')
    hdr.className = 'wf-card-title'
    hdr.textContent = `Preview · ${p.path}`
    const frame = document.createElement('iframe')
    frame.className = 'wf-preview-frame'
    frame.setAttribute('sandbox', '')
    frame.srcdoc = p.content
    card.append(hdr, frame)
    host.append(card)
  }
}

async function executeScript(dryRun = false) {
  if (projects && !projects.hasDocument()) return
  if (state.running) return
  if (activeProjectPath && !activeProjectPath.endsWith('.sos')) { showOutput('', 'Select a .sos file to run.'); return }
  if (projects?.hasUnsavedImports()) { showOutput('', 'Save other edited project files before running; imports are loaded from disk.'); return }
  const epoch = documentEpoch
  setRunning(true)
  renderExplainTimeline([], '')
  renderDryRunEffects([], false)
  renderHTMLPreviews([])
  streamRenderEpoch++; streamHistory.clear(); streamStopErrors.clear(); streamCursor = 0
  renderStreams([])
  const started = performance.now()
  const tick = setInterval(() => {
    if (epoch !== documentEpoch) return
    $('run-state').textContent = `${dryRun ? 'dry-run' : 'running'}… ${((performance.now() - started) / 1000).toFixed(1)}s`
    refreshStreams()
  }, 250)
  try {
    await refreshCommands()
    if (epoch !== documentEpoch) { clearInterval(tick); setRunning(false); scheduleCheck(); return }
    const selection = commandSelection()
    const r = await api('/api/run', {
      source: editor.getValue(),
      commandPath: selection ? selection.commandPath : [],
      args: selection ? selection.args : JSON.parse($('arguments').value || '{}'),
      timeoutMs: state.session ? state.session.defaultTimeoutMs : 30000,
      dryRun,
      snapshot: !dryRun
    })
    clearInterval(tick)
    if (epoch !== documentEpoch) { setRunning(false); scheduleCheck(); return }
    const parts = []
    if (r.output) parts.push(r.output)
    if (r.stderr) parts.push(r.stderr)
    showOutput(parts.join('\n') || (r.ok ? `(${dryRun ? 'dry-run ok' : 'no output'}, ${r.steps} steps)` : ''), r.ok ? null : failureOutput(r.error))
    renderExplainTimeline(r.explainSteps || [], r.snapshotId || '')
    renderDryRunEffects(r.plannedEffects || [], Boolean(r.dryRun))
    renderHTMLPreviews(r.previews || [])
    renderTraces(r.traces, r.usage)
    streamRenderEpoch++; streamHistory.clear()
    renderStreams(r.streams || [], r.streamEvents || [])
    showStreamHistoryLimit(r.streamEventsTruncated)
    diagnosticEpoch++
    if (r.analysis) {
      const analysisResult = {analysis:r.analysis, originalSource:editor.getValue()}
      state.analysis = {version:editor.getModel().getVersionId(), result:analysisResult}
      languageServices.refreshCodeLenses()
      renderInterpretation(analysisResult, editor.getModel().getVersionId())
    }
    if (r.ok && r.traces?.length) {
      const summary = document.createElement('p')
      const kept = r.traces.filter(t => t.decision === 'keep').length
      const discarded = r.traces.filter(t => t.decision === 'discard').length
      summary.textContent = `Jev completed ${r.traces.length} judgments${kept+discarded ? `: ${kept} kept, ${discarded} discarded` : ''}.`
      const details = document.createElement('button'); details.textContent='See decisions and tickets'
      details.addEventListener('click',()=>document.querySelector('[data-tab="trace"]').click())
      const interpretation = document.createElement('button'); interpretation.textContent='See sentence interpretations'
      interpretation.addEventListener('click',()=>document.querySelector('[data-tab="interpretation"]').click())
      $('output').append(summary,details,interpretation)
    }
    if (r.diagnostics) setMarkers(r.diagnostics)
    setRunning(false, r.ok ? 'ok' : 'error')
    $('run-state').textContent = r.ok ? `${dryRun ? 'dry-run ok' : 'ok'} · ${r.steps} steps · ${Math.round(r.durationMs)} ms` : 'failed'
  } catch (e) {
    clearInterval(tick)
    if (epoch !== documentEpoch) { setRunning(false); scheduleCheck(); return }
    await refreshStreams()
    showOutput('', e.kind ? `${e.kind}: ${e.message}` : e.message)
    setRunning(false, 'error')
  }
}

$('run').addEventListener('click', () => executeScript(false))
if ($('dry-run')) $('dry-run').addEventListener('click', () => executeScript(true))

async function runRefine(apply) {
  const input = $('refine-input')
  const instruction = input ? input.value.trim() : ''
  if (!instruction) { showOutput('', 'Enter a refinement instruction in English first.'); return }
  try {
    const r = await api('/api/refine', { source: editor.getValue(), instruction })
    if (!r.ok) { showOutput('', r.error || 'Refinement failed.'); return }
    const header = `Applied ${(r.changes || []).length} refinement(s):\n` + (r.changes || []).map(c => `  - ${c}`).join('\n')
    showOutput(`${header}\n\n${r.diff || ''}`, null)
    if (apply && r.refined) {
      editor.setValue(r.refined)
      if (input) input.value = ''
      scheduleCheck()
    }
  } catch (e) { showOutput('', e.message) }
}
if ($('refine-preview')) $('refine-preview').addEventListener('click', () => runRefine(false))
if ($('refine-apply')) $('refine-apply').addEventListener('click', () => runRefine(true))
if ($('refine-input')) $('refine-input').addEventListener('keydown', (e) => { if (e.key === 'Enter') runRefine(true) })

function renderConnectorList(connectors) {
  const host = $('conn-list')
  if (!host) return
  host.textContent = ''
  if (!connectors || !connectors.length) {
    host.textContent = 'No OpenAPI connectors installed in sos_modules/ yet.'
    return
  }
  for (const c of connectors) {
    const card = document.createElement('div')
    card.className = 'wf-conn-card'
    const title = document.createElement('div')
    title.className = 'wf-card-title'
    title.textContent = `${c.name} (${c.modulePath}) · ${c.baseUrl}`
    const meta = document.createElement('div')
    meta.className = 'wf-conn-meta'
    meta.textContent = `auth=${c.authKind}${(c.secrets || []).length ? ` · secret=${c.secrets.join(', ')}` : ''}`
    const actionsWrap = document.createElement('div')
    actionsWrap.className = 'wf-conn-actions'
    for (const act of c.actions || []) {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'btn wf-action-chip'
      btn.textContent = `${c.name}.${act}`
      btn.title = 'Insert connector call into editor'
      btn.addEventListener('click', () => {
        const cur = editor.getValue()
        const imp = `import "${c.modulePath}" as ${c.name}`
        const snippet = `${cur.includes(imp) ? '' : imp + '\n'}call ${c.name}.${act} called ${act}_result\nshow ${act}_result\n`
        editor.setValue(cur ? `${cur.trimEnd()}\n${snippet}` : snippet)
      })
      actionsWrap.append(btn)
    }
    card.append(title, meta, actionsWrap)
    host.append(card)
  }
}

async function refreshConnectors() {
  try {
    const res = await fetch('/api/connectors', { headers: { 'X-Studio-Token': TOKEN } })
    const data = await res.json()
    if (data.ok) renderConnectorList(data.connectors || [])
  } catch { /* ignore */ }
}
if ($('conn-refresh')) $('conn-refresh').addEventListener('click', refreshConnectors)
const connTab = document.querySelector('[data-tab="connectors"]')
if (connTab) connTab.addEventListener('click', refreshConnectors)
if ($('conn-form')) {
  $('conn-form').addEventListener('submit', async (e) => {
    e.preventDefault()
    const status = $('conn-status')
    if (status) status.textContent = 'Installing…'
    try {
      const r = await api('/api/connectors', {
        name: $('conn-name').value.trim(),
        spec: $('conn-spec').value,
        baseUrl: $('conn-base-url').value.trim(),
        secretName: $('conn-secret').value.trim()
      })
      if (!r.ok) {
        if (status) status.textContent = r.error || 'Import failed'
        return
      }
      if (status) status.textContent = `Installed ${r.modulePath} (${r.actionCount} actions)`
      $('conn-spec').value = ''
      renderConnectorList(r.connectors || [])
    } catch (err) {
      if (status) status.textContent = err.message
    }
  })
}

$('stop').addEventListener('click', async () => {
  try { await api('/api/cancel', {}) } catch { /* already finished */ }
})

$('analyze').addEventListener('click', runAnalyze)

$('format').addEventListener('click', async () => {
  try {
    const r = await api('/api/format', { source: editor.getValue() })
    const pos = editor.getPosition()
    if (!(r.diagnostics || []).length) editor.setValue(r.source)
    if (pos) editor.setPosition(pos)
    setMarkers(r.diagnostics)
  } catch (e) { showOutput('', e.message) }
})

$('save').addEventListener('click', async () => {
  if (projects?.isProject()) { try { await projects.save() } catch(e) { showOutput('', e.message) }; return }
  const name = $('filename').value.trim() || 'script.sos'
  try {
    if (window.go?.main?.Desktop?.Save) { await window.go.main.Desktop.Save(name, editor.getValue()); return }
    const res = await fetch('/api/save', {
      method: 'POST',
      headers: { 'X-Studio-Token': TOKEN, 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, source: editor.getValue() })
    })
    if (!res.ok) {
      const data = await res.json().catch(() => ({}))
      throw new Error((data.error && data.error.message) || res.statusText)
    }
    const blob = await res.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) { showOutput('', 'save failed: ' + e.message) }
})

// ---- live IntentGraph introspection ----

const intentState = { seq: 0, timer: null, abort: null, data: null, error: null, loading: false, dirty: true }
const intentPanelActive = () => $('panel-intent')?.classList.contains('is-active')

function scheduleIntentGraph() {
  intentState.dirty = true
  if (!intentPanelActive()) return
  clearTimeout(intentState.timer)
  intentState.timer = setTimeout(refreshIntentGraph, 300)
}

function updateIntentGraphFromPayload(raw) {
  const norm = normalizeIntentPayload(raw)
  if (!norm) return
  intentState.data = norm
  intentState.error = null
  intentState.dirty = false
  renderIntentGraph()
}

async function refreshIntentGraph() {
  clearTimeout(intentState.timer)
  const seq = ++intentState.seq
  const abort = new AbortController()
  if (intentState.abort) intentState.abort.abort()
  intentState.abort = abort
  intentState.dirty = false
  intentState.loading = true
  intentState.error = null
  renderIntentGraph()
  try {
    const src = editor.getValue()
    const [r, planRes] = await Promise.all([
      api('/api/lsp', { source: src, method: 'sos/intentGraph' }, 'POST', abort.signal),
      api('/api/plan', { source: src }, 'POST', abort.signal).catch(() => null),
    ])
    if (seq !== intentState.seq) return
    const norm = normalizeIntentPayload(r && r.result)
    if (norm) intentState.data = norm
    else intentState.error = new Error('unrecognized IntentGraph payload')
    intentState.plan = summarizePlanBrief(planRes)
    intentState.planAnswers = {}
  } catch (e) {
    if (seq !== intentState.seq || e.name === 'AbortError') return
    intentState.error = e
  } finally {
    if (seq === intentState.seq) {
      intentState.loading = false
      intentState.abort = null
      renderIntentGraph()
    }
  }
}

function renderPlanCard(host, plan) {
  if (!plan) return
  const card = document.createElement('section')
  card.className = 'ig-plan'
  const head = document.createElement('div')
  head.className = 'ig-plan-head'
  const title = document.createElement('strong')
  title.textContent = "Let's plan what you're doing"
  const sub = document.createElement('span')
  sub.className = 'ig-plan-summary'
  sub.textContent = plan.summary
  head.append(title, sub)
  card.appendChild(head)

  const grid = document.createElement('div')
  grid.className = 'ig-plan-grid'
  for (const [k, v] of [['WHO', plan.whoLabel], ['WHAT', plan.whatLabel], ['WHERE', plan.whereLabel], ['HOW', plan.howLabel]]) {
    const row = document.createElement('div')
    row.className = 'ig-plan-dim'
    const lbl = document.createElement('span')
    lbl.className = 'ig-plan-key'
    lbl.textContent = k
    const val = document.createElement('span')
    val.className = 'ig-plan-val'
    val.textContent = v
    row.append(lbl, val)
    grid.appendChild(row)
  }
  card.appendChild(grid)

  if (plan.bookNudge && Array.isArray(plan.bookNudge.suggested_files) && plan.bookNudge.suggested_files.length) {
    const bn = document.createElement('div')
    bn.className = 'ig-book-nudge'
    const bt = document.createElement('strong')
    bt.textContent = `Book-style prompt (${plan.bookNudge.job_count} separate jobs)`
    const br = document.createElement('p')
    br.textContent = plan.bookNudge.reason
    bn.append(bt, br)
    const list = document.createElement('div')
    list.className = 'ig-book-files'
    for (const sf of plan.bookNudge.suggested_files) {
      const f = document.createElement('div')
      f.className = 'ig-book-file'
      f.textContent = `${sf.filename} · ${sf.title}`
      list.appendChild(f)
    }
    bn.appendChild(list)
    const splitBtn = document.createElement('button')
    splitBtn.className = 'interp-apply'
    splitBtn.textContent = `Split into ${plan.bookNudge.suggested_files.length} focused .sos files`
    splitBtn.addEventListener('click', async () => {
      splitBtn.disabled = true
      try {
        const res = await api('/api/plan/split', { source: editor.getValue() }, 'POST')
        const files = (res && res.files) || []
        splitBtn.textContent = `Created ${files.length} files: ${files.join(', ')}`
      } catch (err) {
        splitBtn.disabled = false
        splitBtn.textContent = err.message || 'Split failed'
      }
    })
    bn.appendChild(splitBtn)
    card.appendChild(bn)
  }

  const actionableQs = (plan.questions || []).filter((q) => q.id !== 'how.split_files')
  if (actionableQs.length) {
    const answers = intentState.planAnswers || (intentState.planAnswers = {})
    for (const q of actionableQs) {
      const qEl = document.createElement('div')
      qEl.className = 'ig-plan-q'
      const qp = document.createElement('div')
      qp.className = 'ig-plan-qprompt'
      qp.textContent = `[${(q.dimension || 'plan').toUpperCase()}] ${q.prompt}`
      qEl.appendChild(qp)
      if (Array.isArray(q.suggestions) && q.suggestions.length) {
        const chips = document.createElement('div')
        chips.className = 'ig-plan-chips'
        for (const s of q.suggestions) {
          const btn = document.createElement('button')
          btn.type = 'button'
          btn.className = answers[q.id] === s ? 'ig-chip ig-chip-active' : 'ig-chip'
          btn.textContent = s
          btn.addEventListener('click', () => {
            answers[q.id] = s
            renderIntentGraph()
          })
          chips.appendChild(btn)
        }
        qEl.appendChild(chips)
      }
      card.appendChild(qEl)
    }
    const applyBtn = document.createElement('button')
    applyBtn.className = 'interp-apply'
    applyBtn.textContent = 'Apply answers to script'
    applyBtn.addEventListener('click', async () => {
      const filled = { ...answers }
      for (const q of actionableQs) {
        if (!filled[q.id] && q.default) filled[q.id] = q.default
      }
      applyBtn.disabled = true
      try {
        const res = await api('/api/plan/apply', { source: editor.getValue(), answers: filled }, 'POST')
        if (res && typeof res.source === 'string') {
          const model = editor.getModel()
          if (model) {
            editor.pushUndoStop()
            editor.executeEdits('sysonescript.plan', [{ range: model.getFullModelRange(), text: res.source, forceMoveMarkers: true }])
            editor.pushUndoStop()
            editor.focus()
          }
          scheduleIntentGraphRefresh()
        }
      } catch (err) {
        applyBtn.disabled = false
        applyBtn.textContent = err.message || 'Apply failed'
      }
    })
    card.appendChild(applyBtn)
  }

  host.appendChild(card)
}

function renderIntentGraph() {
  const host = $('intent-graph')
  const badge = $('intent-count')
  if (!host) return
  host.innerHTML = ''
  if (intentState.error) {
    const p = document.createElement('p')
    p.className = 'interp-error'
    p.textContent = intentState.error.message || 'failed to inspect IntentGraph'
    host.appendChild(p)
    return
  }
  if (!intentState.data) {
    const p = document.createElement('p')
    p.className = 'interp-none'
    p.textContent = intentState.loading ? 'Inspecting program IntentGraph…' : 'Open the Intent Graph tab to inspect program structure.'
    host.appendChild(p)
    if (badge) { badge.textContent = ''; badge.className = 'count is-clear' }
    return
  }
  const { graph, summary } = intentState.data
  const openCount = (summary.needs_info || 0) + (summary.ambiguous || 0) + (summary.unparsed || 0)
  if (badge) {
    badge.textContent = openCount > 0 ? String(openCount) : ''
    badge.className = openCount > 0 ? 'count' : 'count is-clear'
  }

  if (intentState.plan) renderPlanCard(host, intentState.plan)

  // Program Envelope
  const env = summary.envelope || {}
  const envBox = document.createElement('div')
  envBox.className = 'ig-envelope'
  const addPill = (label, val, warn = false) => {
    const el = document.createElement('span')
    el.className = warn ? 'ig-pill ig-pill-warn' : 'ig-pill'
    const strong = document.createElement('strong')
    strong.textContent = label
    el.append(strong, document.createTextNode(' ' + val))
    envBox.appendChild(el)
  }
  addPill('lifecycle', env.bound ? `${env.lifecycle || 'one_shot'} (${env.bound})` : (env.lifecycle || 'one_shot'))
  addPill('surface', env.surface || 'silent')
  addPill('steps', `${summary.settled || 0}/${summary.total_steps || 0} settled`)
  if ((env.effects || []).length) addPill('effects', env.effects.join(', '))
  if ((env.safety || []).length) addPill('safety', env.safety.join(', '), true)
  if (summary.lexicon_matches > 0) addPill('lexicon', `${summary.lexicon_matches} concept${summary.lexicon_matches === 1 ? '' : 's'}`, false)
  if (summary.needs_neural) addPill('pass 2', 'local neural', false)
  else if (summary.total_steps > 0) addPill('latency', '0.0s · zero GGUF', false)
  if (summary.needs_system_one) addPill('pass 3', 'System One', true)
  host.appendChild(envBox)

  // Open questions
  if ((summary.open_questions || []).length) {
    const qBox = document.createElement('div')
    qBox.className = 'ig-questions'
    const title = document.createElement('strong')
    title.textContent = `Open questions (${summary.open_questions.length})`
    const ul = document.createElement('ul')
    for (const q of summary.open_questions) {
      const li = document.createElement('li')
      li.textContent = q
      ul.appendChild(li)
    }
    qBox.append(title, ul)
    host.appendChild(qBox)
  }

  // Entities (WHO)
  const entities = intentGraphEntities(graph)
  if (entities.length) {
    const h = document.createElement('div')
    h.className = 'ig-section-title'
    h.textContent = `Entities (${entities.length})`
    const wrap = document.createElement('div')
    wrap.className = 'ig-entities'
    for (const e of entities) {
      const tag = document.createElement('span')
      tag.className = 'ig-entity'
      const name = e.slots?.name || e.id.replace(/^entity:/, '')
      tag.textContent = `${name} · ${e.role || 'var'}`
      wrap.appendChild(tag)
    }
    host.append(h, wrap)
  }

  // Steps & Modifiers
  const steps = intentGraphSteps(graph)
  const sh = document.createElement('div')
  sh.className = 'ig-section-title'
  sh.textContent = `Program Nodes (${steps.length})`
  host.appendChild(sh)
  for (const n of steps) {
    const card = document.createElement('article')
    card.className = 'ig-node'
    const head = document.createElement('div')
    head.className = 'ig-node-head'
    if (n.line) {
      const jump = document.createElement('button')
      jump.className = 'trace-jump'
      jump.textContent = `L${n.line}`
      jump.addEventListener('click', () => {
        editor.revealLineInCenter(n.line)
        editor.setPosition({ lineNumber: n.line, column: 1 })
        editor.focus()
      })
      head.appendChild(jump)
    }
    const role = document.createElement('span')
    role.className = 'ig-role'
    role.textContent = n.role || n.kind
    const st = intentStatusBadge(n.status)
    const sb = document.createElement('span')
    sb.className = `ig-badge ${st.cls}`
    sb.textContent = st.label
    head.append(role, sb)
    const pb = intentPlannerBadge(n.trace)
    if (pb) {
      const stage = document.createElement('span')
      stage.className = `ig-stage ${pb.cls}`
      stage.textContent = pb.label
      head.appendChild(stage)
    }
    card.appendChild(head)
    if (n.source) {
      const src = document.createElement('p')
      src.className = 'ig-src'
      src.textContent = n.source
      card.appendChild(src)
    }
    const matches = intentNodeMatches(n)
    if (matches.length) {
      const mBox = document.createElement('div')
      mBox.className = 'ig-matches'
      for (const m of matches) {
        const chip = document.createElement('span')
        chip.className = 'ig-match'
        chip.title = m.definition ? `${m.concept} → ${m.definition}` : m.concept
        chip.textContent = m.phrase ? `${m.concept} "${m.phrase}"` : m.concept
        mBox.appendChild(chip)
      }
      card.appendChild(mBox)
    }
    if ((n.lowering || []).length && n.lowering.join('\n') !== n.source) {
      const low = document.createElement('pre')
      low.className = 'ig-lowering'
      low.textContent = n.lowering.join('\n')
      card.appendChild(low)
    }
    if (n.message && n.status !== 'settled') {
      const msg = document.createElement('p')
      msg.className = 'ig-msg'
      msg.textContent = n.message
      card.appendChild(msg)
    }
    const rels = intentNodeRelations(graph, n.id)
    if (rels.length) {
      const relBox = document.createElement('div')
      relBox.className = 'ig-rels'
      for (const r of rels) {
        const chip = document.createElement('span')
        chip.className = 'ig-rel'
        chip.textContent = r.label
        relBox.appendChild(chip)
      }
      card.appendChild(relBox)
    }
    host.appendChild(card)
  }
}

for (const tab of document.querySelectorAll('.tab')) {
  tab.addEventListener('click', () => {
    document.querySelectorAll('.tab').forEach((t) => {t.classList.toggle('is-active', t === tab);t.setAttribute('aria-selected',String(t===tab))})
    document.querySelectorAll('.panel').forEach((p) =>
      p.classList.toggle('is-active', p.id === `panel-${tab.dataset.tab}`))
    if (tab.dataset.tab === 'intent' && (intentState.dirty || !intentState.data)) refreshIntentGraph()
  })
}

window.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); $('run').click() }
  if ((e.metaKey || e.ctrlKey) && e.key === 's') { e.preventDefault(); $('save').click() }
})

// Loading a different document creates a new panel context. Late responses
// from the old document must not repopulate its results.
let documentEpoch = 0
let openSequence = 0
function loadDocument(source, name) {
  documentEpoch++
  diagnosticEpoch++
  clearTimeout(checkTimer)
  state.analysisAbort?.abort()
  state.analysis = null
  languageServices.refreshCodeLenses()
  $('interpretation').classList.remove('is-stale')
  $('interpretation').textContent = 'Analyze this script to inspect its meaning.'
  showOutput('Run this script to see output.')
  renderTraces([])
  setMarkers([])
  commandState.values = {}
  renderCommands(null)
  $('arguments').value = '{}'
  clearTimeout(vocab.timer)
  vocab.seq++
  vocab.abort?.abort()
  vocab.data = null; vocab.error = null; vocab.loading = false; vocab.dirty = true; vocab.library = ''
  $('vocab-search').value = ''
  editor.setValue(source)
  $('filename').value = name
  scheduleCheck()
  refreshVocabulary()
}

async function init() {
  try {
    state.session = await api('/api/session', undefined, 'GET')
    $('workdir').textContent = state.session.dir
    const localTag = state.session.localModel && state.session.localModel.installed ? ' · local neural ready' : ''
    $('version').textContent = 'sos ' + state.session.version + localTag
    const ex = await api('/api/examples', undefined, 'GET')
    const sel = $('examples')
    sel.innerHTML = ''
    const blank = document.createElement('option')
    blank.value = ''
    blank.textContent = '(blank)'
    sel.appendChild(blank)
    for (const item of ex.examples) {
      const o = document.createElement('option')
      o.value = item.name
      o.textContent = item.title
      sel.appendChild(o)
    }
    sel.addEventListener('change', async () => {
      const sequence = ++openSequence
      const name = sel.value
      if (!name) { loadDocument('', 'script.sos'); return }
      try {
        const r = await api('/api/open', { name })
        if (sequence !== openSequence) return
        loadDocument(r.source, name + '.sos')
      } catch (e) { showOutput('', e.message) }
    })
    if (ex.examples.length) {
      const initial = ex.examples.find(item => item.name === 'semantic-gauntlet') || ex.examples[0]
      const r = await api('/api/open', { name: initial.name })
      loadDocument(r.source, initial.name + '.sos'); sel.value = initial.name
    }
  } catch (e) {
    showOutput('', 'session failed: ' + e.message)
  }
  await projects.init()
  scheduleCheck()
  if (projects.hasDocument()) editor.focus()
}

projects = installProjects({api, editor, monaco, busy:()=>state.running||state.analyzing, load:loadDocument, onPath:path=>{openSequence++;activeProjectPath=path; const textOnly=Boolean(path&&!path.endsWith('.sos')); $('run').disabled=state.running||textOnly; $('analyze').disabled=textOnly; $('format').disabled=textOnly}, report:e=>showOutput('',e.message)})
init()

$('open').addEventListener('click', async () => {
  try {
    if (window.go?.main?.Desktop?.Open) {
      const file = await window.go.main.Desktop.Open()
      if (file.name) { loadDocument(file.source, file.name) }
    } else { $('file-input').click() }
  } catch (e) { showOutput('', String(e)) }
})
$('file-input').addEventListener('change', async e => {
  const file = e.target.files[0]
  if (file) { loadDocument(await file.text(), file.name) }
})

if (window.go?.main?.Desktop?.ChooseFolder) {
  $('choose-folder').hidden = false
  $('choose-folder').addEventListener('click', async () => {
    try { await projects.changeRoot() }
    catch (e) { showOutput('', String(e)) }
  })
}

monaco.editor.registerCommand("sos.analyze", () => runAnalyze())
