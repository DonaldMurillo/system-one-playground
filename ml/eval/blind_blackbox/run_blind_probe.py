#!/usr/bin/env python3
"""Run blind black-box English corpora against SysOneScript (0 cloud calls)
and classify every outcome: compiled+ran, safety/needs_info, system_one_judgment,
neural_rejected, grammar_limit, or timeout.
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
FIXTURES = REPO_ROOT / "ml/eval/complex_programs/fixtures"
_V7_MODEL = REPO_ROOT / "ml/artifacts/smollm2-360m-sos-v7/sos-english-q4_0.gguf"
_V6_MODEL = REPO_ROOT / "ml/artifacts/smollm2-360m-sos-v6/sos-english-q4_0.gguf"
DEFAULT_MODEL = _V7_MODEL if _V7_MODEL.exists() else _V6_MODEL


def classify_outcome(rc: int, stderr: str, data: dict | None) -> str:
    if rc == 0:
        return "COMPILED_OK"
    s = stderr.lower()
    if "more information needed" in s:
        return "NEEDS_INFO_SAFE_REFUSAL"
    if "runtime judgment criterion" in s:
        return "SYSTEM_ONE_JUDGMENT"
    if "local neural lowering rejected" in s:
        return "NEURAL_REJECTED_BY_CHECKER"
    if "no api key" in s or "interpretation provider failed" in s:
        return "ESCALATED_TO_JEV_NO_KEY"
    if "exceeds max sequence length" in s:
        return "PROMPT_TOO_LONG"
    if "unknown name" in s or "unknown construction" in s or "expected" in s or "unexpected" in s:
        return "CHECKER_OR_PARSER_ERROR"
    return "OTHER_ERROR"


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--corpus", type=Path, default=DIR / "corpus.json")
    ap.add_argument("--model", type=Path, default=DEFAULT_MODEL)
    ap.add_argument("--only", default="", help="comma-separated IDs or model tier (flash_lite,flash,pro)")
    ap.add_argument("--timeout", type=int, default=45, help="per-script timeout in seconds")
    ap.add_argument("--report", type=Path, default=None)
    args = ap.parse_args()

    corpus = json.loads(args.corpus.read_text())["scripts"]
    if args.only:
        want = {x.strip() for x in args.only.split(",") if x.strip()}
        corpus = [s for s in corpus if s["id"] in want or s["model"] in want]

    sos_bin = Path(tempfile.gettempdir()) / "sos-blind-probe-bin"
    subprocess.run(["go", "build", "-o", str(sos_bin), "./cmd/sos"], cwd=REPO_ROOT, check=True)

    results = []
    counts: dict[str, int] = {}

    for item in corpus:
        with tempfile.TemporaryDirectory(prefix=f"sos_blind_{item['id']}_") as tmp:
            tmp_dir = Path(tmp)
            for f in FIXTURES.iterdir():
                if f.is_file():
                    shutil.copy2(f, tmp_dir / f.name)
            (tmp_dir / "sos.toml").write_text('version = 1\n[interpretation]\nmode = "semantic"\n')
            prog = tmp_dir / f"{item['id']}.sos"
            prog.write_text(item["english"] + "\n")
            res_path = tmp_dir / "res.json"

            env = dict(os.environ, SOS_NO_CACHE="1")
            t0 = time.monotonic()
            try:
                p = subprocess.run(
                    [str(sos_bin), "explain", str(prog), "--neural-model", str(args.model), "--save", str(res_path)],
                    cwd=tmp_dir,
                    env=env,
                    capture_output=True,
                    text=True,
                    timeout=args.timeout,
                )
                dt = round(time.monotonic() - t0, 1)
                data = None
                try:
                    data = json.loads(p.stdout)
                except Exception:
                    pass
                outcome = classify_outcome(p.returncode, p.stderr, data)
                canonical = (data or {}).get("canonical", "") if p.returncode == 0 else ""
                decisions = (data or {}).get("decisions") or []
                diags = (data or {}).get("diagnostics") or []
                stderr = p.stderr.strip()

                run_out = ""
                run_rc = None
                if p.returncode == 0 and res_path.exists():
                    rp = subprocess.run(
                        [str(sos_bin), "run", "--resolution", str(res_path), str(prog)],
                        cwd=tmp_dir,
                        env=env,
                        capture_output=True,
                        text=True,
                        timeout=25,
                    )
                    run_rc = rp.returncode
                    run_out = rp.stdout.strip()
                    if rp.returncode != 0:
                        outcome = "COMPILED_BUT_RUNTIME_ERR"
                        stderr = rp.stderr.strip()
            except subprocess.TimeoutExpired:
                dt = round(time.monotonic() - t0, 1)
                outcome = "TIMEOUT"
                canonical = ""
                decisions = []
                diags = []
                stderr = f"exceeded {args.timeout}s timeout (multi-line neural calls on CPU)"
                run_out = ""
                run_rc = None

            counts[outcome] = counts.get(outcome, 0) + 1
            rec = {
                "id": item["id"],
                "model": item["model"],
                "title": item["title"],
                "outcome": outcome,
                "elapsed_s": dt,
                "stderr": stderr,
                "canonical": canonical,
                "run_rc": run_rc,
                "run_stdout": run_out,
                "decisions": [
                    {"line": d.get("line"), "method": d.get("method"), "conf": d.get("confidence"), "canonical": d.get("canonical")}
                    for d in decisions
                ],
                "diagnostics": diags[:5],
            }
            results.append(rec)
            first_err = stderr.splitlines()[0][:110] if stderr else ""
            print(f"[{outcome:26s}] {item['id']:4s} ({item['model']:10s}, {dt:4.1f}s) {item['title']}", flush=True)
            if first_err and outcome != "COMPILED_OK":
                print(f"    -> {first_err}", flush=True)

    print("\n=== Outcome Summary ===", flush=True)
    for k, v in sorted(counts.items(), key=lambda kv: (-kv[1], kv[0])):
        print(f"  {k:28s}: {v}", flush=True)

    if args.report:
        args.report.write_text(json.dumps({"counts": counts, "results": results}, indent=2) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
