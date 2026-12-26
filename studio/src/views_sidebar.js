// Renders the 5 VS Code Primary Sidebar views:
// 1. Explorer (File Tree + Auto-Discovered Data + 1-Click Suggested Workflows)
// 2. Catalog (.sos/catalog/ tables)
// 3. DAG (Interactive Workspace Pipeline SVG)
// 4. Recipes & Connectors (OpenAPI + Recipe Scaffolder + Vocabulary Search)
// 5. Safety & Ops (Sandbox Policy + Rollback Snapshots + Local Daemon)

import { isPreviewableDataPath } from './workbench_tabs.js'
import { searchEntries, entrySignature } from './vocabulary.js'

const VIEW_TITLES = {
  explorer: 'EXPLORER',
  catalog: 'DATA CATALOG',
  dag: 'PIPELINE DAG',
  recipes: 'CONNECTORS & RECIPES',
  safety: 'SAFETY, SNAPSHOTS & OPS',
}

export function renderSidebarView({ view, titleEl, actionsEl, contentEl, state, actions }) {
  titleEl.textContent = VIEW_TITLES[view] || 'EXPLORER'
  actionsEl.replaceChildren()
  contentEl.replaceChildren()

  if (view === 'explorer') {
    addHeaderAction(actionsEl, '+ File', 'Create new .sos file', actions.newProjectFile)
    addHeaderAction(actionsEl, '↻', 'Refresh workspace & discovery', actions.refreshWorkspace)
    renderExplorer(contentEl, state, actions)
  } else if (view === 'catalog') {
    addHeaderAction(actionsEl, '↻', 'Refresh catalog tables', actions.refreshCatalog)
    renderCatalog(contentEl, state, actions)
  } else if (view === 'dag') {
    addHeaderAction(actionsEl, '↻', 'Rebuild workspace DAG', actions.refreshDAG)
    renderDAG(contentEl, state, actions)
  } else if (view === 'recipes') {
    addHeaderAction(actionsEl, '↻', 'Refresh connectors & vocabulary', actions.refreshRecipes)
    renderRecipes(contentEl, state, actions)
  } else if (view === 'safety') {
    addHeaderAction(actionsEl, '↻', 'Refresh safety & snapshots', actions.refreshSafety)
    renderSafety(contentEl, state, actions)
  }
}

function addHeaderAction(parent, label, title, onClick) {
  const btn = document.createElement('button')
  btn.type = 'button'
  btn.className = 'mini-icon-btn'
  btn.textContent = label
  btn.title = title
  btn.onclick = onClick
  parent.append(btn)
}

function makeSection(title, badgeText = '') {
  const sec = document.createElement('div')
  sec.className = 'sb-section'
  const head = document.createElement('div')
  head.className = 'sb-section-head'
  const left = document.createElement('span')
  left.textContent = title
  head.append(left)
  if (badgeText) {
    const b = document.createElement('span')
    b.className = 'tab-badge'
    b.textContent = badgeText
    head.append(b)
  }
  const body = document.createElement('div')
  body.className = 'sb-section-body'
  sec.append(head, body)
  return { sec, body }
}

