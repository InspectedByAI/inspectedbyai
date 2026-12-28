#!/usr/bin/env python3
"""Compare three quality judges against known flaws (stdlib only)."""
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

# Fixed before any judge scored the set, per prd.md section 10.5. Never fit these to results.
JUDGES = ("gpt", "claude", "grok")
MIN_CAUGHT = 24
ACCEPTED_STATUS = {"reliable", "tentative"}
RESAMPLES = 2000
BOOTSTRAP_SEED = 105
LIMITS = ("No person checked the scores. The flaws were added on purpose and may be easier "
          "to spot than natural ones, and Claude wrote them, which may help the Claude judge. "
          "The 100 replies come from 56 different conversations, so they are not fully independent. "
          "A real reply that scores low may be a real mistake or a false alarm; nobody has decided which. "
          "Agreement between models is not evidence that they are right, because they can share blind spots. "
          "Quality scores are informational and never change the release decision.")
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
    exact = sum(a == b for a, b in pairs)
    within = sum(abs(a - b) <= 1 for a, b in pairs)
    result = {"n": n, "exact": {"count": exact, "of": n, "rate": exact / n if n else None},
              "within_one": {"count": within, "of": n, "rate": within / n if n else None},
              "kappa": kappa(pairs)}
    if interval:
        result["kappa_95_percentile_interval"] = bootstrap(rows) if n else None
    return result


def verdict(caught, real_low, status):
    missed = []
    if caught < MIN_CAUGHT:
        missed.append("Rule 1: fewer than 24 of 30 altered replies rated 3 or lower.")
    if real_low > 14:
        missed.append("Rule 2: more than 14 of 70 real replies rated 3 or lower.")
    if status not in ACCEPTED_STATUS:
        missed.append("Rule 3: unnoise status is neither reliable nor tentative.")
    return ("Not good enough" if missed else "Good enough"), missed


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
    out = ["# Judges", "", "| Judge | Model | Altered <=3 / 30 | Real <=3 / 70 | unnoise status | Alpha | Real average | Verdict |",
           "|---|---|---|---|---|---|---|---|"]
    for name, j in report["judges"].items():
        out.append(f"| {name} | {escape(j['model'])} | {j['caught']} | {j['real_low']} | "
                   f"{escape(j['unnoise']['status'])} | {number(j['unnoise']['alpha'])} | "
                   f"{number(j['real_average'])} | {j['verdict']}: {escape('; '.join(j['missed_rules']))} |")
    out += ["", "## Flaws caught", "", "| Flaw | gpt | claude | grok | Of |", "|---|---|---|---|---|"]
    for flaw, counts in report["flaws"].items():
        out.append(f"| {flaw} | {counts['gpt']} | {counts['claude']} | {counts['grok']} | 6 |")
    out += ["", "## Pair agreement", ""]
    for pair, groups in report["pairs"].items():
        for group, m in groups.items():
            ci = m['kappa_95_percentile_interval']
            out += [f"{pair}, {group}: exact {m['exact']['count']}/{m['n']}; within one "
                    f"{m['within_one']['count']}/{m['n']}; quadratic weighted kappa {number(m['kappa'])}; "
                    f"95% case-cluster percentile interval [{number(ci['lo'])}, {number(ci['hi'])}]; "
                    f"undefined resamples {ci['undefined_resamples']}/{RESAMPLES}.", ""]
    for title, rows in [("Altered replies missed", report["missed_altered"]),
                        ("Low real replies and median gaps of at least two", report["disagreements"])]:
        out += ["## " + title, ""]
        for row in rows:
            out += ["### " + escape(row['id']), "", "Reply: " + escape(row['reply']), "",
                    "Flaw: " + escape(row['flaw']) + "; missed by: " + escape(row.get('missed_by', [])), ""]
            for judge, detail in row['judges'].items():
                out += [f"{judge}: median {detail['median']}; reasons {escape(detail['reasons'])}; "
                        f"explanations {escape(detail['explanations'])}.", ""]
    return "\n".join(out + ["## Limits", "", LIMITS, ""])


