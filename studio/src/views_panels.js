// Renders the Bottom Workbench Panel (Problems+QuickFix, Output, Pre-Flight Diff, Timeline, Streams)
// and the Right Auxiliary Panel (Chat Refine, Interactive Plan, Intent Graph).

import { failureOutput } from './failures.js'
import { streamCanStop, streamElapsed, streamSubtitle, streamSummary } from './streams.js'
import { usageLine } from './usage.js'
import {
  normalizeIntentPayload,
  intentGraphSteps,
  intentGraphEntities,
  intentNodeRelations,
  intentNodeMatches,
  intentPlannerBadge,
  intentStatusBadge,
  summarizePlanBrief,
} from './intent_graph.js'

export function renderBottomPanel({ panel, host, state, actions }) {
  host.replaceChildren()
  if (panel === 'problems') renderProblems(host, state, actions)
  else if (panel === 'output') renderOutput(host, state)
  else if (panel === 'preflight') renderPreflight(host, state, actions)
  else if (panel === 'timeline') renderTimeline(host, state)
  else if (panel === 'streams') renderStreams(host, state, actions)
}

function renderProblems(host, state, actions) {
  const diags = state.diagnostics || []
  const fixes = state.quickFixes || []

  if (!diags.length && !fixes.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No problems detected in the active buffer.'
    host.append(empty)
    return
  }

  for (const fx of fixes) {
    const row = document.createElement('div')
    row.className = 'diag-row'
    const main = document.createElement('div')
    main.className = 'diag-main'
    const badge = document.createElement('span')
    badge.className = 'chip chip-warn'
    badge.textContent = 'QUICK FIX'
    const msg = document.createElement('span')
    msg.textContent = fx.title || fx.message || `Replace "${fx.original}" with "${fx.replacement}"`
    main.append(badge, msg)
    if (fx.line) {
      const loc = document.createElement('span')
      loc.className = 'diag-loc'
      loc.textContent = `Ln ${fx.line}`
      main.append(loc)
    }
    main.onclick = () => fx.line && actions.jumpToLine(fx.line)

    const applyBtn = document.createElement('button')
    applyBtn.type = 'button'
    applyBtn.className = 'action-btn action-primary'
    applyBtn.textContent = `Apply: ${fx.replacement || 'Fix'}`
    applyBtn.onclick = () => actions.applyQuickFix(fx)
    row.append(main, applyBtn)
    host.append(row)
  }

  for (const d of diags) {
    const row = document.createElement('div')
    row.className = 'diag-row'
    const main = document.createElement('div')
    main.className = 'diag-main'
    const sev = document.createElement('span')
    const isWarn = String(d.severity || '').toLowerCase() === 'warning'
    sev.className = 'chip ' + (isWarn ? 'chip-warn' : 'chip-err')
    sev.textContent = isWarn ? 'WARN' : 'ERROR'
    const msg = document.createElement('span')
    msg.textContent = d.message || String(d)
    const loc = document.createElement('span')
    loc.className = 'diag-loc'
    loc.textContent = d.line ? `Ln ${d.line}${d.column ? `, Col ${d.column}` : ''}` : ''
    main.append(sev, msg, loc)
    main.onclick = () => d.line && actions.jumpToLine(d.line, d.column || 1)
    row.append(main)
    host.append(row)
  }
}

function renderOutput(host, state) {
  const run = state.lastRun
  if (!run) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Press Run (Ctrl+Enter) or Pre-Flight (Ctrl+Shift+Enter) to execute the active script.'
    host.append(empty)
    return
  }

  const metaBar = document.createElement('div')
  metaBar.className = 'ide-card-actions'
  metaBar.style.marginBottom = '8px'

  const statusChip = document.createElement('span')
  statusChip.className = 'chip ' + (run.ok ? 'chip-ok' : 'chip-err')
  statusChip.textContent = run.ok ? `OK · ${run.durationMs || 0} ms` : `FAILED · ${run.durationMs || 0} ms`
  metaBar.append(statusChip)

  if (run.steps) {
    const sc = document.createElement('span')
    sc.className = 'chip'
    sc.textContent = `${run.steps} steps`
    metaBar.append(sc)
  }
  if (run.snapshotId) {
    const sn = document.createElement('span')
    sn.className = 'chip chip-ok'
    sn.textContent = `Snapshot: ${run.snapshotId}`
    metaBar.append(sn)
  }
  if (run.lowered) {
    const lw = document.createElement('span')
    lw.className = 'chip'
    lw.textContent = 'Lowered locally (0 cloud calls)'
    metaBar.append(lw)
  }
  host.append(metaBar)

  if (run.output) {
    const pre = document.createElement('pre')
    pre.className = 'output-pre'
    pre.textContent = run.output
    host.append(pre)
  }
  if (run.stderr) {
    const pre = document.createElement('pre')
    pre.className = 'output-pre output-err'
    pre.textContent = run.stderr
    host.append(pre)
  }
  if (run.error) {
    const errBox = document.createElement('pre')
    errBox.className = 'output-pre output-err'
    errBox.textContent = failureOutput(run.error)
    host.append(errBox)
  }

  if (Array.isArray(run.previews) && run.previews.length) {
    for (const pv of run.previews) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      card.style.marginTop = '10px'
      const title = document.createElement('div')
      title.className = 'ide-card-title'
      title.textContent = `Generated Output Preview: ${pv.path}`
      const iframe = document.createElement('iframe')
      iframe.setAttribute('sandbox', '')
      iframe.style.width = '100%'
      iframe.style.height = '220px'
      iframe.style.border = '1px solid var(--border)'
      iframe.style.background = '#ffffff'
      iframe.srcdoc = pv.content || ''
      card.append(title, iframe)
      host.append(card)
    }
  }
}

