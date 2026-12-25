// VS Code-style Command Palette modal controller (Ctrl+Shift+P).
import { filterPaletteItems } from './workbench_tabs.js'

export function createCommandPalette({ backdrop, input, listEl, getItems }) {
  let visible = false
  let filtered = []
  let selectedIndex = 0

  function render() {
    listEl.replaceChildren()
    if (!filtered.length) {
      const empty = document.createElement('div')
      empty.className = 'empty-state'
      empty.textContent = 'No matching commands or files.'
      listEl.append(empty)
      return
    }
    filtered.forEach((item, idx) => {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'palette-item' + (idx === selectedIndex ? ' selected' : '')
      btn.setAttribute('role', 'option')
      btn.setAttribute('aria-selected', String(idx === selectedIndex))

      const left = document.createElement('span')
      left.textContent = item.category ? `${item.category}: ${item.label}` : item.label

      const right = document.createElement('span')
      right.className = 'palette-item-meta'
      right.textContent = item.shortcut || item.detail || ''

      btn.append(left, right)
      btn.onmouseenter = () => { selectedIndex = idx; updateSelectionClass() }
      btn.onclick = () => execute(idx)
      listEl.append(btn)
    })
  }

  function updateSelectionClass() {
    const nodes = listEl.querySelectorAll('.palette-item')
    nodes.forEach((n, idx) => {
      n.classList.toggle('selected', idx === selectedIndex)
      n.setAttribute('aria-selected', String(idx === selectedIndex))
    })
  }

  function execute(idx) {
    const item = filtered[idx]
    close()
    if (item && typeof item.run === 'function') item.run()
  }

  function open(initialQuery = '') {
    visible = true
    backdrop.hidden = false
    input.value = initialQuery
    selectedIndex = 0
    filtered = filterPaletteItems(getItems(), input.value)
    render()
    input.focus()
    input.select()
  }

  function close() {
    visible = false
    backdrop.hidden = true
  }

  input.addEventListener('input', () => {
    selectedIndex = 0
    filtered = filterPaletteItems(getItems(), input.value)
    render()
  })

  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { e.preventDefault(); close(); return }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (filtered.length) {
        selectedIndex = (selectedIndex + 1) % filtered.length
        updateSelectionClass()
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (filtered.length) {
        selectedIndex = (selectedIndex - 1 + filtered.length) % filtered.length
        updateSelectionClass()
      }
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (filtered.length) execute(selectedIndex)
    }
  })

  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop) close()
  })

  return { open, close, isOpen: () => visible }
}