function renderExplorer(host, state, actions) {
  const activePath = state.activeTab?.path || ''

  // 1. Workspace Files
  const files = state.projectFiles || []
  const fileSec = makeSection('Workspace Files', String(files.filter((f) => !f.directory).length))
  if (!files.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No project files yet. Click "+ File" or pick an Example.'
    fileSec.body.append(empty)
  } else {
    const list = document.createElement('div')
    list.className = 'tree-list'
    for (const f of files) {
      const depth = f.path.split('/').length - 1
      if (f.directory) {
        const div = document.createElement('div')
        div.className = 'tree-folder'
        div.style.paddingLeft = `${6 + depth * 12}px`
        div.textContent = `▾ ${f.path.split('/').pop()}`
        list.append(div)
        continue
      }
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'tree-row' + (f.path === activePath ? ' active' : '')
      btn.style.paddingLeft = `${8 + depth * 12}px`
      btn.title = f.path

      const name = f.path.split('/').pop()
      const ext = name.includes('.') ? name.split('.').pop().toLowerCase() : 'txt'
      const isData = isPreviewableDataPath(f.path)

      const pill = document.createElement('span')
      pill.className = 'file-ext-pill ' + (ext === 'sos' ? 'sos' : isData ? 'data' : '')
      pill.textContent = ext.slice(0, 4)

      const label = document.createElement('span')
      label.className = 'tree-name'
      label.textContent = name

      btn.append(pill, label)
      btn.onclick = () => isData ? actions.openPreview(f.path) : actions.openFile(f.path)
      list.append(btn)
    }
    fileSec.body.append(list)
  }
  host.append(fileSec.sec)

  // 2. Auto-Discovered Data Files
  const discFiles = state.discovery?.files || []
  const dataSec = makeSection('Discovered Data', String(discFiles.length))
  if (!discFiles.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Drop CSV, XLSX, JSON, MBOX, ICS, DOCX, or PDF files into this folder to auto-discover schemas.'
    dataSec.body.append(empty)
  } else {
    const list = document.createElement('div')
    list.className = 'tree-list'
    for (const df of discFiles) {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'tree-row' + (df.path === activePath ? ' active' : '')
      btn.title = df.columns?.length ? `${df.path}\nColumns: ${df.columns.join(', ')}` : df.path

      const pill = document.createElement('span')
      pill.className = 'file-ext-pill data'
      pill.textContent = df.format.slice(0, 4)

      const label = document.createElement('span')
      label.className = 'tree-name'
      label.textContent = df.name

      const meta = document.createElement('span')
      meta.className = 'tree-meta'
      meta.textContent = df.rowCount ? `${df.rowCount}r` : df.format

      btn.append(pill, label, meta)
      btn.onclick = () => actions.openPreview(df.path)
      list.append(btn)
    }
    dataSec.body.append(list)
  }
  host.append(dataSec.sec)

  // 3. 1-Click Suggested Workflows
  const suggestions = state.discovery?.suggestions || []
  const sugSec = makeSection('Suggested Workflows', String(suggestions.length))
  if (!suggestions.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'Suggested 1-click workflows appear here when data files are detected.'
    sugSec.body.append(empty)
  } else {
    for (const sg of suggestions) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      const title = document.createElement('div')
      title.className = 'ide-card-title'
      title.textContent = sg.title
      const desc = document.createElement('div')
      desc.className = 'ide-card-desc'
      desc.textContent = sg.description
      const bar = document.createElement('div')
      bar.className = 'ide-card-actions'

      const openBtn = document.createElement('button')
      openBtn.type = 'button'
      openBtn.className = 'action-btn action-primary'
      openBtn.textContent = 'Open Workflow'
      openBtn.onclick = () => actions.openSuggestedWorkflow(sg)
      bar.append(openBtn)

      if (sg.files?.length) {
        const prevBtn = document.createElement('button')
        prevBtn.type = 'button'
        prevBtn.className = 'action-btn'
        prevBtn.textContent = 'Preview Data'
        prevBtn.onclick = () => actions.openPreview(sg.files[0])
        bar.append(prevBtn)
      }
      card.append(title, desc, bar)
      sugSec.body.append(card)
    }
  }
  host.append(sugSec.sec)
}

function renderCatalog(host, state, actions) {
  const tables = state.catalogTables || []
  const sec = makeSection('Local Tables (.sos/catalog)', String(tables.length))
  if (!tables.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No catalog tables yet. Use `store rows in table "sales"` in any script to persist reusable workspace tables.'
    sec.body.append(empty)
  } else {
    for (const t of tables) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      const title = document.createElement('div')
      title.className = 'ide-card-title'
      title.textContent = t.name
      const desc = document.createElement('div')
      desc.className = 'ide-card-desc'
      desc.textContent = `${t.rowCount || 0} rows${t.keyColumn ? ` · key: ${t.keyColumn}` : ''}`
      const bar = document.createElement('div')
      bar.className = 'ide-card-actions'

      const inspectBtn = document.createElement('button')
      inspectBtn.type = 'button'
      inspectBtn.className = 'action-btn'
      inspectBtn.textContent = 'Preview Rows'
      inspectBtn.onclick = () => actions.inspectCatalogTable(t.name)

      const dropBtn = document.createElement('button')
      dropBtn.type = 'button'
      dropBtn.className = 'action-btn'
      dropBtn.textContent = 'Drop'
      dropBtn.onclick = () => actions.dropCatalogTable(t.name)

      bar.append(inspectBtn, dropBtn)
      card.append(title, desc, bar)
      sec.body.append(card)
    }
  }
  host.append(sec.sec)
}

