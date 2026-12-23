# English-to-SOS Neural Compiler Specification

Status: Phase 1 architecture & contract (v1 line-by-line + v2 paragraph-ready).

## Goal

Enable SysOneScript (`.sos`) authors to write natural English sentences and
execute them with **zero external runtime setup** (no Python, Ollama, Docker, or
mandatory cloud keys), while preserving SysOneScript's core guarantees:

- Deterministic canonical execution and standalone native builds
- Explicit uncertainty (no silent guesses on missing side-effect details)
- Fast local compilation with optional System One (`Jev`) disambiguation and
  live semantic judgments

## Three-Tier Compilation Pipeline

```text
.sos source
  │
  ├─► Tier 0: Canonical Parser + Indentation Tree (`scanSemantic`)
  │     • Canonical SOS lines pass through directly (0 ms, offline).
  │     • Indentation (2-space multiples) defines block nesting deterministically.
  │     • Blank lines separate independent steps (and future prose blocks).
  │
  ├─► Tier 1: Bundled Tiny Local Neural Translator (Quantized GGUF, CPU, Offline)
  │     • Deterministic masking replaces strings/numbers/durations with $STRk/$NUMk/$DURk.
  │     • Compact scope header supplies visible vars, collections, records, criteria, actions.
  │     • Model emits 1..N canonical SOS lines (or NEEDS_INFO / RUNTIME_JUDGMENT / AMBIGUOUS).
  │     • Deterministic unmasking + `sos check` filters out invalid syntax, unknown vars,
  │       and hallucinated placeholders in microseconds.
  │     • High-confidence single valid candidate → accept locally ($0, offline).
  │
  ├─► Tier 2: System One / Jev (Disambiguator & Runtime Judgments)
  │     • Low-confidence local candidate OR 2+ valid competing candidates →
  │       escalate those exact checked candidates to Jev `Choice` (with explicit `reject`).
  │     • Offline fallback when ambiguous → source-located diagnostic listing valid options.
  │     • Runtime fuzzy predicates (`keep the urgent ones`) execute as explicit Jev criteria.
  │
  └─► Tier 3: Lock & Canonicalize (Already Shipped)
        • `sos explain --save`, `--locked`, and `sos canonicalize` freeze the lowered
          program so `sos build` ships a deterministic binary with zero neural runtime cost.
```

## Indentation and Separation Rules (v1 → v2 Compatibility)

Authors follow two structural rules that work identically for single-line
English (v1) and multi-sentence prose blocks (v2):

1. **Indentation defines nesting.** Lines indented two spaces beneath a block
   opener belong to that block (`when`, `otherwise`, `for`, `while`, `repeat`,
   `to`, `on failure`, etc.). The deterministic scanner builds the tree before
   the neural model runs, so the model never guesses where a block ends.
2. **Blank lines separate independent steps.** In v1, each non-blank English
   line represents a single operation or a chained multi-clause step (e.g.,
   `"load tickets.json as json, keep the open ones, and sort by priority highest first"`).
   Because every neural call always lowers to `1..N` canonical SOS lines with
   relative indentation preserved, v2 multi-sentence paragraphs reuse the exact
   same model contract, scope tracker, and lowering splicer without a rewrite.

## Prompt Format (`neural-prompt-v1`)

To prevent train/serve skew, the Go runtime (`sos.FormatNeuralPrompt`) is the
single source of truth for prompt formatting. Both training data generation and
Colab evaluation export prompts through Go.

```text
BLOCK: <top-level|when|otherwise|for|while|repeat|to|command|handler>
VARS: <name:type, ...>
COLLECTIONS: <name, ...> (last=<name>)
RECORDS: <RecordName{field:type, ...}; ...>
CRITERIA: <name, ...>
ACTIONS: <name, ...>
TEXT: <masked English utterance>
```

Rules:
- Empty sections (`VARS`, `COLLECTIONS`, `RECORDS`, `CRITERIA`, `ACTIONS`) are
  omitted to keep prompts compact (~40–150 tokens).
- Keys within each section are sorted alphabetically for deterministic caching
  and stable training inputs.