function renderPreflight(host, state, actions) {
  const pf = state.lastPreflight
  if (!pf) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Click Pre-Flight to simulate this workflow safely and inspect every file read, created, overwritten, or sandbox violation before writing to disk.'
    host.append(empty)
    return
  }

  if (pf.error) {
    const err = document.createElement('pre')
    err.className = 'output-pre output-err'
    err.textContent = String(pf.error)
    host.append(err)
    return
  }

  const rep = pf.preflight || pf
  const violations = rep.violations || []
  const warnings = rep.warnings || []
  const reads = rep.filesRead || []
  const created = rep.filesCreated || []
  const overwritten = rep.filesOverwritten || []
  const catalog = rep.catalogWrites || rep.catalogMutations || []

  const header = document.createElement('div')
  header.className = 'preflight-header'
  const left = document.createElement('div')
  left.className = 'ide-card-actions'
  const badge = document.createElement('span')
  badge.className = 'chip ' + (violations.length ? 'chip-err' : 'chip-ok')
  badge.textContent = violations.length ? `BLOCKED · ${violations.length} violation(s)` : 'SAFE TO RUN'
  const summary = document.createElement('span')
  summary.className = 'muted-note'
  summary.style.margin = '0'
  summary.textContent = `${reads.length} read · ${created.length} create · ${overwritten.length} overwrite · ${catalog.length} catalog`
  left.append(badge, summary)

  const approveBtn = document.createElement('button')
  approveBtn.type = 'button'
  approveBtn.className = 'action-btn action-success'
  approveBtn.textContent = 'Approve & Run Now'
  approveBtn.disabled = violations.length > 0
  approveBtn.onclick = actions.runActive
  header.append(left, approveBtn)
  host.append(header)

  if (violations.length) {
    const vBox = document.createElement('div')
    vBox.className = 'output-err'
    vBox.style.marginBottom = '8px'
    vBox.textContent = violations.map((v) => `• ${v}`).join('\n')
    host.append(vBox)
  }
  if (warnings.length) {
    const wBox = document.createElement('div')
    wBox.className = 'ide-card'
    wBox.style.marginBottom = '8px'
    wBox.textContent = warnings.map((w) => `⚠ ${w}`).join('\n')
    host.append(wBox)
  }

  const grid = document.createElement('div')
  grid.className = 'preflight-grid'
  const addBucket = (title, items, tone) => {
    const card = document.createElement('div')
    card.className = 'ide-card'
    const h = document.createElement('div')
    h.className = 'ide-card-title'
    h.innerHTML = ''
    const c = document.createElement('span')
    c.className = 'chip ' + tone
    c.textContent = `${title} (${items.length})`
    h.append(c)
    card.append(h)
    if (!items.length) {
      const none = document.createElement('div')
      none.className = 'muted-note'
      none.textContent = 'None'
      card.append(none)
    } else {
      for (const it of items) {
        const line = document.createElement('div')
        line.style.fontFamily = 'var(--font-mono)'
        line.style.fontSize = '11.5px'
        line.style.marginTop = '3px'
        line.textContent = typeof it === 'string' ? it : `${it.path || it.target || JSON.stringify(it)}`
        card.append(line)
      }
    }
    grid.append(card)
  }

  addBucket('Files Read', reads, '')
  addBucket('Files Created', created, 'chip-ok')
  addBucket('Files Overwritten', overwritten, overwritten.length ? 'chip-warn' : '')
  addBucket('Catalog Mutations', catalog, '')
  host.append(grid)
}

