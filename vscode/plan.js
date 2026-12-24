'use strict'

const CUSTOM_ANSWER_VALUE = '__sysonescript_custom_answer__'

function actionableQuestions(brief) {
  if (!brief || !Array.isArray(brief.questions)) return []
  return brief.questions.filter(q => q && q.id !== 'how.split_files')
}

function buildQuestionQuickPickItems(question) {
  const items = []
  const suggestions = Array.isArray(question?.suggestions) ? question.suggestions : []
  for (let i = 0; i < suggestions.length; i++) {
    const s = String(suggestions[i])
    const isDefault = question?.default ? s === question.default : i === 0
    items.push({
      label: s,
      description: isDefault ? 'Recommended' : '',
      value: s,
    })
  }
  items.push({
    label: '$(edit) Type a custom answer…',
    description: 'Enter your own rule or filename',
    value: CUSTOM_ANSWER_VALUE,
  })
  return items
}

function formatPlanSummary(brief) {
  if (!brief || typeof brief !== 'object') return 'No planning brief returned.'
  const lines = []
  lines.push("Let's plan what you're doing — SysOneScript Planner (0.0s, zero cloud calls)")
  if (brief.summary) lines.push(`Summary: ${brief.summary}`)

  const inputs = Array.isArray(brief.who?.inputs) ? brief.who.inputs : []
  const avail = Array.isArray(brief.who?.available_files) ? brief.who.available_files : []
  const whoText = inputs.length
    ? inputs.map(f => (f.columns?.length ? `${f.path} (${f.columns.join(', ')})` : f.path)).join(', ')
    : `${avail.length} file(s) in workspace`
  lines.push(`  WHO   : ${whoText}`)

  const vague = Array.isArray(brief.what?.vague_phrases) ? brief.what.vague_phrases : []
  const actions = Array.isArray(brief.what?.actions) ? brief.what.actions : []
  const whatText = vague.length ? `needs clarification (${vague.join(', ')})` : (actions.join(', ') || 'script')
  lines.push(`  WHAT  : ${whatText}`)

  const outs = Array.isArray(brief.where?.outputs) ? brief.where.outputs : []
  let whereText = outs.length ? outs.join(', ') : 'console / unspecified'
  if (brief.where?.overwrite_risk) whereText = 'in-place overwrite risk'
  else if (brief.where?.external_delivery) whereText = `${brief.where.external_delivery} (needs local export)`
  lines.push(`  WHERE : ${whereText}`)

  const howText = `${brief.how?.lifecycle || 'one_shot'} · ${(brief.how?.shape || 'single_script').replace(/_/g, ' ')}`
  lines.push(`  HOW   : ${howText}`)

  if (brief.book_nudge?.triggered) {
    lines.push('')
    lines.push(`Book-Style Nudge (${brief.book_nudge.job_count} separate jobs):`)
    if (brief.book_nudge.reason) lines.push(`  ${brief.book_nudge.reason}`)
    for (const sf of brief.book_nudge.suggested_files || []) {
      const reads = sf.reads?.length ? ` reads=[${sf.reads.join(', ')}]` : ''
      const writes = sf.writes?.length ? ` writes=[${sf.writes.join(', ')}]` : ''
      lines.push(`  - ${sf.filename} (${sf.role}): ${sf.title}${reads}${writes}`)
    }
  }

  const qs = actionableQuestions(brief)
  if (qs.length) {
    lines.push('')
    lines.push(`Clarification Questions (${qs.length}):`)
    for (const q of qs) {
      lines.push(`  [${String(q.dimension || 'plan').toUpperCase()}] ${q.prompt}`)
    }
  }
  return lines.join('\n')
}

function formatIntentGraphReport(graphPayload, planBrief) {
  const lines = []
  if (planBrief) {
    lines.push(formatPlanSummary(planBrief))
    lines.push('')
  }
  const summary = graphPayload?.intentSummary || graphPayload?.summary || {}
  const graph = graphPayload?.intentGraph || graphPayload?.graph || {}
  const env = summary.envelope || {}
  lines.push('IntentGraph Summary:')
  lines.push(`  Lifecycle : ${env.lifecycle || 'one_shot'}${env.bound ? ` (${env.bound})` : ''}`)
  lines.push(`  Surface   : ${env.surface || 'silent'}`)
  lines.push(`  Steps     : ${summary.settled || 0}/${summary.total_steps || 0} settled`)
  lines.push(`  Pass 2    : ${summary.needs_neural ? 'local neural fallback needed' : '0.0s · zero GGUF'}`)
  const nodes = Array.isArray(graph.nodes) ? graph.nodes.filter(n => n.kind === 'step' || n.kind === 'modifier') : []
  if (nodes.length) {
    lines.push('')
    lines.push(`Program Nodes (${nodes.length}):`)
    for (const n of nodes) {
      const stage = n.trace?.stage ? ` [${n.trace.stage}]` : ''
      lines.push(`  L${n.line || 0} ${n.role || n.kind} (${n.status || 'unknown'})${stage}`)
      if (Array.isArray(n.lowering) && n.lowering.length) {
        for (const l of n.lowering) lines.push(`    -> ${l}`)
      }
      if (n.message && n.status !== 'settled') {
        lines.push(`    ! ${n.message}`)
      }
    }
  }
  return lines.join('\n')
}

function isValidConnectorName(name) {
  return /^[a-z][a-z0-9_-]{0,47}$/.test(String(name || '').trim())
}

function buildDryRunArgs(scriptRelativePath, scriptArgs = []) {
  const args = ['run', '--dry-run', scriptRelativePath]
  if (Array.isArray(scriptArgs) && scriptArgs.length > 0) {
    args.push('--', ...scriptArgs)
  }
  return args
}

function buildRefineArgs(scriptRelativePath, instruction, options = {}) {
  const args = ['refine', scriptRelativePath, String(instruction || '').trim()]
  if (options.dryRun) args.push('--dry-run')
  if (options.apply) args.push('--apply')
  return args
}

function buildConnectorAddArgs(name, specSource, options = {}) {
  const args = ['connector', 'add', String(name || '').trim(), String(specSource || '').trim()]
  if (options.baseUrl && String(options.baseUrl).trim()) {
    args.push('--base-url', String(options.baseUrl).trim())
  }
  if (options.secret && String(options.secret).trim()) {
    args.push('--secret', String(options.secret).trim())
  }
  return args
}

module.exports = {
  CUSTOM_ANSWER_VALUE,
  actionableQuestions,
  buildQuestionQuickPickItems,
  formatPlanSummary,
  formatIntentGraphReport,
  isValidConnectorName,
  buildDryRunArgs,
  buildRefineArgs,
  buildConnectorAddArgs,
}

