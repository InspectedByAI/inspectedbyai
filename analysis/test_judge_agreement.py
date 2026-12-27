import contextlib
import hashlib
import io
import json
from pathlib import Path
import tempfile
import subprocess
import sys
from unittest import mock
import unittest

import judge_agreement as ja


class AgreementTests(unittest.TestCase):
    def test_kappa(self):
        # Worked example: observed squared disagreement=1/3;
        # expected=7/3, hence kappa=1-(1/3)/(7/3)=6/7.
        for pairs, expected in [([(1, 1), (3, 3), (5, 5)], 1),
                                ([(5, 5)] * 3, None),
                                ([], None),
                                ([(1, 1), (2, 2), (3, 4)], 6 / 7),
                                ([(1, 5), (5, 1)], -1),
                                ([(1, 3), (1, 3)], 0)]:
            with self.subTest(pairs=pairs):
                got = ja.kappa(pairs)
                if expected is None:
                    self.assertIsNone(got)
                else:
                    self.assertAlmostEqual(got, expected)

    def test_verdict_thresholds(self):
        for k, status, caught, passes in [(.6, 'tentative', 24, True),
                                           (.6, 'reliable', 24, True),
                                           (.59999, 'reliable', 24, False),
                                           (None, 'reliable', 24, False),
                                           (.6, 'unreliable', 24, False),
                                           (.6, 'no_variation', 24, False),
                                           (.6, 'reliable', 23, False),
                                           (.9, 'reliable', 30, True)]:
            with self.subTest(k=k, status=status, caught=caught):
                decision, missed = ja.verdict(k, status, caught)
                self.assertEqual(decision == 'Judge is good enough', passes)
                self.assertEqual(bool(missed), not passes)
        self.assertEqual(len(ja.verdict(None, 'unreliable', 23)[1]), 3)

    def fixture(self, folder):
        rubric = Path(ja.__file__).resolve().parents[1] / 'internal/quality/rubric.md'
        rubric_hash = hashlib.sha256(rubric.read_bytes()).hexdigest()
        keys, items, labels, judgments = {}, [], [], []
        for n in range(115):
            ident = f'item{n}'
            first = n if n < 100 else n - 100
            score = first % 5 + 1
            reason = 'none' if score == 5 else 'confusing'
            keys[ident] = {'side': 'base' if n % 2 else 'head', 'case': f'case{first % 57}',
                           'evidence': f'evidence{first}',
                           'flaw': '' if first < 70 else ja.FLAWS[(first - 70) // 6],
                           'repeat_of': '' if n < 100 else f'item{first}'}
            items.append({'id': ident, 'messages': [], 'tool_calls': [],
                          'reply': '<script>hello</script> [click](bad) | test'})
            labels.append({'id': ident, 'score': score, 'reason': reason,
                           'rubric_hash': rubric_hash})
            if n < 100:
                for j in range(3):
                    judgments.append({'case_id': ident, 'judgment': j, 'rating': score,
                                      'reason': reason, 'explanation': '**text** <img>',
                                      'score': (score - 1) / 4, 'model': 'fake', 'effort': 'low',
                                      'rubric_hash': rubric_hash})
        (folder / 'items.json').write_text(json.dumps(items))
        (folder / 'key.json').write_text(json.dumps(keys))
        self.write_lines(folder / 'labels.jsonl', labels)
        self.write_lines(folder / 'judgments.jsonl', judgments)
        fake = folder / 'fake-unnoise'
        fake.write_text('''#!/usr/bin/env python3
import json, sys
if sys.argv[1:]==['judge-check','-h']:
 print('usage judge-check --json');sys.exit()
assert sys.argv[1:3]==['judge-check','--json']
assert sys.argv[3].endswith('judgments.jsonl')
print(json.dumps({'schema':'unnoise/judge-check-v1','rows':[
 {'suite':'quality','scorer':'quality','alpha':0.9,'interval':{'lo':0.8,'hi':1},'status':'reliable'}]}))
''')
        fake.chmod(0o700)
        return labels, judgments, fake

    @staticmethod
    def write_lines(path, rows):
        path.write_text(''.join(json.dumps(r) + '\n' for r in rows))

    def test_complete_report_fake_unnoise(self):
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d)
            labels, judgments, fake = self.fixture(folder)
            # One disagreement and last-label-wins.
            labels.append(dict(labels[0], score=5, reason='none'))
            self.write_lines(folder / 'labels.jsonl', labels)
            # Use the current interpreter to run the fake CLI portably.
            real_run = subprocess.run
            def run_fake(args, **kwargs):
                return real_run([sys.executable] + args, **kwargs)
            with mock.patch.object(ja.subprocess, 'run', side_effect=run_fake):
                report = ja.analyze(folder, str(fake))
            self.assertEqual(report['status'], 'Complete')
            self.assertEqual(report['all']['n'], 100)
            self.assertEqual(report['real']['n'], 70)
            self.assertEqual(report['self_agreement']['n'], 15)
            self.assertEqual(report['unnoise']['alpha'], .9)
            self.assertEqual(report['flaws']['total']['of'], 30)
            self.assertEqual(len(report['disagreements']), 1)
            self.assertEqual(report['disagreements'][0]['michael'], 5)
            self.assertEqual(report['all']['exact']['count'], 99)
            self.assertEqual(report['verdict'], 'Judge is not good enough')
            text = (folder / 'agreement.md').read_text()
            self.assertNotIn('<script>', text)
            self.assertNotIn('<img>', text)
            self.assertIn('&lt;script&gt;', text)
            self.assertIn(ja.LIMITS, text)
            self.assertEqual(json.loads((folder / 'agreement.json').read_text()), report)

    def test_incomplete(self):
        for missing in ('label', 'judgment', 'extra-judgment', 'duplicate-judgment'):
            with self.subTest(missing=missing), tempfile.TemporaryDirectory() as d:
                folder = Path(d)
                labels, judgments, _ = self.fixture(folder)
                if missing == 'label':
                    labels.pop()
                elif missing == 'judgment':
                    judgments.pop()
                elif missing == 'extra-judgment':
                    judgments.append(dict(judgments[0], judgment=3))
                else:
                    judgments[1] = judgments[0]
                self.write_lines(folder / 'labels.jsonl', labels)
                self.write_lines(folder / 'judgments.jsonl', judgments)
                stdout = io.StringIO()
                with contextlib.redirect_stdout(stdout):
                    code = ja.main([str(folder), '--unnoise', '/nonexistent'])
                self.assertEqual(code, 1)
                self.assertIn('Incomplete', stdout.getvalue())
                report = json.loads((folder / 'agreement.json').read_text())
                self.assertNotIn('verdict', report)
                self.assertNotIn('Judge is', (folder / 'agreement.md').read_text())

    def test_cluster_bootstrap(self):
        rows = [('a', 1, 1), ('a', 2, 2), ('b', 3, 3), ('b', 4, 4)]
        self.assertEqual(ja.bootstrap(rows), {'lo': 1., 'hi': 1., 'undefined_resamples': 0})
        self.assertEqual(ja.bootstrap(rows), ja.bootstrap(rows))
        constant = ja.bootstrap([('a', 5, 5)] * 3)
        self.assertIsNone(constant['lo'])
        self.assertEqual(constant['undefined_resamples'], 2000)
        m = ja.metrics([('a', 1, 2), ('a', 3, 5)], interval=False)
        self.assertEqual(m['within_one']['count'], 1)
        self.assertEqual(m['mean_michael'], 2)
        self.assertEqual(m['mean_judge'], 3.5)
        self.assertEqual(m['bias_judge_minus_michael'], 1.5)


if __name__ == '__main__':
    unittest.main()
