const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')

const {
  CUSTOM_ANSWER_VALUE,
  actionableQuestions,
  buildQuestionQuickPickItems,
  formatPlanSummary,
  formatIntentGraphReport,
} = require('../plan')

test('buildQuestionQuickPickItems marks recommended default and adds custom entry', () => {
  const items = buildQuestionQuickPickItems({
    id: 'who.input_file',
    dimension: 'who',
    prompt: 'Which input file?',
    suggestions: ['project_tasks.json (id, status)', 'meeting_notes.txt'],
    default: 'project_tasks.json (id, status)',
  })
  assert.equal(items.length, 3)
  assert.equal(items[0].description, 'Recommended')
  assert.equal(items[1].description, '')
  assert.equal(items[2].value, CUSTOM_ANSWER_VALUE)
})

test('actionableQuestions excludes how.split_files and formatPlanSummary covers Who/What/Where/How', () => {
  const brief = {
    ready_to_run: false,
    summary: 'Book-style prompt detected.',
    who: { inputs: [{ path: 'expenses.csv', columns: ['id', 'amount'] }] },
    what: { actions: ['pipeline.composable'] },
    where: { outputs: ['dept_rollup.xlsx'] },
    how: { lifecycle: 'one_shot', shape: 'split_recommended' },
    book_nudge: {
      triggered: true,
      job_count: 4,
      reason: 'Combines 4 distinct jobs.',
      suggested_files: [
        { filename: '01_clean_expenses.sos', role: 'clean', title: 'Clean', reads: ['expenses.csv'], writes: ['expenses_clean.csv'] },
      ],
    },
    questions: [
      { id: 'how.split_files', dimension: 'how', prompt: 'Split?' },
      { id: 'what.threshold', dimension: 'what', prompt: 'What cutoff?' },
    ],
  }
  const qs = actionableQuestions(brief)
  assert.equal(qs.length, 1)
  assert.equal(qs[0].id, 'what.threshold')

  const txt = formatPlanSummary(brief)
  assert.match(txt, /WHO\s+: expenses\.csv \(id, amount\)/)
  assert.match(txt, /WHERE\s+: dept_rollup\.xlsx/)
  assert.match(txt, /01_clean_expenses\.sos/)
})

test('formatIntentGraphReport formats envelope, nodes, and lowerings', () => {
  const report = formatIntentGraphReport({
    intentSummary: {
      total_steps: 1,
      settled: 1,
      needs_neural: false,
      envelope: { lifecycle: 'one_shot', surface: 'silent' },
    },
    intentGraph: {
      nodes: [
        {
          kind: 'step',
          line: 1,
          role: 'pipeline.composable',
          status: 'settled',
          trace: { stage: 'clause' },
          lowering: ['read "expenses.xlsx" as xlsx called expenses'],
        },
      ],
    },
  })
  assert.match(report, /Steps\s+: 1\/1 settled/)
  assert.match(report, /0\.0s · zero GGUF/)
  assert.match(report, /read "expenses\.xlsx" as xlsx called expenses/)
})

test('VS Code grammar highlights csv and xlsx and package.json contributes planner commands', () => {
  const grammar = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'syntaxes', 'sos.tmLanguage.json'), 'utf8'))
  const typeMatch = grammar.repository.types.patterns[0].match
  assert.match(typeMatch, /\bcsv\b/)
  assert.match(typeMatch, /\bxlsx\b/)

  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'package.json'), 'utf8'))
  const cmds = new Set(pkg.contributes.commands.map(c => c.command))
  assert.ok(cmds.has('sysonescript.plan'))
  assert.ok(cmds.has('sysonescript.splitBook'))
  assert.ok(cmds.has('sysonescript.intentGraph'))
  assert.ok(pkg.files.includes('plan.js'))
})