function renderDAG(host, state, actions) {
  const dag = state.dag || { nodes: [], edges: [] }
  const sec = makeSection('Workspace Lineage', `${dag.nodes.length} nodes · ${dag.edges.length} edges`)

  if (!dag.nodes.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No scripts or pipeline links discovered yet.'
    sec.body.append(empty)
    host.append(sec.sec)
    return
  }

  const wrap = document.createElement('div')
  wrap.className = 'dag-svg-wrap'

  const colMap = { data: 0, script: 1, module: 1, catalog: 2 }
  const lanes = [[], [], []]
  for (const n of dag.nodes) lanes[colMap[n.kind] ?? 1].push(n)

  const colW = 148
  const rowH = 44
  const padX = 12
  const padY = 14
  const maxRows = Math.max(1, ...lanes.map((l) => l.length))
  const width = Math.max(240, lanes.filter((l) => l.length).length * colW + padX * 2)
  const height = maxRows * rowH + padY * 2

  const pos = new Map()
  let laneIdx = 0
  for (const lane of lanes) {
    if (!lane.length) continue
    lane.forEach((n, r) => {
      pos.set(n.id, { x: padX + laneIdx * colW, y: padY + r * rowH, node: n })
    })
    laneIdx++
  }

  const ns = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(ns, 'svg')
  svg.setAttribute('width', String(width))
  svg.setAttribute('height', String(height))
  svg.setAttribute('viewBox', `0 0 ${width} ${height}`)

  for (const e of dag.edges) {
    const a = pos.get(e.from)
    const b = pos.get(e.to)
    if (!a || !b) continue
    const line = document.createElementNS(ns, 'line')
    line.setAttribute('x1', String(a.x + 126))
    line.setAttribute('y1', String(a.y + 15))
    line.setAttribute('x2', String(b.x))
    line.setAttribute('y2', String(b.y + 15))
    line.setAttribute('stroke', '#6a737d')
    line.setAttribute('stroke-width', '1.3')
    svg.append(line)
  }

  const fillByKind = { script: '#094771', module: '#264f78', data: '#1e463a', catalog: '#4d3b15' }
  for (const [, p] of pos) {
    const g = document.createElementNS(ns, 'g')
    g.style.cursor = 'pointer'
    const rect = document.createElementNS(ns, 'rect')
    rect.setAttribute('x', String(p.x))
    rect.setAttribute('y', String(p.y))
    rect.setAttribute('width', '126')
    rect.setAttribute('height', '30')
    rect.setAttribute('rx', '4')
    rect.setAttribute('fill', fillByKind[p.node.kind] || '#2d2d2d')
    rect.setAttribute('stroke', '#4a4a4e')

    const text = document.createElementNS(ns, 'text')
    text.setAttribute('x', String(p.x + 7))
    text.setAttribute('y', String(p.y + 19))
    text.setAttribute('fill', '#e6e6e6')
    text.setAttribute('font-size', '11')
    text.setAttribute('font-family', 'ui-monospace, monospace')
    const lbl = p.node.label || p.node.id
    text.textContent = lbl.length > 17 ? lbl.slice(0, 16) + '…' : lbl

    g.append(rect, text)
    g.onclick = () => {
      if (p.node.kind === 'script' || p.node.kind === 'module') {
        if (p.node.path) actions.openFile(p.node.path)
      } else if (p.node.kind === 'data' && p.node.path) {
        actions.openPreview(p.node.path)
      }
    }
    svg.append(g)
  }

  wrap.append(svg)
  sec.body.append(wrap)
  host.append(sec.sec)
}

