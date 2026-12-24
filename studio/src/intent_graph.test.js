import test from 'node:test'
import assert from 'node:assert/strict'
import { normalizeIntentPayload, intentGraphSteps, intentGraphEntities, intentNodeRelations, intentNodeMatches, intentPlannerBadge, intentStatusBadge, summarizePlanBrief } from './intent_graph.js'

test('normalizeIntentPayload extracts graph, summary, steps, entities, and relations', () => {
  const sample = {
    intentGraph: {
      version: 'intent-graph-v1',
      root_id: 'program',
      nodes: [
        { id: 'program', kind: 'program', role: 'program', status: 'settled', envelope: { lifecycle: 'bounded', bound: '5 times', surface: 'console', effects: ['stdout'] } },
        { id: 'entity:budget', kind: 'entity', role: 'var', line: 1, status: 'settled', slots: { name: 'budget' } },
        { id: 'step:1', kind: 'step', role: 'var.create', line: 1, source: 'start budget at 100', status: 'settled', lowering: ['make budget 100'], trace: { stage: 'stage1_intent', confidence: 1 } },
        { id: 'step:2', kind: 'step', role: 'io.write', line: 2, source: 'save budget to "out.json"', status: 'needs_info', message: 'specify output format (json or text)' },
      ],
      edges: [
        { from: 'step:1', to: 'entity:budget', kind: 'flows_to', label: 'defines' },
        { from: 'step:2', to: 'entity:budget', kind: 'refers_to', label: 'source' },
      ],
    },
  }
  const norm = normalizeIntentPayload(sample)
  assert.ok(norm)
  assert.equal(norm.summary.total_steps, 2)
  assert.equal(norm.summary.settled, 1)
  assert.equal(norm.summary.needs_info, 1)
  assert.equal(norm.summary.entities, 1)
  assert.equal(norm.summary.envelope.lifecycle, 'bounded')
  assert.equal(norm.summary.open_questions.length, 1)
  assert.equal(intentGraphSteps(norm.graph).length, 2)
  assert.equal(intentGraphEntities(norm.graph).length, 1)
  const rels = intentNodeRelations(norm.graph, 'step:1')
  assert.deepEqual(rels, [{ kind: 'flows_to', label: 'defines:budget' }])
  assert.equal(intentStatusBadge('needs_info').label, 'needs info')
  assert.equal(intentStatusBadge('unparsed').label, 'neural')
})

test('intentNodeMatches and intentPlannerBadge project Lexicon v3 provenance and zero-GGUF stages', () => {
  const sample = {
    intentGraph: {
      version: 'intent-graph-v1',
      nodes: [
        {
          id: 'step:1',
          kind: 'step',
          role: 'format.markdown_report',
          line: 1,
          status: 'settled',
          trace: { stage: 'domain_planner', confidence: 1 },
          matches: [
            { concept: 'format.markdown_table', phrase: 'markdown table', definition: 'expr.markdown_table' },
            { concept: 'collection.group', phrase: 'group', definition: 'stmt.group' },
          ],
        },
      ],
    },
  }
  const norm = normalizeIntentPayload(sample)
  assert.equal(norm.summary.lexicon_matches, 2)
  assert.equal(norm.summary.zero_neural, true)
  const step = intentGraphSteps(norm.graph)[0]
  assert.deepEqual(intentNodeMatches(step), [
    { concept: 'format.markdown_table', phrase: 'markdown table', definition: 'expr.markdown_table' },
    { concept: 'collection.group', phrase: 'group', definition: 'stmt.group' },
  ])
  assert.deepEqual(intentPlannerBadge(step.trace), { label: 'domain · 0s', cls: 'ig-stage-domain' })
  assert.deepEqual(intentPlannerBadge({ stage: 'clause_compiler' }), { label: 'clause · 0s', cls: 'ig-stage-clause' })
  assert.deepEqual(intentPlannerBadge({ stage: 'lexicon_planner' }), { label: 'lexicon · 0s', cls: 'ig-stage-lexicon' })
  assert.deepEqual(intentPlannerBadge({ stage: 'multiline_planner' }), { label: 'multi-line · 0s', cls: 'ig-stage-multiline' })
})

test('summarizePlanBrief projects Who/What/Where/How dimensions, questions, and book-style split nudges', () => {
  const brief = summarizePlanBrief({
    plan: {
      ready_to_run: false,
      summary: 'Book-style prompt detected',
      who: { inputs: [{ path: 'expenses.csv' }], available_files: [{ path: 'expenses.csv' }] },
      what: { actions: ['pipeline.composable'], vague_phrases: ['big expenses'] },
      where: { outputs: [], overwrite_risk: true },
      how: { lifecycle: 'one_shot', shape: 'split_recommended' },
      questions: [{ id: 'what.threshold', dimension: 'what', prompt: 'Cutoff?', suggestions: ['amount > 500'] }],
      book_nudge: { triggered: true, job_count: 3, suggested_files: [{ filename: '01_clean.sos', title: 'Clean' }] },
    },
  })
  assert.ok(brief)
  assert.equal(brief.ready, false)
  assert.equal(brief.whoLabel, 'expenses.csv')
  assert.equal(brief.whatLabel, 'clarify: big expenses')
  assert.equal(brief.whereLabel, 'in-place overwrite risk')
  assert.equal(brief.howLabel, 'one_shot · split recommended')
  assert.equal(brief.questions.length, 1)
  assert.equal(brief.bookNudge.job_count, 3)
})

