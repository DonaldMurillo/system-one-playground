#!/usr/bin/env python3
"""End-to-end complex natural-English program test suite for SysOneScript.

Runs each .sos program in ml/eval/complex_programs/ through `sos explain --save`
(full IntentGraph + local GGUF compilation + canonical validation) and
`sos run --resolution` (locked replay + live execution against fixtures/).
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

SUITE_DIR = Path(__file__).resolve().parent
REPO_ROOT = SUITE_DIR.parents[2]
FIXTURES_DIR = SUITE_DIR / "fixtures"
DEFAULT_MODEL = REPO_ROOT / "ml/artifacts/smollm2-360m-sos-v6/sos-english-q4_0.gguf"


def build_sos_binary(out_path: Path) -> None:
    subprocess.run(
        ["go", "build", "-o", str(out_path), "./cmd/sos"],
        cwd=REPO_ROOT,
        check=True,
    )


def run_case(sos_bin: Path, model_path: Path, case: dict) -> dict:
    prog_path = SUITE_DIR / case["file"]
    with tempfile.TemporaryDirectory(prefix=f"sos_e2e_{case['id']}_") as tmp:
        tmp_dir = Path(tmp)
        for item in FIXTURES_DIR.iterdir():
            if item.is_file():
                shutil.copy2(item, tmp_dir / item.name)
        for d in case.get("setup_dirs", []):
            (tmp_dir / d).mkdir(parents=True, exist_ok=True)
        (tmp_dir / "sos.toml").write_text(
            'version = 1\n[interpretation]\nmode = "semantic"\n'
        )
        dst_prog = tmp_dir / prog_path.name
        shutil.copy2(prog_path, dst_prog)
        res_path = tmp_dir / "resolution.json"

        env = dict(os.environ)
        env["SOS_NO_CACHE"] = "1"

        explain_flags = ["--neural-model", str(model_path), "--save", str(res_path)]
        stdin_text = case.get("stdin")
        if case.get("interactive"):
            explain_flags.append("--interactive")

        t0 = time.monotonic()
        expect_error = case.get("expect_error_contains")

        # 1. Compile via `sos explain --save` (runs Pass 1 + Pass 2 neural once).
        ep = subprocess.run(
            [str(sos_bin), "explain", str(dst_prog), *explain_flags],
            cwd=tmp_dir,
            env=env,
            input=stdin_text,
            capture_output=True,
            text=True,
        )

        reasons: list[str] = []
        canon_out = ""
        run_out = ""
        run_err = ep.stderr.strip()
        analysis_diags: list[dict] = []

        if expect_error:
            dt = time.monotonic() - t0
            if ep.returncode == 0:
                reasons.append(f"expected failure containing {expect_error!r}, but explain succeeded")
            else:
                combined = (ep.stdout + "\n" + ep.stderr).lower()
                if expect_error.lower() not in combined:
                    reasons.append(f"error did not contain {expect_error!r}; got: {ep.stderr.strip()}")
            return {
                "id": case["id"],
                "title": case["title"],
                "file": case["file"],
                "passed": len(reasons) == 0,
                "elapsed_s": round(dt, 2),
                "canonical": "",
                "stdout": "",
                "stderr": ep.stderr.strip(),
                "reasons": reasons,
            }

        if ep.returncode != 0:
            # Parse partial analysis JSON if emitted to inspect what failed.
            try:
                data = json.loads(ep.stdout)
                analysis_diags = data.get("diagnostics") or []
                canon_out = data.get("canonical") or ""
            except Exception:
                pass
            reasons.append(f"compile failed (rc={ep.returncode}): {ep.stderr.strip()}")
            dt = time.monotonic() - t0
            return {
                "id": case["id"],
                "title": case["title"],
                "file": case["file"],
                "passed": False,
                "elapsed_s": round(dt, 2),
                "canonical": canon_out,
                "stdout": "",
                "stderr": ep.stderr.strip(),
                "diagnostics": analysis_diags,
                "reasons": reasons,
            }

        data = json.loads(res_path.read_text())
        canon_out = (data.get("canonical") or "").strip()
        analysis_diags = data.get("diagnostics") or []
        if not canon_out or analysis_diags:
            reasons.append(f"invalid canonical output (diags={analysis_diags})")

        # 2. Execute via `sos run --resolution` (verifies locked replay + runtime behavior!).
        rp = subprocess.run(
            [str(sos_bin), "run", "--resolution", str(res_path), str(dst_prog)],
            cwd=tmp_dir,
            env=env,
            capture_output=True,
            text=True,
        )
        dt = time.monotonic() - t0
        run_out = rp.stdout.strip()
        run_err = rp.stderr.strip()

        if rp.returncode != 0:
            reasons.append(f"run failed (rc={rp.returncode}): {run_err}")
        else:
            if "expect_stdout" in case:
                want = case["expect_stdout"].strip()
                if run_out != want:
                    reasons.append(f"stdout mismatch:\n  got:  {run_out!r}\n  want: {want!r}")
            for sub in case.get("expect_stdout_contains", []):
                if sub not in run_out:
                    reasons.append(f"stdout missing {sub!r}; got: {run_out!r}")
            for fpath in case.get("expect_files_exist", []):
                if not (tmp_dir / fpath).exists():
                    reasons.append(f"expected file {fpath} to exist")
            for fpath in case.get("expect_files_absent", []):
                if (tmp_dir / fpath).exists():
                    reasons.append(f"expected {fpath} to be removed")

        return {
            "id": case["id"],
            "title": case["title"],
            "file": case["file"],
            "passed": len(reasons) == 0,
            "elapsed_s": round(dt, 2),
            "canonical": canon_out,
            "stdout": run_out,
            "stderr": run_err,
            "reasons": reasons,
        }


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--model", type=Path, default=DEFAULT_MODEL)
    ap.add_argument("--only", default="", help="comma-separated case IDs to run")
    ap.add_argument("--report", type=Path, default=None)
    args = ap.parse_args()

    manifest = json.loads((SUITE_DIR / "manifest.json").read_text())
    only = {x.strip() for x in args.only.split(",") if x.strip()}
    cases = [c for c in manifest["cases"] if not only or c["id"] in only]

    sos_bin = Path(tempfile.gettempdir()) / "sos-complex-suite-bin"
    build_sos_binary(sos_bin)

    results = []
    passed = 0
    for c in cases:
        res = run_case(sos_bin, args.model, c)
        results.append(res)
        status = "PASS" if res["passed"] else "FAIL"
        if res["passed"]:
            passed += 1
        print(f"[{status}] {res['id']:4s} ({res['elapsed_s']:5.1f}s) {res['title']}", flush=True)
        if not res["passed"]:
            for r in res["reasons"]:
                print(f"       -> {r}", flush=True)

    print(f"\nScore: {passed}/{len(results)} passed", flush=True)
    if args.report:
        args.report.write_text(json.dumps({"passed": passed, "total": len(results), "results": results}, indent=2) + "\n")
    return 0 if passed == len(results) else 1


if __name__ == "__main__":
    sys.exit(main())