function renderRecipes(host, state, actions) {
  // 1. OpenAPI Connectors
  const connSec = makeSection('OpenAPI Connectors', String((state.connectors || []).length))
  const nameIn = document.createElement('input')
  nameIn.className = 'ide-input'
  nameIn.placeholder = 'Connector name (e.g. stripe_api)'
  const specIn = document.createElement('textarea')
  specIn.className = 'ide-textarea'
  specIn.style.marginTop = '6px'
  specIn.placeholder = 'Paste OpenAPI JSON/YAML spec…'
  const installBtn = document.createElement('button')
  installBtn.type = 'button'
  installBtn.className = 'action-btn action-primary'
  installBtn.style.marginTop = '6px'
  installBtn.textContent = 'Generate Connector Module'
  installBtn.onclick = () => actions.installConnector({ name: nameIn.value.trim(), spec: specIn.value })
  connSec.body.append(nameIn, specIn, installBtn)

  for (const c of state.connectors || []) {
    const card = document.createElement('div')
    card.className = 'ide-card'
    card.style.marginTop = '8px'
    card.innerHTML = `<div class="ide-card-title"></div><div class="ide-card-desc"></div>`
    card.querySelector('.ide-card-title').textContent = c.name || c.modulePath
    card.querySelector('.ide-card-desc').textContent = `${c.actionCount || 0} actions · ${c.baseUrl || c.modulePath}`
    connSec.body.append(card)
  }
  host.append(connSec.sec)

  // 2. Recipe Scaffolder
  const recSec = makeSection('Scaffold Reusable Recipe')
  const pkgIn = document.createElement('input')
  pkgIn.className = 'ide-input'
  pkgIn.placeholder = 'Package name (e.g. finance_ops)'
  const actIn = document.createElement('input')
  actIn.className = 'ide-input'
  actIn.style.marginTop = '6px'
  actIn.placeholder = 'Action name (e.g. clean_ledger)'
  const scafBtn = document.createElement('button')
  scafBtn.type = 'button'
  scafBtn.className = 'action-btn'
  scafBtn.style.marginTop = '6px'
  scafBtn.textContent = 'Create Recipe Module'
  scafBtn.onclick = () => actions.scaffoldRecipe({ packageName: pkgIn.value.trim(), actionName: actIn.value.trim() })
  recSec.body.append(pkgIn, actIn, scafBtn)
  host.append(recSec.sec)

  // 3. Vocabulary Explorer
  const vocabSec = makeSection('Language Vocabulary', String(state.vocabulary?.entries?.length || 0))
  const vSearch = document.createElement('input')
  vSearch.className = 'ide-input'
  vSearch.placeholder = 'Search built-in verbs & modules…'
  const vList = document.createElement('div')
  vList.style.marginTop = '6px'

  const renderVocabList = () => {
    vList.replaceChildren()
    const entries = state.vocabulary?.entries || []
    const hits = vSearch.value.trim() ? searchEntries(entries, vSearch.value.trim()) : entries.slice(0, 20)
    if (!hits.length) {
      const empty = document.createElement('div')
      empty.className = 'muted-note'
      empty.textContent = entries.length ? 'No matching entries.' : 'Open a .sos file to load vocabulary.'
      vList.append(empty)
      return
    }
    for (const e of hits.slice(0, 24)) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      const t = document.createElement('div')
      t.className = 'ide-card-title'
      t.textContent = entrySignature(e) || e.name
      const d = document.createElement('div')
      d.className = 'ide-card-desc'
      d.textContent = e.summary || e.library
      card.append(t, d)
      vList.append(card)
    }
  }
  vSearch.oninput = renderVocabList
  vocabSec.body.append(vSearch, vList)
  renderVocabList()
  host.append(vocabSec.sec)
}

