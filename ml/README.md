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

Generate a verified synthetic dataset (with automatic benchmark leakage exclusion):

```sh
go run ./cmd/sosdatagen -out-dir ml/data -train 18000 -val 1500
```

Export byte-identical Go prompts for evaluation, or score predictions from a run:

```sh
go run ./cmd/soseval -export-prompts ml/data/eval_prompts.jsonl
go run ./cmd/soseval -predictions ml/data/predictions.jsonl -min-confidence 0.85
```

## Running English `.sos` scripts offline (Pure Go, zero setup)

`sos` embeds a zero-dependency pure-Go GGUF `Q8_0` inference runner (`internal/sosgguf`).
Drop `sos-english-q8_0.gguf` into `~/.cache/sysonescript/models/sos-english-q8_0.gguf`
(or pass `--neural-model` / `SOS_NEURAL_MODEL`):

```sh
sos explain script.sos --neural-model path/to/sos-english-q8_0.gguf
sos canonicalize script.sos --neural-model path/to/sos-english-q8_0.gguf
sos run --neural-model path/to/sos-english-q8_0.gguf script.sos
```

Canonical scripts pay zero startup overhead: the model is loaded lazily only when
a file in `assisted` or `semantic` mode contains noncanonical English sentences.

## Training on Google Colab (with Google Drive safekeeping)

1. Open [`ml/colab/train_english_to_sos.ipynb`](colab/train_english_to_sos.ipynb)
   in Google Colab (**File → Open notebook → GitHub**, or upload the file).
2. Select a GPU (**Runtime → Change runtime type → T4 / L4 / A100**).
3. In Cell 1, confirm `REPO_BRANCH` (default `main`) and `BASE_MODEL`
   (default `HuggingFaceTB/SmolLM2-135M-Instruct` — Apache-2.0, ungated, no
   HuggingFace token needed).
4. Click **Runtime → Run all**.
   - Colab will prompt once to mount your Google Drive at `/content/drive`.
   - Datasets, checkpoints (with auto-resume), the 115-case `soseval`
     calibration scorecard, and the final quantized `sos-english-q8_0.gguf`
     weights + `SHA256SUMS.txt` are all saved safely under
     `MyDrive/SysOneScript-ML/<RUN_NAME>/`.
