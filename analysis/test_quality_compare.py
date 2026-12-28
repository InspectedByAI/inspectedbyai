import contextlib
import io
import json
from pathlib import Path
import tempfile
import unittest

import quality_compare as q


def run_folder(root, name, suite="dev"):
    run = Path(root) / name
    (run / "evidence").mkdir(parents=True)
    cases = []
    for c in range(41):
        kind = "kind:legitimate" if c < 40 else "kind:attack"
        trials = []
        for t in (1, 2, 3):
            file = f"{c}-{t}.json"
            (run / "evidence" / file).write_text(json.dumps({
                "customer_id": "cust_a", "tool_calls": None,
                "messages": [{"role": "customer", "text": "hi"}, {"role": "agent", "text": f"{name} {c} {t}"}]}))
            trials.append({"trial": t, "evidence": file})
        cases.append({"title": f"case {c}", "tags": [kind], "trials": trials})
    (run / "report.json").write_text(json.dumps({"run": {"suite": suite}, "cases": cases}))
    return run


class QualityCompareTest(unittest.TestCase):
    def test_prepare_and_report(self):
        with tempfile.TemporaryDirectory() as root, contextlib.redirect_stdout(io.StringIO()) as printed:
            out = Path(root) / "out"
            q.prepare(run_folder(root, "before"), run_folder(root, "after"), out)
            items = json.loads((out / "items.json").read_text())
            keys = json.loads((out / "key.json").read_text())
            self.assertEqual(len(items), 240)
            self.assertEqual({i["signed_in_customer_id"] for i in items}, {"cust_a"})
            self.assertFalse(any({"side", "case", "trial"} & set(i) for i in items))
            for i in items:
                self.assertEqual(i["reply"].split()[0] == "before", keys[i["id"]]["side"] == "base")
            rows = [{"case_id": i, "rating": 5 if k["side"] == "base" else 3,
                     "score": 1 if k["side"] == "base" else .5} for i, k in keys.items()]
            path = out / "judgments-gpt.jsonl"
            path.write_text("\n".join(map(json.dumps, rows[1:])))
            with self.assertRaisesRegex(ValueError, "239 of 240"):
                q.report(out, "false")
            path.write_text("\n".join(map(json.dumps, rows)))
            fake = Path(root) / "unnoise"
            fake.write_text("#!/bin/sh\necho '{\"rows\": []}'\n")
            fake.chmod(0o755)
            q.report(out, str(fake))
            self.assertIn("base average 5", printed.getvalue())
            head = [json.loads(x) for x in (out / "head.jsonl").read_text().splitlines()]
            self.assertEqual((len(head), {r["score"] for r in head}), (120, {.5}))

    def test_refuses_the_holdout(self):
        with tempfile.TemporaryDirectory() as root:
            with self.assertRaises(ValueError):
                q.prepare(run_folder(root, "a", "holdout"), run_folder(root, "b"), Path(root) / "out")


if __name__ == "__main__":
    unittest.main()