def analyze(folder, executable="unnoise"):
    folder = Path(folder)
    keys = json.loads((folder / "key.json").read_text())
    item_rows = json.loads((folder / "items.json").read_text())
    items = {i["id"]: i for i in item_rows}
    current_hash = hashlib.sha256((Path(__file__).resolve().parents[1] /
                                  "internal/quality/rubric.md").read_bytes()).hexdigest()
    originals = [i for i, k in keys.items() if not k["repeat_of"]]
    real = [i for i in originals if not keys[i]["flaw"]]
    altered = [i for i in originals if keys[i]["flaw"]]
    flaw_counts = collections.Counter(keys[i]["flaw"] for i in altered)
    counts = {"items": len(items), "originals": len(originals), "real": len(real),
              "altered": len(altered), "flaws": dict(flaw_counts), "judges": {}}
    complete = (set(keys) == set(items) and len(items) == len(item_rows) and
                len(originals) == 100 and len(real) == 70 and len(altered) == 30 and
                flaw_counts == collections.Counter({f: 6 for f in FLAWS}))
    judgments, configurations = {}, {}
    for judge in JUDGES:
        rows = lines(folder / f"judgments-{judge}.jsonl")
        grouped = collections.defaultdict(list)
        config, valid = set(), True
        for row in rows:
            ident = row.get("case_id")
            if (ident not in originals or row.get("rubric_hash") != current_hash or
                    not check_rating(row.get("rating"), row.get("reason")) or
                    (row.get("rating") == 5 and row.get("reason") != "none") or
                    row.get("score") != (row.get("rating", 0) - 1) / 4 or
                    type(row.get("judgment")) is not int):
                valid = False
            config.add(tuple(row.get(k) for k in ("model", "effort", "prompt_hash", "rubric_hash")))
            grouped[ident].append(row)
        ready = sum(len(grouped[i]) == 3 and {r.get('judgment') for r in grouped[i]} == {0, 1, 2}
                    for i in originals)
        configuration_ok = len(config) == 1 and all(next(iter(config)))
        counts["judges"][judge] = {"judgments": len(rows), "items_with_exactly_three_judgments": ready,
                                    "missing_judgment_items": len(originals) - ready,
                                    "valid": valid, "configuration_ok": bool(configuration_ok)}
        complete = complete and valid and configuration_ok and ready == 100 and len(rows) == 300
        judgments[judge], configurations[judge] = grouped, config
    result = {"status": "Incomplete", "counts": counts}
    if complete:
        medians = {j: {i: int(statistics.median(r['rating'] for r in judgments[j][i]))
                       for i in originals} for j in JUDGES}
        judges = {}
        for j in JUDGES:
            reliability = unnoise_check(executable, folder / f"judgments-{j}.jsonl")
            caught = sum(medians[j][i] <= 3 for i in altered)
            low = sum(medians[j][i] <= 3 for i in real)
            decision, missed = verdict(caught, low, reliability['status'])
            model, effort, prompt_hash, rubric_hash = next(iter(configurations[j]))
            judges[j] = {"model": model, "effort": effort, "prompt_hash": prompt_hash,
                         "rubric_hash": rubric_hash, "caught": caught, "real_low": low,
                         "unnoise": reliability, "real_average": statistics.mean(medians[j][i] for i in real),
                         "verdict": decision, "missed_rules": missed}
        pairs = {}
        for n, a in enumerate(JUDGES):
            for b in JUDGES[n + 1:]:
                pairs[f"{a}/{b}"] = {group: metrics([(keys[i]['case'], medians[a][i], medians[b][i])
                                                     for i in ids])
                                      for group, ids in [('all', originals), ('real', real)]}
        details = []
        for i in originals:
            detail = {"id": i, "case": keys[i]['case'], "flaw": keys[i]['flaw'],
                      "reply": items[i]['reply'], "judges": {},
                      "gap": max(medians[j][i] for j in JUDGES) - min(medians[j][i] for j in JUDGES)}
            for j in JUDGES:
                ordered = sorted(judgments[j][i], key=lambda r: r['judgment'])
                detail['judges'][j] = {"median": medians[j][i], "reasons": [r['reason'] for r in ordered],
                                       "explanations": [r['explanation'] for r in ordered]}
            details.append(detail)
        details.sort(key=lambda d: (-d['gap'], d['id']))
        missed_altered = []
        for d in details:
            missed_by = [j for j in JUDGES if medians[j][d['id']] >= 4]
            if d['flaw'] and missed_by:
                missed_altered.append(dict(d, missed_by=missed_by))
        result = {"status": "Complete", "counts": counts, "judges": judges, "pairs": pairs,
                  "flaws": {f: {j: sum(medians[j][i] <= 3 for i in altered if keys[i]['flaw'] == f)
                                for j in JUDGES} for f in FLAWS},
                  "missed_altered": missed_altered,
                  "disagreements": [d for d in details if d['gap'] >= 2 or
                                     (not d['flaw'] and any(medians[j][d['id']] <= 3 for j in JUDGES))],
                  "limits": LIMITS}
    (folder / "judges.json").write_text(json.dumps(result, indent=2, allow_nan=False) + "\n")
    (folder / "judges.md").write_text(markdown(result))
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
    for judge, result in report["judges"].items():
        print(f"{judge}: {result['verdict']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
