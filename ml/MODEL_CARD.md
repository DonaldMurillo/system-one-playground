# Model Card — SysOneScript Local English-to-SOS Translator (`smollm2-360m-sos-v12`)

`smollm2-360m-sos-v12` is a compact, 100% local, zero-cloud fine-tune of **`HuggingFaceTB/SmolLM2-360M-Instruct`** specialized for translating messy plain-English office workflows into verified canonical SysOneScript (`neural-output-v1`) — with local workspace schema grounding (`RECORDS:`) and bounded 1-step compiler-guided self-repair.

## 1. Model Details & Licensing (Open Source)

| Field | Value |
|---|---|
| **Model Name** | `smollm2-360m-sos-v12` (previous: `v11`, `v10`, `v9`) |
| **Base Model** | [`HuggingFaceTB/SmolLM2-360M-Instruct`](https://huggingface.co/HuggingFaceTB/SmolLM2-360M-Instruct) (360M parameters) |
| **Base Weights License** | **Apache 2.0** (ungated, commercially permissive; attribution retained) |
| **SysOneScript Code, Compiler & Datagen License** | **MIT License** ([`LICENSE`](../LICENSE)) |
| **Training Data Provenance** | 100% synthetic & compiler-verified via pure-Go [`cmd/sosdatagen`](../cmd/sosdatagen/main.go) — zero scraped web data, zero user PII |
| **Quantized Distribution Format** | Hybrid GGUF `Q4_0` layers + `Q8_0` embeddings (`sos-english-q4_0.gguf`, **218.5 MB**) |
| **Inference Engine** | Zero-dependency pure-Go CPU runner with AVX2/FMA kernels ([`internal/sosgguf`](../internal/sosgguf/translator.go)) |
| **Prompt / Wire Contract** | `neural-prompt-v1` → `neural-output-v1` (`LOWER:`, `NEEDS_INFO:`, `AMBIGUOUS:`, `RUNTIME_JUDGMENT:`), ChatML template |

> **Architecture Role (3-Tier Local Compiler):**
> 1. **Pass 1 (`0.0s`, `0 MB` extra RAM):** Deterministic `IntentGraph` & Composable Clause Compiler handles structured English directly and caches verified resolutions.
> 2. **Pass 2 (Lazy Local GGUF):** `smollm2-360m-sos-v12` loads lazily on CPU *only* when unparsed casual/messy English or multi-sentence office prose remains, grounded with local file headers (`RECORDS:` for `.csv`, `.xlsx`, `.json`, `.jsonl`, `.mbox`, `.eml`, `.ics`).
> 3. **Bounded 1-Step Self-Repair:** If a Pass-2 draft fails `sos.Check`, `sos` feeds the exact compiler diagnostic back once (`PREVIOUS` + `REPAIR_ERROR`) and re-verifies before accepting.

---

## 2. Training Data & Leakage Controls

All training and validation pairs are deterministically generated and verified against the real `sos.Check` compiler:

```sh
go run ./cmd/sosdatagen -out-dir ml/data/v12 -train 20000 -val 1000
```

- **Dataset size (`v12`):** `20,000` training examples, `1,000` validation examples (`11,673` unique compiler-verified pairs, seed-deterministic).
- **Training mix (`v12`):**
  - Core canonical office workflows, filters, sorting, grouping/rollups, joins, deduplication, file I/O (`.csv`, `.xlsx`, `.json`, `.jsonl`, `.mbox`, `.eml`, `.ics`, `.docx`, `.pdf`, `.pptx`, `.html`), catalog tables, streams, and capability/safety abstentions (`NEEDS_INFO`, `AMBIGUOUS`, `RUNTIME_JUDGMENT`).
  - **Out-of-distribution casual paraphrases (`v11_ood`: 7,279 rows):** Slack-style shorthand, output-first phrasing, arrow chains, and fuzzy cleanup wording.
  - **Schema-grounded column resolution (`v12_schema`: 1,776 rows):** Resolving casual business nouns (`"revenue"`, `"company"`, `"email"`) to exact workspace column headers injected via `RECORDS:`.
  - **1-step compiler-guided self-repair (`v12_repair`: 1,005 rows):** Teaching the model to fix broken drafts using `PREVIOUS` + `REPAIR_ERROR`.
  - **Multi-sentence messy office paragraphs (`v12_multis`: 952 rows):** Lowering multi-step prose paragraphs into clean 4–6 line pipelines.
- **Automatic Benchmark Leakage Exclusion:** `cmd/sosdatagen` loads [`ml/eval/benchmark.jsonl`](eval/benchmark.jsonl) and [`ml/eval/casual_benchmark.jsonl`](eval/casual_benchmark.jsonl) and explicitly rejects any generated example matching a held-out evaluation prompt.
- **Training Hyperparameters (`v12`):** 2 epochs on NVIDIA Tesla T4, effective batch size `32` (`bs=8 × ga=4`), learning rate `2e-4`, `max_seq_len=384`, exported via [`ml/colab/train_remote.py`](colab/train_remote.py) and [`ml/colab/quantize_q4_0.py`](colab/quantize_q4_0.py).

---

## 3. Evaluation & Benchmarks

Every model version is evaluated across **four** independent test suites (all reproducible locally with `cmd/soseval` and `go test`):

1. **Held-out Gold Suite (`115` cases):** [`ml/eval/benchmark.jsonl`](eval/benchmark.jsonl) — covers single-step, chained pipelines, blocks, pronouns, mini-paragraphs, and safety abstentions (`NEEDS_INFO`, `AMBIGUOUS`, `RUNTIME_JUDGMENT`).
2. **Held-out Casual Paraphrase Suite (`26` cases):** [`ml/eval/casual_benchmark.jsonl`](eval/casual_benchmark.jsonl) — informal prose, safety guards, and System-One routing.
3. **Live CPU Messy-Office OOD Suite (`10` end-to-end tasks):** [`TestLiveV11MessyOODBenchmark`](../internal/sosgguf/live_v11_ood_test.go) — executes real `.sos` outputs on disk across Slack-style Excel rollups, output-first CSVs, fuzzy dedupe, `.ics`, `.mbox`, catalog tables, streaming JSONL, and underspecified prompts (with Pass-1 planners disabled to stress Pass-2 directly).
4. **Live CPU Schema-Grounding & 1-Step Self-Repair Suite (`4` end-to-end tasks):** [`TestLiveV12SchemaAndSelfRepair`](../internal/sosgguf/live_v12_schema_repair_test.go) — live verification of `RECORDS:` column grounding, multi-sentence catalog pipelines, and direct 1-step compiler error self-repair.
5. *(End-to-end compiler context)* **Cumulative Blind Black-Box Suites (`125/125`):** 9 rounds of blind office tasks written by independent agents with no visibility into SysOneScript's grammar or compiler.

### Version Progression (`v9` → `v12`)

| Version | Train / Val Rows | Train Loss | Eval Loss | Gold 115 Exact | Gold 115 `sos.Check` Valid | Casual 26 Valid / Exact | Live CPU Messy OOD (10) | Live CPU Schema + Repair (4) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **`v9`** | 30,000 / 1,500 | `0.0367` | `0.0116` | `114/115` (`99.1%`) | `114/115` (`99.1%`) | `26/26` / `26/26` (`100.0%`) | — | — |
| **`v10`** | 18,000 / 1,000 | `0.0522` | `0.0113` | `114/115` (`99.1%`) | `115/115` (`100.0%`) | `26/26` / `26/26` (`100.0%`) | `5/10` (`50%`) | — |
| **`v11`** | 20,000 / 1,000 | `0.0725` | `0.0119` | `108/115` (`93.9%`) | `111/115` (`96.5%`) | `25/26` / `25/26` (`96.2%`) | **`10/10` (`100%`)** | — |
| **`v12`** | 20,000 / 1,000 | **`0.0423`** | **`0.0115`** | **`114/115` (`99.1%`)** | **`114/115` (`99.1%`)** | **`26/26` (`100.0%`)** / `25/26` (`96.2%`) | **`10/10` (`100%`)** | **`4/4` (`100%`)** |

**Key takeaway for `v12`:** Reclaimed `v9`/`v10`'s **99.1% (`114/115`)** gold exact match and **100% (`26/26`)** casual compiler validity while keeping **10/10 (`100%`)** on messy OOD tasks and adding **4/4 (`100%`)** on live schema grounding and 1-step self-repair.

---

## 4. Latency, Footprint & Verification Checksums

- **Artifact size:** `218.5 MB` (`sos-english-q4_0.gguf`, hybrid `Q4_0` + `Q8_0` embeddings).
- **Memory behavior:** `0 MB` extra RAM for scripts settled by Pass 1; lazy-loaded on first unparsed Pass-2 clause.
- **Pure-Go CPU speed:** `4.05×` faster end-to-end via AVX2/FMA mat-vec kernels (`internal/sosgguf/q4_amd64.s`) and worker-pool fusion — average **~3.1–4.3 s/task** on CPU (`17.2s` for all 4 live v12 schema/self-repair tasks; `30.6s` for all 10 live OOD tasks).
- **SHA-256 Checksums (also stored under [`ml/manifests/`](manifests/)):**
  - `smollm2-360m-sos-v12` (`sos-english-q4_0.gguf`): `0f64529b8575baf3be57954ccb1e21e3cb33b6053f1f367748cd3ec205d83f40`
  - `smollm2-360m-sos-v11` (`sos-english-q4_0.gguf`): `253ebc00d95790986ca92c0a9fa2a54a634738b07dba2fa9f93a1bc9e80bd12b`

---

## 5. Intended Use, Limitations & Safety

- **Intended use:** Translating single-user local office/data workflows into canonical SysOneScript inside the `sos` CLI, Studio IDE, or VS Code extension with zero cloud API calls.
- **Not a general chatbot:** Trained strictly on `neural-prompt-v1` → `neural-output-v1`. Out-of-domain general chat or arbitrary programming languages are unsupported.
- **Defense in depth:**
  - Model output is **never executed directly** — it must pass placeholder integrity checks and `sos.Check` static compilation (with at most 1 bounded local self-repair attempt).
  - Runtime safety is enforced independently by `sos.SandboxPolicy` (`--read-only`, `--allow-write`, `--no-network`, `--auto-snapshot`) and `sos run --preflight` Dry-Run Diff.
- **Known limitations:** Highly cryptic schema acronyms with no lexical cue (e.g., `arr_usd` vs `"revenue"` alongside an ID column) may still benefit from quoting the exact column name or using Studio's **Pre-Flight Diff** / **Interactive Plan** before running.
