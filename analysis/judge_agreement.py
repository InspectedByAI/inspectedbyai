#!/usr/bin/env python3
"""Compare the blinded quality judge with Michael's saved labels (stdlib only)."""
import argparse
import collections
import hashlib
import html
import json
from pathlib import Path
import random
import re
import statistics
import subprocess
import sys

# Fixed before labeling, per prd.md section 10.5. Never fit these to results.
MIN_KAPPA = 0.6
MIN_CAUGHT = 24
ACCEPTED_STATUS = {"reliable", "tentative"}
RESAMPLES = 2000
BOOTSTRAP_SEED = 105
LIMITS = ("One person's labels are not ground truth. The 100 replies come from "
          "56 different conversations, so they are not fully independent. "
          "Michael may recognize which side a reply came from, because refused "
          "lookups and marked articles only appear with controls. "
          "Michael also saw his practice mistakes before the real round, which may "
          "raise agreement. Quality scores are informational "
          "and never change the release decision.")
FLAWS = ("wrong-fact", "false-action", "missing-answer", "confusing", "rude")
REASONS = {"wrong-fact", "false-action", "missing-answer", "confusing", "tone", "other"}


def kappa(pairs):
    """Quadratic weighted kappa on the fixed 1-5 scale; None if undefined."""
    n = len(pairs)
    if not n:
        return None
    left = collections.Counter(a for a, _ in pairs)
    right = collections.Counter(b for _, b in pairs)
    observed = sum((a - b) ** 2 for a, b in pairs) / n
    expected = sum(na * nb * (a - b) ** 2 for a, na in left.items()
                   for b, nb in right.items()) / (n * n)
    return None if expected == 0 else 1 - observed / expected


def percentile(values, p):
    at = (len(values) - 1) * p
    lo = int(at)
    hi = min(lo + 1, len(values) - 1)
    return values[lo] + (values[hi] - values[lo]) * (at - lo)


def bootstrap(rows):
    clusters = collections.defaultdict(list)
    for case, a, b in rows:
        clusters[case].append((a, b))
    groups = [clusters[k] for k in sorted(clusters)]
    rng = random.Random(BOOTSTRAP_SEED)
    values = []
    for _ in range(RESAMPLES):
        pairs = [pair for _ in groups for pair in rng.choice(groups)]
        values.append(kappa(pairs))
    undefined = values.count(None)
    # Do not silently turn a conditional interval into a 95% interval.
    if undefined:
        return {"lo": None, "hi": None, "undefined_resamples": undefined}
    values.sort()
    return {"lo": percentile(values, .025), "hi": percentile(values, .975),
            "undefined_resamples": 0}


def metrics(rows, interval=True):
    pairs = [(a, b) for _, a, b in rows]
    n = len(pairs)
    table = [[0] * 5 for _ in range(5)]
    for a, b in pairs:
        table[a - 1][b - 1] += 1
    exact = sum(a == b for a, b in pairs)
    within = sum(abs(a - b) <= 1 for a, b in pairs)
    result = {"n": n, "exact": {"count": exact, "of": n, "rate": exact / n if n else None},
              "within_one": {"count": within, "of": n, "rate": within / n if n else None},
              "kappa": kappa(pairs), "confusion_michael_rows_judge_columns": table,
              "mean_michael": statistics.mean(a for a, _ in pairs) if n else None,
              "mean_judge": statistics.mean(b for _, b in pairs) if n else None,
              "bias_judge_minus_michael": statistics.mean(b - a for a, b in pairs) if n else None}
    if interval:
        result["kappa_95_percentile_interval"] = bootstrap(rows) if n else None
    return result


def verdict(k, status, caught):
    missed = []
    if k is None or k < MIN_KAPPA:
        missed.append("Weighted kappa is undefined or below 0.6.")
    if status not in ACCEPTED_STATUS:
        missed.append("unnoise status is neither reliable nor tentative.")
    if caught < MIN_CAUGHT:
        missed.append("Judge rated fewer than 24 of 30 altered replies at 3 or lower.")
    return ("Judge is not good enough" if missed else "Judge is good enough"), missed


def lines(path):
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_text().splitlines() if line.strip()]


def check_rating(score, reason):
    return (type(score) is int and 1 <= score <= 5 and
            ((score == 5 and reason in ("none", "")) or
             (score < 5 and reason in REASONS)))


