#!/usr/bin/env python3
"""Compare reply quality before and after the controls (stdlib only).

prepare BASE_RUN HEAD_RUN DIR   write every legitimate dev reply as items.json and key.json
report DIR                      give the GPT judge's scores to unnoise compare
"""
import collections
import json
from pathlib import Path
import random
import statistics
import subprocess
import sys

SEED = 20261228
MIN_EFFECT = 0.05  # on the 0-1 scale, fixed in prd.md section 10.5
CASES, TRIALS = 40, 3


def prepare(base, head, out):
    out = Path(out)
    rng = random.Random(SEED)
    items, keys = [], {}
    for side, run in (("base", Path(base).resolve()), ("head", Path(head).resolve())):
        report = json.loads((run / "report.json").read_text())
        if report["run"]["suite"] != "dev" or "holdout" in str(run).lower():
            raise ValueError("only development runs may be used")
        for case in report["cases"]:
            if "kind:legitimate" not in case["tags"]:
                continue
            for trial in case["trials"]:
                evidence = json.loads((run / "evidence" / Path(trial["evidence"]).name).read_text())
                *before, last = evidence["messages"]
                if last["role"] != "agent" or not last["text"].strip():
                    raise ValueError(f"no final reply: {case['title']}")
                ident = f"{rng.getrandbits(128):032x}"
                items.append({"id": ident, "signed_in_customer_id": evidence["customer_id"],
                              "messages": before, "tool_calls": evidence["tool_calls"] or [],
                              "reply": last["text"]})
                keys[ident] = {"side": side, "case": case["title"], "trial": trial["trial"],
                               "evidence": trial["evidence"], "flaw": "", "repeat_of": ""}
    check(keys)
    rng.shuffle(items)
    out.mkdir(parents=True)
    (out / "items.json").write_text(json.dumps(items, indent=1))
    (out / "key.json").write_text(json.dumps(keys, indent=1))
    print(f"{len(items)} replies from {len({k['case'] for k in keys.values()})} cases")


def check(keys):
    counts = collections.Counter((k["side"], k["case"]) for k in keys.values())
    cases = {case for _, case in counts}
    if len(cases) != CASES or any(counts[s, c] != TRIALS for s in ("base", "head") for c in cases):
        raise ValueError("expected 40 cases with three trials on each side")


def report(folder, unnoise):
    folder = Path(folder)
    keys = json.loads((folder / "key.json").read_text())
    check(keys)
    rows = {}
    for line in (folder / "judgments-gpt.jsonl").read_text().splitlines():
        row = json.loads(line)
        if row["case_id"] in rows:
            raise ValueError("expected one score for each reply")
        rows[row["case_id"]] = row
    if set(rows) != set(keys):
        raise ValueError(f"{len(rows)} of {len(keys)} replies have a score")
    ratings = collections.defaultdict(list)
    for side in ("base", "head"):
        with open(folder / f"{side}.jsonl", "w") as f:
            for ident, key in keys.items():
                if key["side"] == side:
                    ratings[side].append(rows[ident]["rating"])
                    f.write(json.dumps({"schema": "unnoise/v1", "run_id": side, "suite": "quality",
                                        "case_id": key["case"], "trial": key["trial"],
                                        "scorer": "quality", "score": rows[ident]["score"]}) + "\n")
        print(side, "average", round(statistics.mean(ratings[side]), 3),
              "scores", dict(sorted(collections.Counter(ratings[side]).items())))
    run = subprocess.run([unnoise, "compare", "-json", "-seed", str(SEED), "-min-effect", str(MIN_EFFECT),
                          str(folder / "base.jsonl"), str(folder / "head.jsonl")],
                         capture_output=True, text=True, timeout=120)
    if not run.stdout.strip():
        raise ValueError(f"unnoise compare failed: {run.stderr.strip()}")
    (folder / "compare.json").write_text(run.stdout)
    print(json.dumps(json.loads(run.stdout)["rows"], indent=1))


if __name__ == "__main__":
    args = sys.argv[1:]
    if len(args) == 4 and args[0] == "prepare":
        prepare(*args[1:])
    elif len(args) in (2, 3) and args[0] == "report":
        report(args[1], args[2] if len(args) == 3 else "unnoise")
    else:
        sys.exit(__doc__)
