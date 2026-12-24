"""Standalone GPU training, inference, and GGUF export script for Google Colab CLI.

Expects uploaded inputs under /content/sos_work/data/:
  - train.jsonl
  - val.jsonl
  - eval_prompts.jsonl

Writes outputs under /content/sos_work/out/:
  - predictions.jsonl
  - sos-english-q8_0.gguf
  - sos-english-q4_k_m.gguf
  - SHA256SUMS.txt
  - model_manifest.json
"""

import json
import math
import os
import subprocess
import time
from pathlib import Path

BASE_MODEL = os.environ.get("SOS_BASE_MODEL", "HuggingFaceTB/SmolLM2-360M-Instruct")
RUN_NAME = os.environ.get("SOS_RUN_NAME", "smollm2-360m-sos-v8")
EPOCHS = int(os.environ.get("SOS_EPOCHS", "3"))
LR = float(os.environ.get("SOS_LR", "2e-4"))
BATCH_SIZE = int(os.environ.get("SOS_BATCH_SIZE", "32"))
GRAD_ACCUM = int(os.environ.get("SOS_GRAD_ACCUM", "1"))
MAX_SEQ_LEN = int(os.environ.get("SOS_MAX_SEQ_LEN", "384"))

SYSTEM_MSG = (
    "Translate the SysOneScript English utterance in TEXT into neural-output-v1 "
    "format (LOWER:, NEEDS_INFO:, RUNTIME_JUDGMENT:, or AMBIGUOUS:) using only "
    "the provided placeholders and scope."
)

WORK = Path("/content/sos_work")
DATA_DIR = WORK / "data"
CKPT_DIR = WORK / "checkpoints"
HF_OUT = WORK / "hf_model"
OUT_DIR = WORK / "out"
for d in [CKPT_DIR, HF_OUT, OUT_DIR]:
    d.mkdir(parents=True, exist_ok=True)


def run_sh(cmd: str) -> None:
    print(f"$ {cmd}", flush=True)
    subprocess.run(["bash", "-euo", "pipefail", "-c", cmd], check=True)


t0 = time.time()
run_sh("nvidia-smi --query-gpu=name,memory.total --format=csv,noheader")

import torch
from datasets import load_dataset
from transformers import AutoModelForCausalLM, AutoTokenizer, Trainer, TrainingArguments

use_bf16 = torch.cuda.is_available() and torch.cuda.get_device_capability()[0] >= 8
dtype = torch.bfloat16 if use_bf16 else torch.float32
print(f"[train] base_model={BASE_MODEL} bf16={use_bf16} epochs={EPOCHS} bs={BATCH_SIZE}x{GRAD_ACCUM} lr={LR}", flush=True)

tokenizer = AutoTokenizer.from_pretrained(BASE_MODEL, token=False)
if tokenizer.pad_token is None:
    tokenizer.pad_token = tokenizer.eos_token

model = AutoModelForCausalLM.from_pretrained(BASE_MODEL, dtype=dtype, token=False)
model.config.use_cache = False

ds = load_dataset(
    "json",
    data_files={
        "train": str(DATA_DIR / "train.jsonl"),
        "validation": str(DATA_DIR / "val.jsonl"),
    },
)
print(f"[train] loaded train={len(ds['train'])} val={len(ds['validation'])}", flush=True)


def tokenize_completion_only(example):
    msgs = example["messages"]
    prompt_text = tokenizer.apply_chat_template(msgs[:2], tokenize=False, add_generation_prompt=True)
    full_text = tokenizer.apply_chat_template(msgs, tokenize=False, add_generation_prompt=False)
    prompt_ids = tokenizer(prompt_text, add_special_tokens=False)["input_ids"]
    full = tokenizer(full_text, add_special_tokens=False, truncation=True, max_length=MAX_SEQ_LEN)
    input_ids = full["input_ids"]
    if len(input_ids) == 0 or input_ids[-1] != tokenizer.eos_token_id:
        input_ids = input_ids[: MAX_SEQ_LEN - 1] + [tokenizer.eos_token_id]
    mask_len = min(len(prompt_ids), len(input_ids))
    labels = [-100] * mask_len + input_ids[mask_len:]
    return {
        "input_ids": input_ids,
        "attention_mask": [1] * len(input_ids),
        "labels": labels,
    }


tokenized = ds.map(tokenize_completion_only, remove_columns=ds["train"].column_names, num_proc=4)


class PadCollator:
    def __init__(self, pad_id: int):
        self.pad_id = pad_id

    def __call__(self, features):
        max_len = max(len(f["input_ids"]) for f in features)
        batch_ids, batch_mask, batch_labels = [], [], []
        for f in features:
            pad = max_len - len(f["input_ids"])
            batch_ids.append(f["input_ids"] + [self.pad_id] * pad)
            batch_mask.append(f["attention_mask"] + [0] * pad)
            batch_labels.append(f["labels"] + [-100] * pad)
        return {
            "input_ids": torch.tensor(batch_ids, dtype=torch.long),
            "attention_mask": torch.tensor(batch_mask, dtype=torch.long),
            "labels": torch.tensor(batch_labels, dtype=torch.long),
        }