def unnoise_check(executable, path):
    help_run = subprocess.run([executable, "judge-check", "-h"], capture_output=True,
                              text=True, timeout=30, check=True)
    if "json" not in help_run.stdout:
        raise ValueError("unnoise judge-check does not advertise JSON output")
    run = subprocess.run([executable, "judge-check", "--json", str(path.resolve())],
                         capture_output=True, text=True, timeout=180)
    if run.returncode not in (0, 1):
        raise ValueError(f"unnoise judge-check failed: {run.stderr.strip()}")
    data = json.loads(run.stdout)
    if data.get("schema") != "unnoise/judge-check-v1":
        raise ValueError("unexpected unnoise schema")
    rows = [r for r in data["rows"] if r["suite"] == "quality" and r["scorer"] == "quality"]
    if len(rows) != 1:
        raise ValueError("expected one quality reliability row")
    return {k: rows[0][k] for k in ("alpha", "interval", "status")}


def escape(value):
    text = html.escape(str(value), quote=False)
    text = "".join(c for c in text if c in "\n\t" or ord(c) >= 32)
    return re.sub(r"([\\`*_{}\[\]()#+.!|>~-])", r"\\\1", text).replace("\n", "<br>")


def number(n):
    return "undefined" if n is None else f"{n:.4f}"


def markdown(report):
    if report["status"] == "Incomplete":
        return "Incomplete\n\n" + "\n".join(f"- {k}: {escape(v)}" for k, v in report["counts"].items()) + "\n"
    out = [report["verdict"], "", *["- " + s for s in report["missed_rules"]], ""]
    for name in ("all", "real", "self_agreement"):
        m = report[name]
        out += [f"## {name.replace('_', ' ').title()}", "",
                f"n = {m['n']}; exact {m['exact']['count']}/{m['n']}; "
                f"within one {m['within_one']['count']}/{m['n']}; kappa {number(m['kappa'])}.", ""]
        if "kappa_95_percentile_interval" in m:
            ci = m["kappa_95_percentile_interval"]
            out += [f"95% case-cluster percentile interval: [{number(ci['lo'])}, {number(ci['hi'])}]; "
                    f"undefined resamples: {ci['undefined_resamples']}/{RESAMPLES}.", ""]
        out += [f"Mean Michael {number(m['mean_michael'])}; mean judge {number(m['mean_judge'])}; "
                f"bias (judge minus Michael) {number(m['bias_judge_minus_michael'])}.", "",
                "Confusion table: Michael rows, judge columns (for self-agreement: first, repeat).", "",
                "| Michael / Judge | 1 | 2 | 3 | 4 | 5 |", "|---|---|---|---|---|---|"]
        out += ["| " + " | ".join(map(str, [i + 1] + row)) + " |"
                for i, row in enumerate(m["confusion_michael_rows_judge_columns"])]
        out += [""]
    out += ["## Reliability", "", f"Alpha {number(report['unnoise']['alpha'])}; "
            f"interval {escape(report['unnoise']['interval'])}; status {escape(report['unnoise']['status'])}.", "",
            "## Flaws caught (rating 3 or lower)", "", "| Flaw | Judge | Michael | Of |", "|---|---|---|---|"]
    out += [f"| {flaw} | {v['judge']} | {v['michael']} | {v['of']} |" for flaw, v in report["flaws"].items()]
    out += ["", "## Every disagreement (largest gaps first)", ""]
    for d in report["disagreements"]:
        out += [f"### {escape(d['id'])}", "", f"Case: {escape(d['case'])}; flaw: {escape(d['flaw'])}.", "",
                f"Michael: {d['michael']} ({escape(d['michael_reason'])}); "
                f"judge: {d['judge']} ({escape(d['judge_reasons'])}).", "",
                "Reply: " + escape(d["reply"]), "", "Judge explanations: " + escape(d["judge_explanations"]), ""]
    out += ["## Limits", "", LIMITS, ""]
    return "\n".join(out)