function renderTimeline(host, state) {
  const steps = state.lastRun?.explainSteps || []
  if (!steps.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Run a workflow to inspect its step-by-step row-count execution timeline.'
    host.append(empty)
    return
  }
  for (const st of steps) {
    const row = document.createElement('div')
    row.className = 'timeline-bar'
    const ln = document.createElement('span')
    ln.className = 'chip'
    ln.textContent = `Ln ${st.line || '?'}`
    const op = document.createElement('span')
    op.style.flex = '1'
    op.textContent = st.statement || st.summary || st.action || JSON.stringify(st)
    const rows = document.createElement('span')
    rows.className = 'chip chip-ok'
    rows.textContent = st.rows !== undefined ? `${st.rows} rows` : `${st.durationMs || 0} ms`
    row.append(ln, op, rows)
    host.append(row)
  }
}

function renderStreams(host, state, actions) {
  const streams = state.streams || []
  const traces = state.lastRun?.traces || []
  const usage = state.lastRun?.usage

  if (usage) {
    const u = document.createElement('div')
    u.className = 'ide-card'
    u.textContent = usageLine(usage)
    host.append(u)
  }

  if (streams.length) {
    for (const s of streams) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      const t = document.createElement('div')
      t.className = 'ide-card-title'
      t.textContent = `${s.id} · ${s.state} (${streamElapsed(s)})`
      const sub = document.createElement('div')
      sub.className = 'ide-card-desc'
      sub.textContent = `${streamSubtitle(s)} — ${streamSummary(s)}`
      card.append(t, sub)
      if (streamCanStop(s)) {
        const stopBtn = document.createElement('button')
        stopBtn.type = 'button'
        stopBtn.className = 'action-btn action-danger'
        stopBtn.textContent = 'Stop Stream'
        stopBtn.onclick = () => actions.stopStream(s.id)
        card.append(stopBtn)
      }
      host.append(card)
    }
  }

  if (traces.length) {
    const pre = document.createElement('pre')
    pre.className = 'output-pre'
    pre.textContent = traces.map((t) => `[Ln ${t.line || '?'}] ${t.kind || t.action || 'step'}: ${t.message || t.detail || JSON.stringify(t)}`).join('\n')
    host.append(pre)
  } else if (!streams.length && !usage) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No active streams or trace events yet.'
    host.append(empty)
  }
}

// ---- Right Auxiliary Panel ----

export function renderAuxPanel({ tab, host, state, actions }) {
  host.replaceChildren()
  if (tab === 'chat') renderChatRefine(host, state, actions)
  else if (tab === 'plan') renderPlanView(host, state, actions)
  else if (tab === 'intent') renderIntentGraphView(host, state, actions)
}

function renderChatRefine(host, state, actions) {
  const pane = document.createElement('div')
  pane.className = 'aux-pane'

  const history = document.createElement('div')
  history.className = 'chat-history'

  const messages = state.chatMessages || []
  if (!messages.length) {
    const intro = document.createElement('div')
    intro.className = 'chat-msg assistant'
    intro.textContent = 'Ask me in plain English to edit or extend your active workflow. All refinements run 100% locally with zero cloud tokens.'
    history.append(intro)
  } else {
    for (const m of messages) {
      const box = document.createElement('div')
      box.className = `chat-msg ${m.role}`
      const text = document.createElement('div')
      text.textContent = m.text
      box.append(text)
      if (m.diff) {
        const pre = document.createElement('pre')
        pre.className = 'diff-pre'
        pre.textContent = m.diff
        box.append(pre)
      }
      if (m.refined) {
        const bar = document.createElement('div')
        bar.className = 'ide-card-actions'
        const apply = document.createElement('button')
        apply.type = 'button'
        apply.className = 'action-btn action-primary'
        apply.textContent = 'Apply to Editor'
        apply.onclick = () => actions.applyRefined(m.refined, false)
        const applyRun = document.createElement('button')
        applyRun.type = 'button'
        applyRun.className = 'action-btn action-success'
        applyRun.textContent = 'Apply & Run'
        applyRun.onclick = () => actions.applyRefined(m.refined, true)
        bar.append(apply, applyRun)
        box.append(bar)
      }
      history.append(box)
    }
  }

  const composer = document.createElement('div')
  composer.className = 'chat-composer'

  const chips = document.createElement('div')
  chips.className = 'starter-chips'
  for (const prompt of ['Sort descending', 'Keep top 10', 'Export HTML report', 'Remove duplicates']) {
    const c = document.createElement('button')
    c.type = 'button'
    c.className = 'starter-chip'
    c.textContent = prompt
    c.onclick = () => actions.sendChatRefine(prompt)
    chips.append(c)
  }

  const ta = document.createElement('textarea')
  ta.placeholder = 'Refine workflow (e.g. "only keep West region and save as report.html")…'
  ta.onkeydown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault()
      if (ta.value.trim()) actions.sendChatRefine(ta.value.trim())
    }
  }

  const sendRow = document.createElement('div')
  sendRow.className = 'ide-card-actions'
  sendRow.style.justifyContent = 'space-between'
  const hint = document.createElement('span')
  hint.className = 'muted-note'
  hint.style.margin = '0'
  hint.textContent = 'Ctrl+Enter to send'
  const sendBtn = document.createElement('button')
  sendBtn.type = 'button'
  sendBtn.className = 'action-btn action-primary'
  sendBtn.textContent = state.chatBusy ? 'Refining…' : 'Refine Script'
  sendBtn.disabled = Boolean(state.chatBusy)
  sendBtn.onclick = () => {
    if (ta.value.trim()) actions.sendChatRefine(ta.value.trim())
  }
  sendRow.append(hint, sendBtn)

  composer.append(chips, ta, sendRow)
  pane.append(history, composer)
  host.append(pane)
}

