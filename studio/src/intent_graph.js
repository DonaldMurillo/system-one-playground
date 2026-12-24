// Pure helpers for normalizing and projecting a SysOneScript IntentGraph
// payload received from `sos/intentGraph` or `/api/analyze`.

export function normalizeIntentPayload(raw) {
  if (!raw || typeof raw !== 'object') return null
  const graph = raw.intentGraph || raw.intent_graph || (raw.version && Array.isArray(raw.nodes) ? raw : null)
  if (!graph || !Array.isArray(graph.nodes)) return null
  const summary = raw.intentSummary || raw.intent_summary || summarizeGraph(graph)
  return { graph, summary }
}

export function summarizeGraph(graph) {
  const nodes = Array.isArray(graph?.nodes) ? graph.nodes : []
  const root = nodes.find((n) => n.kind === 'program') || {}
  const summary = {
    envelope: root.envelope || { lifecycle: 'one_shot', surface: 'silent' },
    total_steps: 0,
    settled: 0,
    unparsed: 0,
    ambiguous: 0,
    needs_info: 0,
    subjective: 0,
    modifiers: 0,
    entities: 0,
    needs_neural: false,
    needs_system_one: false,
    lexicon_matches: 0,
    zero_neural: false,
    open_questions: [],
  }
  for (const n of nodes) {
    if (n.kind === 'entity') { summary.entities++; continue }
    if (Array.isArray(n.matches)) summary.lexicon_matches += n.matches.length
    if (n.kind === 'modifier') {
      summary.modifiers++
      if (n.status === 'needs_info') {
        summary.needs_info++
        if (n.message) summary.open_questions.push(`line ${n.line}: ${n.message}`)
      }
      continue
    }
    if (n.kind !== 'step') continue
    summary.total_steps++
    if (n.status === 'settled') summary.settled++
    else if (n.status === 'unparsed') { summary.unparsed++; summary.needs_neural = true }
    else if (n.status === 'ambiguous') { summary.ambiguous++; summary.needs_system_one = true }
    else if (n.status === 'needs_info') {
      summary.needs_info++
      if (n.message) summary.open_questions.push(`line ${n.line}: ${n.message}`)
    } else if (n.status === 'subjective') {
      summary.subjective++
      summary.needs_system_one = true
    }
  }
  summary.zero_neural = !summary.needs_neural && summary.total_steps > 0
  return summary
}

export function intentGraphSteps(graph) {
  if (!graph || !Array.isArray(graph.nodes)) return []
  return graph.nodes.filter((n) => n.kind === 'step' || n.kind === 'modifier')
}

export function intentGraphEntities(graph) {
  if (!graph || !Array.isArray(graph.nodes)) return []
  return graph.nodes.filter((n) => n.kind === 'entity')
}

export function intentNodeMatches(node) {
  if (!node || !Array.isArray(node.matches)) return []
  return node.matches
    .filter((m) => m && typeof m === 'object' && (m.concept || m.phrase))
    .map((m) => ({
      concept: m.concept || '',
      phrase: m.phrase || '',
      definition: m.definition || '',
    }))
}

export function intentPlannerBadge(trace) {
  if (!trace || !trace.stage) return null
  switch (trace.stage) {
    case 'clause_compiler': return { label: 'clause · 0s', cls: 'ig-stage-clause' }
    case 'lexicon_planner': return { label: 'lexicon · 0s', cls: 'ig-stage-lexicon' }
    case 'domain_planner': return { label: 'domain · 0s', cls: 'ig-stage-domain' }
    case 'multiline_planner': return { label: 'multi-line · 0s', cls: 'ig-stage-multiline' }
    case 'graph_planner': return { label: 'graph · 0s', cls: 'ig-stage-graph' }
    case 'stage1_intent': return { label: 'pass 1 · 0s', cls: 'ig-stage-pass1' }
    case 'canonical': return { label: 'canonical', cls: 'ig-stage-canonical' }
    default:
      return {
        label: trace.engine ? `${trace.stage} (${trace.engine})` : trace.stage,
        cls: 'ig-stage-default',
      }
  }
}

export function intentNodeRelations(graph, nodeId) {
  const edges = Array.isArray(graph?.edges) ? graph.edges : []
  const byId = new Map((graph?.nodes || []).map((n) => [n.id, n]))
  const out = []
  for (const e of edges) {
    if (e.from !== nodeId) continue
    if (e.kind === 'refers_to' || e.kind === 'flows_to' || e.kind === 'shapes') {
      const target = byId.get(e.to)
      const label = target?.slots?.name || target?.id || e.to
      out.push({ kind: e.kind, label: e.label ? `${e.label}:${label}` : label })
    }
  }
  return out
}

export function intentStatusBadge(status) {
  switch (status) {
    case 'settled': return { label: 'settled', cls: 'ig-badge-settled' }
    case 'unparsed': return { label: 'neural', cls: 'ig-badge-neural' }
    case 'ambiguous': return { label: 'ambiguous', cls: 'ig-badge-ambiguous' }
    case 'needs_info': return { label: 'needs info', cls: 'ig-badge-needs-info' }
    case 'subjective': return { label: 'system one', cls: 'ig-badge-subjective' }
    default: return { label: status || 'unknown', cls: 'ig-badge-muted' }
  }
}

export function summarizePlanBrief(raw) {
  const plan = raw?.plan || raw
  if (!plan || typeof plan !== 'object') return null
  const whoInputs = Array.isArray(plan.who?.inputs) ? plan.who.inputs.map((f) => f.path).filter(Boolean) : []
  const availFiles = Array.isArray(plan.who?.available_files) ? plan.who.available_files.map((f) => f.path).filter(Boolean) : []
  const whatActions = Array.isArray(plan.what?.actions) ? plan.what.actions : []
  const whatVague = Array.isArray(plan.what?.vague_phrases) ? plan.what.vague_phrases : []
  const whereOutputs = Array.isArray(plan.where?.outputs) ? plan.where.outputs : []
  const questions = Array.isArray(plan.questions) ? plan.questions : []
  const book = plan.book_nudge && plan.book_nudge.triggered ? plan.book_nudge : null
  return {
    ready: Boolean(plan.ready_to_run),
    summary: plan.summary || '',
    whoLabel: whoInputs.length ? whoInputs.join(', ') : (availFiles.length ? `${availFiles.length} local file(s) in folder` : 'no files detected'),
    whatLabel: whatVague.length ? `clarify: ${whatVague.join(', ')}` : (whatActions.length ? whatActions.join(', ') : 'custom workflow'),
    whereLabel: whereOutputs.length
      ? whereOutputs.join(', ')
      : (plan.where?.external_delivery
        ? `external (${plan.where.external_delivery}) → local report`
        : (plan.where?.overwrite_risk ? 'in-place overwrite risk' : 'console / unspecified')),
    howLabel: `${plan.how?.lifecycle || 'one_shot'} · ${plan.how?.shape === 'split_recommended' ? 'split recommended' : 'single script'}`,
    questions,
    bookNudge: book,
  }
}

