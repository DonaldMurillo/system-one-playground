#!/usr/bin/env python3
"""Run the 20-task Messy Office Life benchmark against SysOneScript.

Evaluates three realistic buckets:
- direct (OFF01-OFF10): everyday office tasks expected to compile & run cleanly.
- needs_plan (OFF11-OFF16): messy half-specified requests expected to surface
  Who/What/Where/How planning questions via `sos plan --json`.
- book_style (OFF17-OFF20): overloaded walls of prose expected to trigger the
  anti-book-style complexity nudge with proposed modular `.sos` files.
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

DIR = Path(__file__).resolve().parent
REPO_ROOT = DIR.parents[2]
FIXTURES = DIR / "fixtures"
_V7_MODEL = REPO_ROOT / "ml/artifacts/smollm2-360m-sos-v7/sos-english-q4_0.gguf"
_V6_MODEL = REPO_ROOT / "ml/artifacts/smollm2-360m-sos-v6/sos-english-q4_0.gguf"
DEFAULT_MODEL = _V7_MODEL if _V7_MODEL.exists() else _V6_MODEL


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--corpus", type=Path, default=DIR / "corpus.json")
    ap.add_argument("--model", type=Path, default=DEFAULT_MODEL)
    ap.add_argument("--bucket", default="", help="filter bucket: direct, needs_plan, book_style")
    ap.add_argument("--only", default="", help="comma-separated IDs")
    ap.add_argument("--timeout", type=int, default=45)
    ap.add_argument("--report", type=Path, default=None)
    args = ap.parse_args()

    corpus = json.loads(args.corpus.read_text())["scripts"]
    if args.bucket:
        corpus = [s for s in corpus if s["bucket"] == args.bucket]
    if args.only:
        want = {x.strip() for x in args.only.split(",") if x.strip()}
        corpus = [s for s in corpus if s["id"] in want]

    sos_bin = Path(tempfile.gettempdir()) / "sos-office-bench-bin"
    subprocess.run(["go", "build", "-o", str(sos_bin), "./cmd/sos"], cwd=REPO_ROOT, check=True)

    results = []
    counts: dict[str, int] = {}

    for item in corpus:
        with tempfile.TemporaryDirectory(prefix=f"sos_office_{item['id']}_") as tmp:
            tmp_dir = Path(tmp)
            for f in FIXTURES.iterdir():
                if f.is_file():
                    shutil.copy2(f, tmp_dir / f.name)
            (tmp_dir / "sos.toml").write_text('version = 1\n[interpretation]\nmode = "semantic"\n')
            prog = tmp_dir / f"{item['id']}.sos"
            prog.write_text(item["english"] + "\n")

            env = dict(os.environ, SOS_NO_CACHE="1")
            if args.model.exists():
                env["SOS_NEURAL_MODEL"] = str(args.model)

            t0 = time.time()
            if item["bucket"] == "direct":
                res_path = tmp_dir / "res.json"
                try:
                    cmd = [str(sos_bin), "explain", str(prog), "--save", str(res_path)]
                    if args.model.exists():
                        cmd.extend(["--neural-model", str(args.model)])
                    ana = subprocess.run(
                        cmd, cwd=tmp_dir, env=env, capture_output=True, text=True, timeout=args.timeout,
                    )
                    if ana.returncode != 0 or not res_path.exists():
                        elapsed = time.time() - t0
                        rec = {
                            "id": item["id"], "bucket": item["bucket"], "title": item["title"],
                            "outcome": "DIRECT_FAIL", "elapsed_s": round(elapsed, 2),
                            "stderr": (ana.stderr or ana.stdout)[:300], "canonical": "", "output_files": {},
                        }
                    else:
                        rdata = json.loads(ana.stdout) if ana.stdout.strip().startswith("{") else {}
                        canonical = rdata.get("canonical", "")
                        stage = ""
                        ig = rdata.get("intent_graph") or {}
                        for nd in ig.get("nodes", []):
                            st = (nd.get("trace") or {}).get("stage", "")
                            if st and st != "canonical":
                                stage = st
                                break
                        proc = subprocess.run(
                            [str(sos_bin), "run", "--resolution", str(res_path), str(prog)],
                            cwd=tmp_dir, env=env, capture_output=True, text=True, timeout=args.timeout,
                        )
                        elapsed = time.time() - t0
                        outcome = "DIRECT_OK" if proc.returncode == 0 else "DIRECT_FAIL"
                        out_files = {}
                        for p in tmp_dir.rglob("*"):
                            if p.is_file() and p.name not in {f.name for f in FIXTURES.iterdir()} and p.name not in {"sos.toml", prog.name, "res.json"}:
                                out_files[str(p.relative_to(tmp_dir))] = p.read_text(errors="replace")[:400]
                        rec = {
                            "id": item["id"], "bucket": item["bucket"], "title": item["title"],
                            "outcome": outcome, "elapsed_s": round(elapsed, 2), "stage": stage,
                            "stdout": proc.stdout[:300], "stderr": proc.stderr[:300],
                            "canonical": canonical, "output_files": out_files,
                        }
                except subprocess.TimeoutExpired:
                    rec = {"id": item["id"], "bucket": item["bucket"], "title": item["title"], "outcome": "TIMEOUT", "elapsed_s": args.timeout}
            else:
                cmd = [str(sos_bin), "plan", "--json", str(prog)]
                try:
                    proc = subprocess.run(cmd, cwd=tmp_dir, env=env, capture_output=True, text=True, timeout=args.timeout)
                    elapsed = time.time() - t0
                    pdata = json.loads(proc.stdout) if proc.returncode == 0 and proc.stdout.strip().startswith("{") else {}
                    questions = pdata.get("questions") or []
                    book = pdata.get("book_nudge") or {}
                    if item["bucket"] == "needs_plan":
                        outcome = "PLAN_QUESTIONS_OK" if len(questions) > 0 else "PLAN_MISSED_GAPS"
                    else:
                        outcome = "BOOK_NUDGE_OK" if book.get("triggered") and len(book.get("suggested_files") or []) >= 2 else "BOOK_NUDGE_MISSED"
                    rec = {
                        "id": item["id"], "bucket": item["bucket"], "title": item["title"],
                        "outcome": outcome, "elapsed_s": round(elapsed, 2),
                        "questions": questions, "book_nudge": book, "plan": pdata,
                        "stderr": proc.stderr[:300],
                    }
                except subprocess.TimeoutExpired:
                    rec = {"id": item["id"], "bucket": item["bucket"], "title": item["title"], "outcome": "TIMEOUT", "elapsed_s": args.timeout}

            counts[rec["outcome"]] = counts.get(rec["outcome"], 0) + 1
            results.append(rec)
            print(f"[{rec['outcome']:<18}] {item['id']} ({item['bucket']:<10}, {rec['elapsed_s']:4.1f}s) {item['title']}")
            if rec["outcome"] not in ("DIRECT_OK", "PLAN_QUESTIONS_OK", "BOOK_NUDGE_OK") and rec.get("stderr"):
                print(f"    -> {rec['stderr'].splitlines()[0][:120]}")

    print("\n=== Messy Office Summary ===")
    for k, v in sorted(counts.items(), key=lambda kv: -kv[1]):
        print(f"  {k:<22}: {v}")
    if args.report:
        args.report.write_text(json.dumps({"counts": counts, "results": results}, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
