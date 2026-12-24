import test from 'node:test'
import assert from 'node:assert/strict'
import { normalizeIntentPayload, intentGraphSteps, intentGraphEntities, intentNodeRelations, intentStatusBadge } from './intent_graph.js'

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