- Quoted strings, numbers, and durations in `TEXT` are deterministically masked
  before reaching the model:
  - Double-quoted strings (`"tickets.json"`) → `$STR0`, `$STR1`, ...
  - Non-contraction single-quoted literals (`'open'`, bounded by whitespace or
    punctuation so `don't`, `it's`, and `users'` are untouched) → `$STRk`
    (restored as canonical SOS double-quoted strings `"open"`).
  - Standalone duration literals (`30s`, `2h`, `500ms`) → `$DUR0`, `$DUR1`, ...
  - Standalone numeric literals (`18`, `0.85`, `-5`) → `$NUM0`, `$NUM1`, ...
- Unmasking rejects any candidate that introduces an undefined placeholder
  (e.g., `$STR9` when only `$STR0` was present), eliminating hallucinated paths
  and constants.

## Output Format (`neural-output-v1`)

The model emits one of four structured responses:

### 1. Direct Lowering (`LOWER:`)
One or more canonical SOS lines using the input placeholders and 2-space
relative indentation for nested bodies:

```text
LOWER:
when age > $NUM0:
  show $STR0
```

Or a chained multi-statement lowering at sibling indentation:

```text
LOWER:
read $STR0 as json called tickets
keep tickets where status is $STR1
sort tickets by priority descending
```

### 2. Missing Required Information (`NEEDS_INFO:`)
When the English omits a detail SysOneScript refuses to invent (such as file
format, destination path, or overwrite policy):

```text
NEEDS_INFO: specify whether to read $STR0 as json, text, or lines of json
```

### 3. Undeclared Runtime Semantic Judgment (`RUNTIME_JUDGMENT:`)
When the sentence asks for a fuzzy judgment over live runtime data (such as
`"keep the urgent ones"`) and no matching `criterion` is in scope:

```text
RUNTIME_JUDGMENT: criterion=urgent; collection=tickets; question="Does this item qualify as urgent?"
```

### 4. Genuine Ambiguity (`AMBIGUOUS:`)
When multiple valid canonical lowerings compete (e.g. `"filter tickets where status is 'open'"`
could mean keep matching or remove matching; or `"group them by team"` when two
collections are visible):

```text
AMBIGUOUS:
LOWER:
keep tickets where status is $STR0
---
LOWER:
keep tickets where not (status is $STR0)
```

During inference, top-K beam decoding can also surface multiple valid `LOWER:`
candidates even if a single beam did not emit `AMBIGUOUS:`. All distinct
type-valid candidates are passed together to the Jev `Choice` disambiguator.

## Bundling & Distribution Strategy (Zero-Friction UX)

Users run `sos run script.sos` or open a file in VS Code with no external setup:

1. **Inference inside `sos`**: A zero-CGo, pure-Go quantized GGUF forward pass
   lives behind the `sos.NeuralTranslator` interface, preserving 6-platform
   cross-compilation (`darwin`/`linux`/`windows` × `amd64`/`arm64`) with zero
   runtime dependencies.
2. **Auto-cached checksummed weights**: On the first English-mode invocation,
   `sos` downloads the pinned, SHA-256-verified `.gguf` weights (~25–150 MB)
   into `~/.cache/sysonescript/models/` (with `sos model install` for offline
   pre-seeding). Canonical SOS scripts never trigger a download.
3. **Optional native acceleration**: Because the Go runtime only depends on the
   `NeuralTranslator` interface, an optional native backend (Cactus / llama.cpp
   Metal/NEON/AVX2) can be swapped in later without changing model weights,
   syntax, or user workflow.

## Go Seam & Evaluation Tooling

- **Seam**: `sos/neural.go` defines `NeuralMask`, `MaskEnglishLiterals`,
  `NeuralScope`, `NeuralRequest`, `FormatNeuralPrompt`, `ParseNeuralOutput`,
  and `NeuralTranslator`, wired optionally via `AnalyzeOptions.Neural`.
- **Benchmark**: `ml/eval/benchmark.jsonl` stores gold English → SOS test cases
  across v1 (single, chained, block, pronoun, ambiguous, `needs_info`,
  `runtime_judgment`) and v2 starter mini-paragraphs.
- **Evaluator**: `go run ./cmd/soseval` validates 100% of gold targets against
  the real `sos` checker (`-validate-gold`), exports byte-identical prompts for
  Google Colab (`-export-prompts`), and scores model predictions
  (`-predictions`).