function renderPlanView(host, state, actions) {
  const pane = document.createElement('div')
  pane.className = 'aux-pane'

  const topBar = document.createElement('div')
  topBar.className = 'ide-card-actions'
  const planBtn = document.createElement('button')
  planBtn.type = 'button'
  planBtn.className = 'action-btn action-primary'
  planBtn.textContent = 'Build Who/What/Where/How Plan'
  planBtn.onclick = actions.buildPlan
  topBar.append(planBtn)
  pane.append(topBar)

  const summary = summarizePlanBrief(state.plan)
  if (!summary) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Write plain English in the editor and click Build Plan for a 0.0s interactive Who/What/Where/How brief.'
    pane.append(empty)
    host.append(pane)
    return
  }

  const card = document.createElement('div')
  card.className = 'ide-card'
  const rows = [
    ['WHO (Inputs)', summary.whoLabel],
    ['WHAT (Actions)', summary.whatLabel],
    ['WHERE (Outputs)', summary.whereLabel],
    ['HOW (Lifecycle)', summary.howLabel],
  ]
  for (const [k, v] of rows) {
    const r = document.createElement('div')
    r.style.marginBottom = '5px'
    r.innerHTML = `<strong style="font-size:11px;color:var(--text-muted)"></strong><div style="font-size:12px"></div>`
    r.querySelector('strong').textContent = k
    r.querySelector('div').textContent = v
    card.append(r)
  }
  pane.append(card)

  if (summary.questions.length) {
    const qForm = document.createElement('div')
    qForm.className = 'ide-card'
    const answers = {}
    for (const q of summary.questions) {
      const lbl = document.createElement('label')
      lbl.className = 'field-label'
      lbl.textContent = q.prompt || q.question || q.id
      const inp = document.createElement('input')
      inp.className = 'ide-input'
      inp.placeholder = q.default || (q.choices ? q.choices.join(' / ') : 'Your answer…')
      inp.oninput = () => { answers[q.id] = inp.value }
      qForm.append(lbl, inp)
    }
    const applyBtn = document.createElement('button')
    applyBtn.type = 'button'
    applyBtn.className = 'action-btn action-primary'
    applyBtn.style.marginTop = '8px'
    applyBtn.textContent = 'Apply Answers to Script'
    applyBtn.onclick = () => actions.applyPlanAnswers(answers)
    qForm.append(applyBtn)
    pane.append(qForm)
  }

  if (summary.bookNudge) {
    const nudge = document.createElement('div')
    nudge.className = 'ide-card'
    const title = document.createElement('div')
    title.className = 'ide-card-title'
    title.textContent = 'Modular Split Recommended'
    const desc = document.createElement('div')
    desc.className = 'ide-card-desc'
    desc.textContent = summary.bookNudge.reason || 'This script combines multiple independent jobs and can be split into clean modular .sos files.'
    const splitBtn = document.createElement('button')
    splitBtn.type = 'button'
    splitBtn.className = 'action-btn action-primary'
    splitBtn.textContent = 'Split into Modular Files'
    splitBtn.onclick = actions.splitBookScript
    nudge.append(title, desc, splitBtn)
    pane.append(nudge)
  }

  host.append(pane)
}

