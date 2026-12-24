# SysOneScript Local English-to-SOS Model Pipeline

This directory holds the gold evaluation benchmark and Google Colab training
workflow for SysOneScript's tiny bundled English-to-SOS neural translator.
See [`docs/english-neural-compiler.md`](../docs/english-neural-compiler.md) for
the full architecture and wire format (`neural-prompt-v1` / `neural-output-v1`).

## Quick commands (local)

Validate all 115 gold English-to-SOS cases against the real `sos.Check` compiler:

```sh
go run ./cmd/soseval -validate-gold
```

Generate a verified `v7` synthetic dataset (covering everyday office, `env`, `markdown table`, `merge`, `unique by`, duration math, HTTP recovery, folder watch, file polling, CLI `command`/`option`, JSONL run history, and honest capability/safety guards with automatic benchmark leakage exclusion):

```sh
go run ./cmd/sosdatagen -out-dir ml/data -train 24000 -val 1500
```

Export byte-identical Go prompts for evaluation, or score predictions from a run:

```sh
go run ./cmd/soseval -export-prompts ml/data/eval_prompts.jsonl
go run ./cmd/soseval -predictions ml/data/predictions.jsonl -min-confidence 0.85
```

## Running English `.sos` scripts offline (Pure Go, zero setup)

`sos` embeds a zero-dependency pure-Go GGUF `Q4_0` + `Q8_0` inference runner (`internal/sosgguf`).
Install the official pre-trained hybrid `Q4_0` model (~219 MB) with SHA-256 verification:

```sh
sos model install
sos model status
sos model verify
```

Then run, explain, inspect the `IntentGraph`, or interactively clarify open gaps:

```sh
sos run script.sos
sos run --interactive script.sos
sos explain script.sos --graph
sos canonicalize script.sos --interactive
```

Pass 1 (`IntentGraph`) settles straight English lines in <1 ms with 0 MB extra RAM and automatically caches verified resolutions in `~/.cache/sysonescript/resolutions/`. The local GGUF model is loaded lazily only when unparsed prose clauses or multi-line English paragraphs remain.

## Training on Google Colab

1. Open [`ml/colab/train_english_to_sos.ipynb`](colab/train_english_to_sos.ipynb)
   in Google Colab (**File → Open notebook → GitHub**, or upload the file), or run
   [`ml/colab/train_remote.py`](colab/train_remote.py) + [`ml/colab/quantize_q4_0.py`](colab/quantize_q4_0.py) via `colab-cli`.
2. Select a T4 GPU (**Runtime → Change runtime type → T4**).
3. Base model: `HuggingFaceTB/SmolLM2-360M-Instruct` (Apache-2.0, ungated, no HuggingFace token needed; 1 epoch = 750 steps on 24k rows takes ~18 min on T4).
4. Exports both `sos-english-q4_0.gguf` (hybrid `Q4_0` layers + `Q8_0` embeddings, ~219 MB) and `sos-english-q8_0.gguf` (~369 MB) with `SHA256SUMS.txt` and `model_manifest.json`.
