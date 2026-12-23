# Complex End-to-End Natural-English Program Suite

A growing, persistent corpus of realistic multi-step natural-English `.sos` programs used to stress-test the full SysOneScript compiler pipeline (**Pass 1 `IntentGraph` → Pass 2 local pure-Go `Q4_0` GGUF → Pass 4 canonical check → locked replay → live execution** against real JSON/JSONL/text fixtures on disk, with `0` cloud API calls).

## Running the suite

Run all 24 programs against the local `v4` `Q4_0` model:

```sh
python3 ml/eval/complex_programs/run_suite.py
```

Run a subset by ID:

```sh
python3 ml/eval/complex_programs/run_suite.py --only P01,P06,P11,P21,P22
```

## Corpus summary (`24/24` passing on `smollm2-360m-sos-v4` `Q4_0`)

- **Wave 1 (`P01`–`P15`, 16 programs):** multi-line blank-line-separated paragraphs, casual prose + grouping + loops, 4-gap `--interactive` clarification with real file writes and folder removal, unseen everyday variable names, novel multi-clause queries, nested `if`/`otherwise` inside `for each` with possessive fields (`order's total`), `while` + `repeat`, JSONL file pipeline + cleanup, custom actions + English returns, `on failure:` English recovery, two cross-referencing paragraphs, pronoun chains + word count, safety/System One refusals (`P13a`, `P13b`), conversational filler English (`hey`, `actually`), and timebox deadlines.
- **Wave 2 (`P16`–`P23`, 8 programs):** nested `if`/`else:` with string `contains`, inline `# comments` mixed with paragraphs, list loop variable-to-variable accumulation + average division, write + `append` + read back, strings packed with decoy SOS keywords/commas/colons/apostrophes, multi-line wrapped English paragraph **indented inside an `if` block**, inline conditional abort + trailing-condition print, and composed multi-action workflows.
