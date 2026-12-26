// Renders inline Rich Data Preview tabs (CSV/XLSX/MBOX/ICS/JSON tables, HTML/SVG/PPTX frames, DOCX/PDF text).

function escapeAttr(s) {
  return String(s ?? '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;')
}

export function renderPreviewTab(host, tab, { onCreateWorkflow, onRefresh }) {
  host.replaceChildren()
  const preview = tab?.preview
  if (!preview) {
    const empty = document.createElement('div')
    empty.className = 'empty-state'
    empty.textContent = 'No preview data loaded.'
    host.append(empty)
    return
  }

  const toolbar = document.createElement('div')
  toolbar.className = 'preview-toolbar'

  const left = document.createElement('div')
  left.className = 'preview-toolbar-left'

  const badge = document.createElement('span')
  badge.className = 'chip chip-ok'
  badge.textContent = (preview.format || preview.kind || 'file').toUpperCase()
  left.append(badge)

  const meta = document.createElement('span')
  meta.className = 'muted-note'
  meta.style.margin = '0'
  if (preview.kind === 'table') {
    const shown = Array.isArray(preview.rows) ? preview.rows.length : 0
    meta.textContent = `${preview.totalRows ?? shown} rows · ${(preview.columns || []).length} cols${preview.truncated ? ` (showing first ${shown})` : ''}`
  } else {
    meta.textContent = `${preview.path} · ${formatBytes(preview.sizeBytes)}`
  }
  left.append(meta)

  let searchInput = null
  if (preview.kind === 'table') {
    searchInput = document.createElement('input')
    searchInput.className = 'preview-search'
    searchInput.type = 'search'
    searchInput.placeholder = 'Filter preview rows…'
    left.append(searchInput)
  }

  const right = document.createElement('div')
  right.className = 'ide-card-actions'

  const writeBtn = document.createElement('button')
  writeBtn.className = 'action-btn action-primary'
  writeBtn.type = 'button'
  writeBtn.textContent = 'Write Workflow for File'
  writeBtn.onclick = () => onCreateWorkflow(preview)
  right.append(writeBtn)

  const refreshBtn = document.createElement('button')
  refreshBtn.className = 'action-btn'
  refreshBtn.type = 'button'
  refreshBtn.textContent = 'Refresh'
  refreshBtn.onclick = () => onRefresh(tab.path)
  right.append(refreshBtn)

  toolbar.append(left, right)
  host.append(toolbar)

  const body = document.createElement('div')
  body.className = 'preview-body'
  host.append(body)

  if (preview.kind === 'table') {
    const columns = Array.isArray(preview.columns) ? preview.columns : []
    const allRows = Array.isArray(preview.rows) ? preview.rows : []
    let sortCol = ''
    let sortAsc = true
    let query = ''

    const renderTable = () => {
      body.replaceChildren()
      if (!columns.length) {
        const empty = document.createElement('div')
        empty.className = 'empty-state'
        empty.textContent = 'Empty table (0 columns).'
        body.append(empty)
        return
      }
      let rows = allRows
      if (query) {
        const q = query.toLowerCase()
        rows = allRows.filter((r) => columns.some((c) => String(r[c] ?? '').toLowerCase().includes(q)))
      }
      if (sortCol) {
        rows = rows.slice().sort((a, b) => {
          const av = a[sortCol] ?? ''
          const bv = b[sortCol] ?? ''
          const an = Number(av)
          const bn = Number(bv)
          if (av !== '' && bv !== '' && Number.isFinite(an) && Number.isFinite(bn)) {
            return sortAsc ? an - bn : bn - an
          }
          return sortAsc ? String(av).localeCompare(String(bv)) : String(bv).localeCompare(String(av))
        })
      }

      const table = document.createElement('table')
      table.className = 'data-table'
      const thead = document.createElement('thead')
      const trh = document.createElement('tr')
      const thIdx = document.createElement('th')
      thIdx.textContent = '#'
      thIdx.style.width = '40px'
      trh.append(thIdx)
      for (const col of columns) {
        const th = document.createElement('th')
        th.textContent = col + (sortCol === col ? (sortAsc ? ' ▲' : ' ▼') : '')
        th.onclick = () => {
          if (sortCol === col) sortAsc = !sortAsc
          else { sortCol = col; sortAsc = true }
          renderTable()
        }
        trh.append(th)
      }
      thead.append(trh)
      table.append(thead)

      const tbody = document.createElement('tbody')
      rows.forEach((row, idx) => {
        const tr = document.createElement('tr')
        const tdIdx = document.createElement('td')
        tdIdx.textContent = String(idx + 1)
        tdIdx.style.color = 'var(--text-muted)'
        tr.append(tdIdx)
        for (const col of columns) {
          const td = document.createElement('td')
          const val = row[col]
          const txt = val === null || val === undefined ? '' : String(val)
          td.textContent = txt
          td.title = txt
          tr.append(td)
        }
        tbody.append(tr)
      })
      table.append(tbody)
      body.append(table)
    }

    if (searchInput) {
      searchInput.oninput = () => {
        query = searchInput.value.trim()
        renderTable()
      }
    }
    renderTable()
    return
  }

  if (preview.kind === 'html') {
    const iframe = document.createElement('iframe')
    iframe.className = 'preview-iframe'
    iframe.setAttribute('sandbox', '')
    iframe.setAttribute('title', escapeAttr(preview.path))
    iframe.srcdoc = preview.html || ''
    body.append(iframe)
    return
  }

  const pre = document.createElement('pre')
  pre.className = 'preview-text'
  pre.textContent = preview.text || '(empty file)'
  body.append(pre)
}

function formatBytes(n) {
  const num = Number(n || 0)
  if (num >= 1048576) return `${(num / 1048576).toFixed(1)} MB`
  if (num >= 1024) return `${(num / 1024).toFixed(1)} KB`
  return `${num} B`
}