function renderIntentGraphView(host, state, actions) {
  const pane = document.createElement('div')
  pane.className = 'aux-pane'

  const topBar = document.createElement('div')
  topBar.className = 'ide-card-actions'
  const analyzeBtn = document.createElement('button')
  analyzeBtn.type = 'button'
  analyzeBtn.className = 'action-btn action-primary'
  analyzeBtn.textContent = state.analyzing ? 'Analyzing…' : 'Analyze Intent Graph'
  analyzeBtn.disabled = Boolean(state.analyzing)
  analyzeBtn.onclick = actions.analyzeActive
  topBar.append(analyzeBtn)
  pane.append(topBar)

  const normalized = normalizeIntentPayload(state.analysis)
  if (!normalized) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Click Analyze to inspect the Pass-1 IntentGraph, provenance badges, and canonical lowered SysOneScript.'
    pane.append(empty)
    host.append(pane)
    return
  }

  const { graph, summary } = normalized
  const sumCard = document.createElement('div')
  sumCard.className = 'ide-card'
  sumCard.innerHTML = `<div class="ide-card-title"></div><div class="ide-card-desc"></div>`
  sumCard.querySelector('.ide-card-title').textContent = `${summary.settled}/${summary.total_steps} steps settled · ${summary.zero_neural ? '0.0s Pass-1' : 'Pass-2 Assisted'}`
  sumCard.querySelector('.ide-card-desc').textContent = `Lifecycle: ${summary.envelope?.lifecycle || 'one_shot'} · Surface: ${summary.envelope?.surface || 'console'} · Entities: ${summary.entities}`
  pane.append(sumCard)

  const steps = intentGraphSteps(graph)
  for (const st of steps) {
    const card = document.createElement('div')
    card.className = 'ide-card'
    const head = document.createElement('div')
    head.className = 'ide-card-actions'
    head.style.marginBottom = '4px'

    const badge = intentStatusBadge(st.status)
    const sb = document.createElement('span')
    sb.className = 'chip ' + (st.status === 'settled' ? 'chip-ok' : 'chip-warn')
    sb.textContent = badge.label
    head.append(sb)

    const pb = intentPlannerBadge(st.trace)
    if (pb) {
      const pSpan = document.createElement('span')
      pSpan.className = 'chip'
      pSpan.textContent = pb.label
      head.append(pSpan)
    }
    if (st.line) {
      const lSpan = document.createElement('span')
      lSpan.className = 'diag-loc'
      lSpan.textContent = `Ln ${st.line}`
      head.append(lSpan)
    }

    const body = document.createElement('div')
    body.style.fontFamily = 'var(--font-mono)'
    body.style.fontSize = '11.5px'
    body.textContent = st.canonical || st.raw || st.id

    const rels = intentNodeRelations(graph, st.id)
    const matches = intentNodeMatches(st)
    card.append(head, body)
    if (rels.length || matches.length) {
      const meta = document.createElement('div')
      meta.className = 'muted-note'
      meta.textContent = [...rels.map((r) => `${r.kind} ${r.label}`), ...matches.map((m) => m.concept || m.phrase)].join(' · ')
      card.append(meta)
    }
    pane.append(card)
  }

  const entities = intentGraphEntities(graph)
  if (entities.length) {
    const entCard = document.createElement('div')
    entCard.className = 'ide-card'
    const t = document.createElement('div')
    t.className = 'ide-card-title'
    t.textContent = `Entities (${entities.length})`
    const d = document.createElement('div')
    d.className = 'ide-card-desc'
    d.textContent = entities.map((e) => e.slots?.name || e.id).join(', ')
    entCard.append(t, d)
    pane.append(entCard)
  }

  if (state.analysis?.analysis?.canonical) {
    const canCard = document.createElement('div')
    canCard.className = 'ide-card'
    const t = document.createElement('div')
    t.className = 'ide-card-title'
    t.textContent = 'Canonical Lowered SysOneScript'
    const pre = document.createElement('pre')
    pre.className = 'diff-pre'
    pre.textContent = state.analysis.analysis.canonical
    const useBtn = document.createElement('button')
    useBtn.type = 'button'
    useBtn.className = 'action-btn action-primary'
    useBtn.textContent = 'Replace Editor with Canonical'
    useBtn.onclick = () => actions.applyRefined(state.analysis.analysis.canonical, false)
    canCard.append(t, pre, useBtn)
    pane.append(canCard)
  }

  host.append(pane)
}