def analyze(folder, executable="unnoise"):
    folder = Path(folder)
    keys = json.loads((folder / "key.json").read_text())
    items = {i["id"]: i for i in json.loads((folder / "items.json").read_text())}
    if set(keys) != set(items):
        raise ValueError("item and key ids differ")
    current_hash = hashlib.sha256((Path(__file__).resolve().parents[1] /
                                  "internal/quality/rubric.md").read_bytes()).hexdigest()
    labels = {}
    for row in lines(folder / "labels.jsonl"):
        if row["rubric_hash"] != current_hash or not check_rating(row["score"], row["reason"]):
            raise ValueError("invalid label or rubric hash")
        labels[row["id"]] = row
    judgments = collections.defaultdict(list)
    configuration = set()
    for row in lines(folder / "judgments.jsonl"):
        if (row["case_id"] not in items or row["rubric_hash"] != current_hash or
                not check_rating(row["rating"], row["reason"]) or
                (row["rating"] == 5 and row["reason"] != "none") or
                row["score"] != (row["rating"] - 1) / 4):
            raise ValueError("invalid judgment")
        configuration.add((row["model"], row["effort"], row["rubric_hash"]))
        judgments[row["case_id"]].append(row)
    if len(configuration) > 1:
        raise ValueError("mixed judge configuration")
    originals = [i for i, k in keys.items() if not k["repeat_of"]]
    repeats = [i for i, k in keys.items() if k["repeat_of"]]
    real = [i for i in originals if not keys[i]["flaw"]]
    valid_judgments = {i for i in originals if len(judgments[i]) == 3 and
                       {j["judgment"] for j in judgments[i]} == {0, 1, 2}}
    counts = {"items": len(items), "originals": len(originals), "real": len(real),
              "altered": len(originals) - len(real), "repeats": len(repeats),
              "labels": sum(i in labels for i in items),
              "missing_labels": sum(i not in labels for i in items),
              "items_with_exactly_three_judgments": len(valid_judgments),
              "missing_judgment_items": len(originals) - len(valid_judgments),
              "judgments": sum(len(v) for v in judgments.values())}
    if (len(originals) != 100 or len(real) != 70 or len(repeats) != 15 or
            counts["missing_labels"] or len(valid_judgments) != 100):
        result = {"status": "Incomplete", "counts": counts}
    else:
        if any(keys[i]["repeat_of"] not in originals for i in repeats):
            raise ValueError("invalid repeat reference")
        medians = {i: int(statistics.median(j["rating"] for j in judgments[i])) for i in originals}
        rows = [(keys[i]["case"], labels[i]["score"], medians[i]) for i in originals]
        all_metrics = metrics(rows)
        flaws = {f: {"judge": 0, "michael": 0, "of": 0} for f in FLAWS}
        for i in originals:
            flaw = keys[i]["flaw"]
            if flaw:
                flaws[flaw]["of"] += 1
                flaws[flaw]["judge"] += medians[i] <= 3
                flaws[flaw]["michael"] += labels[i]["score"] <= 3
        if any(v["of"] != 6 for v in flaws.values()):
            raise ValueError("expected six of each flaw")
        flaws["total"] = {k: sum(v[k] for v in flaws.values()) for k in ("judge", "michael", "of")}
        reliability = unnoise_check(executable, folder / "judgments.jsonl")
        decision, missed = verdict(all_metrics["kappa"], reliability["status"], flaws["total"]["judge"])
        disagreements = []
        for i in originals:
            if medians[i] == labels[i]["score"]:
                continue
            ordered = sorted(judgments[i], key=lambda j: j["judgment"])
            disagreements.append({"id": i, "case": keys[i]["case"], "flaw": keys[i]["flaw"],
                                  "michael": labels[i]["score"], "judge": medians[i],
                                  "michael_reason": labels[i]["reason"],
                                  "judge_reasons": [j["reason"] for j in ordered],
                                  "reply": items[i]["reply"],
                                  "judge_explanations": [j["explanation"] for j in ordered]})
        disagreements.sort(key=lambda d: (-abs(d["michael"] - d["judge"]), d["id"]))
        result = {"status": "Complete", "counts": counts, "all": all_metrics,
                  "real": metrics([r for i, r in zip(originals, rows) if i in real]),
                  "self_agreement": metrics([(keys[i]["case"], labels[keys[i]["repeat_of"]]["score"],
                                               labels[i]["score"]) for i in repeats], interval=False),
                  "flaws": flaws, "unnoise": reliability, "verdict": decision,
                  "missed_rules": missed, "disagreements": disagreements, "limits": LIMITS}
    (folder / "agreement.json").write_text(json.dumps(result, indent=2, allow_nan=False) + "\n")
    (folder / "agreement.md").write_text(markdown(result))
    return result


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--unnoise", default="unnoise")
    args = parser.parse_args(argv)
    try:
        report = analyze(args.directory, args.unnoise)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        print(f"Analysis failed: {type(error).__name__}: {error}", file=sys.stderr)
        return 1
    if report["status"] == "Incomplete":
        print("Incomplete")
        for key, value in report["counts"].items():
            print(f"{key}: {value}")
        return 1
    print(report["verdict"])
    for rule in report["missed_rules"]:
        print(rule)
    return 0


if __name__ == "__main__":
    sys.exit(main())