args = TrainingArguments(
    output_dir=str(CKPT_DIR),
    num_train_epochs=EPOCHS,
    per_device_train_batch_size=BATCH_SIZE,
    per_device_eval_batch_size=BATCH_SIZE,
    gradient_accumulation_steps=GRAD_ACCUM,
    learning_rate=LR,
    lr_scheduler_type="cosine",
    warmup_steps=50,
    weight_decay=0.01,
    bf16=use_bf16,
    fp16=not use_bf16,
    logging_steps=50,
    eval_strategy="epoch",
    save_strategy="epoch",
    save_total_limit=1,
    load_best_model_at_end=True,
    metric_for_best_model="eval_loss",
    report_to="none",
    dataloader_num_workers=2,
)

trainer = Trainer(
    model=model,
    args=args,
    train_dataset=tokenized["train"],
    eval_dataset=tokenized["validation"],
    data_collator=PadCollator(tokenizer.pad_token_id),
)

train_result = trainer.train()
eval_metrics = trainer.evaluate()
print(f"[train] done in {time.time() - t0:.1f}s | train_loss={train_result.training_loss:.4f} eval_loss={eval_metrics['eval_loss']:.4f}", flush=True)

trainer.save_model(str(HF_OUT))
tokenizer.save_pretrained(str(HF_OUT))

# --- Run inference + sequence confidence on 115-case gold benchmark ---
print("[eval] generating predictions on gold benchmark...", flush=True)
model.config.use_cache = True
model.eval()
device = "cuda" if torch.cuda.is_available() else "cpu"
model.to(device)

def run_eval_file(in_path: Path, out_path: Path) -> None:
    eval_rows = [json.loads(line) for line in open(in_path) if line.strip()]
    t_eval = time.time()
    with open(out_path, "w") as out_f:
        for row in eval_rows:
            msgs = [
                {"role": "system", "content": SYSTEM_MSG},
                {"role": "user", "content": row["prompt"]},
            ]
            prompt_text = tokenizer.apply_chat_template(msgs, tokenize=False, add_generation_prompt=True)
            inputs = tokenizer(prompt_text, return_tensors="pt").to(device)
            with torch.no_grad():
                gen = model.generate(
                    **inputs,
                    max_new_tokens=160,
                    do_sample=False,
                    return_dict_in_generate=True,
                    output_scores=True,
                    pad_token_id=tokenizer.pad_token_id,
                    eos_token_id=tokenizer.eos_token_id,
                )
            gen_ids = gen.sequences[0][inputs["input_ids"].shape[1]:]
            log_probs = []
            for tok_id, step_logits in zip(gen_ids, gen.scores):
                if tok_id.item() == tokenizer.eos_token_id:
                    break
                lp = torch.log_softmax(step_logits[0], dim=-1)[tok_id].item()
                log_probs.append(lp)
            conf = math.exp(sum(log_probs) / len(log_probs)) if log_probs else 0.0
            raw_output = tokenizer.decode(gen_ids, skip_special_tokens=True).strip()
            out_f.write(json.dumps({"id": row["id"], "raw_output": raw_output, "confidence": round(conf, 4)}) + "\n")
    print(f"[eval] generated {len(eval_rows)} predictions in {time.time() - t_eval:.1f}s -> {out_path}", flush=True)


run_eval_file(DATA_DIR / "eval_prompts.jsonl", OUT_DIR / "predictions.jsonl")
casual_in = DATA_DIR / "casual_eval_prompts.jsonl"
if casual_in.exists():
    run_eval_file(casual_in, OUT_DIR / "casual_predictions.jsonl")

# --- Convert to Q8_0 and hybrid Q4_0 GGUF in pure Python (~15s, zero C++ build!) ---
print("[gguf] converting to Q8_0 and hybrid Q4_0 GGUF...", flush=True)
run_sh(
    """
pip -q install gguf
if [ ! -d /content/llama.cpp ]; then
  git clone --depth 1 https://github.com/ggml-org/llama.cpp.git /content/llama.cpp
fi
python3 /content/llama.cpp/convert_hf_to_gguf.py /content/sos_work/hf_model --outfile /content/sos_work/out/sos-english-q8_0.gguf --outtype q8_0
if [ -f /content/sos_work/quantize_q4_0.py ]; then
  python3 /content/sos_work/quantize_q4_0.py /content/sos_work/out/sos-english-q8_0.gguf /content/sos_work/out/sos-english-q4_0.gguf
fi
cd /content/sos_work/out
if [ -f sos-english-q4_0.gguf ]; then
  sha256sum sos-english-q4_0.gguf sos-english-q8_0.gguf > SHA256SUMS.txt
  ls -lh sos-english-q4_0.gguf sos-english-q8_0.gguf SHA256SUMS.txt
else
  sha256sum sos-english-q8_0.gguf > SHA256SUMS.txt
  ls -lh sos-english-q8_0.gguf SHA256SUMS.txt
fi
"""
)

artifacts = {
    "q8_0": "sos-english-q8_0.gguf",
}
if (OUT_DIR / "sos-english-q4_0.gguf").exists():
    artifacts["q4_0"] = "sos-english-q4_0.gguf"

manifest = {
    "run_name": RUN_NAME,
    "base_model": BASE_MODEL,
    "prompt_version": "neural-prompt-v1",
    "system_instruction": SYSTEM_MSG,
    "chat_template": "chatml",
    "epochs": EPOCHS,
    "train_examples": len(ds["train"]),
    "val_examples": len(ds["validation"]),
    "train_loss": round(float(train_result.training_loss), 4),
    "eval_loss": round(float(eval_metrics["eval_loss"]), 4),
    "artifacts": artifacts,
}
(OUT_DIR / "model_manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
print(f"[done] total elapsed {time.time() - t0:.1f}s", flush=True)