function renderSafety(host, state, actions) {
  const sb = state.sandbox || { readOnly: false, autoSnapshot: true, denyNetwork: false, allowedWriteDirs: [] }

  // 1. Sandbox Policy
  const sbSec = makeSection('Workspace Sandbox Policy')
  const makeToggle = (label, checked, onChange) => {
    const row = document.createElement('label')
    row.className = 'toggle-row'
    const span = document.createElement('span')
    span.textContent = label
    const cb = document.createElement('input')
    cb.type = 'checkbox'
    cb.checked = Boolean(checked)
    cb.onchange = () => onChange(cb.checked)
    row.append(span, cb)
    return row
  }

  sbSec.body.append(
    makeToggle('Auto-Snapshot before Run', sb.autoSnapshot, (v) => actions.updateSandbox({ ...sb, autoSnapshot: v })),
    makeToggle('Read-Only Mode (block all writes)', sb.readOnly, (v) => actions.updateSandbox({ ...sb, readOnly: v })),
    makeToggle('Deny Outbound Network (HTTP)', sb.denyNetwork, (v) => actions.updateSandbox({ ...sb, denyNetwork: v })),
  )

  const dirsLabel = document.createElement('label')
  dirsLabel.className = 'field-label'
  dirsLabel.textContent = 'Allowed Write Directories (comma-separated)'
  const dirsInput = document.createElement('input')
  dirsInput.className = 'ide-input'
  dirsInput.value = (sb.allowedWriteDirs || []).join(', ')
  dirsInput.placeholder = 'e.g. out, reports'
  const saveDirsBtn = document.createElement('button')
  saveDirsBtn.type = 'button'
  saveDirsBtn.className = 'action-btn'
  saveDirsBtn.style.marginTop = '6px'
  saveDirsBtn.textContent = 'Save Write Scope'
  saveDirsBtn.onclick = () => {
    const dirs = dirsInput.value.split(',').map((s) => s.trim()).filter(Boolean)
    actions.updateSandbox({ ...sb, allowedWriteDirs: dirs })
  }
  sbSec.body.append(dirsLabel, dirsInput, saveDirsBtn)
  host.append(sbSec.sec)

  // 2. Snapshots & Rollback
  const snaps = state.snapshots || []
  const snapSec = makeSection('Rollback Snapshots', String(snaps.length))
  if (!snaps.length) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No snapshots yet. Runs with Auto-Snapshot ON create instant rollback points here.'
    snapSec.body.append(empty)
  } else {
    for (const sn of snaps.slice(0, 10)) {
      const card = document.createElement('div')
      card.className = 'ide-card'
      const t = document.createElement('div')
      t.className = 'ide-card-title'
      t.textContent = sn.id || sn.ID
      const d = document.createElement('div')
      d.className = 'ide-card-desc'
      d.textContent = sn.createdAt || sn.timestamp || 'Workspace snapshot'
      const rb = document.createElement('button')
      rb.type = 'button'
      rb.className = 'action-btn'
      rb.textContent = 'Rollback Workspace'
      rb.onclick = () => actions.rollbackSnapshot(sn.id || sn.ID)
      card.append(t, d, rb)
      snapSec.body.append(card)
    }
  }
  host.append(snapSec.sec)

  // 3. Local Daemon Schedules
  const jobs = state.daemon?.jobs || []
  const dSec = makeSection('Local Scheduled Jobs', String(jobs.length))
  const tickBtn = document.createElement('button')
  tickBtn.type = 'button'
  tickBtn.className = 'action-btn'
  tickBtn.textContent = 'Run Due Jobs Now'
  tickBtn.onclick = actions.tickDaemon
  dSec.body.append(tickBtn)
  for (const j of jobs) {
    const card = document.createElement('div')
    card.className = 'ide-card'
    card.style.marginTop = '6px'
    const t = document.createElement('div')
    t.className = 'ide-card-title'
    t.textContent = `${j.id} (${j.cron})`
    const d = document.createElement('div')
    d.className = 'ide-card-desc'
    d.textContent = j.script
    card.append(t, d)
    dSec.body.append(card)
  }
  host.append(dSec.sec)
}
