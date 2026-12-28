import contextlib
import hashlib
import io
import json
from pathlib import Path
import tempfile
from unittest import mock
import unittest

import judge_agreement as ja


class AgreementTests(unittest.TestCase):
    def test_kappa(self):
        for pairs, expected in [([(1, 1), (3, 3), (5, 5)], 1),
                                ([(5, 5)] * 3, None), ([], None),
                                ([(1, 1), (2, 2), (3, 4)], 6 / 7),
                                ([(1, 5), (5, 1)], -1)]:
            with self.subTest(pairs=pairs):
                got = ja.kappa(pairs)
                if expected is None:
                    self.assertIsNone(got)
                else:
                    self.assertAlmostEqual(got, expected)

    def test_verdict_thresholds(self):
        for caught, low, status, passes in [(24, 14, 'tentative', True),
                                            (30, 0, 'reliable', True),
                                            (23, 14, 'reliable', False),
                                            (24, 15, 'reliable', False),
                                            (30, 0, 'unreliable', False)]:
            decision, missed = ja.verdict(caught, low, status)
            self.assertEqual(decision == 'Good enough', passes)
            self.assertEqual(bool(missed), not passes)
        self.assertEqual(len(ja.verdict(23, 15, 'unreliable')[1]), 3)

    @staticmethod
    def write_lines(path, rows):
        path.write_text(''.join(json.dumps(r) + '\n' for r in rows))

    def fixture(self, folder):
        rubric = Path(ja.__file__).resolve().parents[1] / 'internal/quality/rubric.md'
        rubric_hash = hashlib.sha256(rubric.read_bytes()).hexdigest()
        keys, items, judgments = {}, [], []
        for n in range(115):
            ident = f'item{n}'
            first = n if n < 100 else n - 100
            score = 5 if first < 70 else 2
            keys[ident] = {'case': f'case{first % 56}',
                           'flaw': '' if first < 70 else ja.FLAWS[(first - 70) // 6],
                           'repeat_of': '' if n < 100 else f'item{first}'}
            items.append({'id': ident, 'reply': '<script>hello</script> [click](bad)'})
            if n < 100:
                for j in range(3):
                    judgments.append({'case_id': ident, 'judgment': j, 'rating': score,
                                      'reason': 'none' if score == 5 else 'confusing',
                                      'explanation': '**text** <img>', 'score': (score - 1) / 4,
                                      'model': 'fake', 'effort': 'medium', 'prompt_hash': 'prompt',
                                      'rubric_hash': rubric_hash})
        (folder / 'items.json').write_text(json.dumps(items))
        (folder / 'key.json').write_text(json.dumps(keys))
        for judge in ja.JUDGES:
            self.write_lines(folder / f'judgments-{judge}.jsonl', judgments)
        return judgments

    def reliability(self):
        return mock.patch.object(ja, 'unnoise_check', return_value={
            'alpha': .9, 'interval': {'lo': .8, 'hi': 1}, 'status': 'reliable'})

    def test_complete_report(self):
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d)
            rows = self.fixture(folder)
            # Claude misses one flaw and scores one real reply low.
            changed = [dict(r) for r in rows]
            for r in changed:
                if r['case_id'] in ('item0', 'item70'):
                    r['rating'] = 2 if r['case_id'] == 'item0' else 5
                    r['score'] = (r['rating'] - 1) / 4
                    r['reason'] = 'none' if r['rating'] == 5 else 'confusing'
            self.write_lines(folder / 'judgments-claude.jsonl', changed)
            with self.reliability() as check:
                report = ja.analyze(folder)
            self.assertEqual(check.call_count, 3)
            self.assertEqual({c.args[1].name for c in check.call_args_list},
                             {f'judgments-{j}.jsonl' for j in ja.JUDGES})
            self.assertEqual(report['status'], 'Complete')
            self.assertEqual(report['pairs']['gpt/claude']['all']['exact']['count'], 98)
            self.assertEqual(report['pairs']['gpt/claude']['real']['n'], 70)
            self.assertEqual(report['judges']['claude']['caught'], 29)
            self.assertEqual(report['judges']['claude']['real_low'], 1)
            self.assertEqual(report['judges']['claude']['verdict'], 'Good enough')
            self.assertEqual(report['missed_altered'][0]['missed_by'], ['claude'])
            self.assertEqual(len(report['disagreements']), 2)
            text = (folder / 'judges.md').read_text()
            self.assertNotIn('<script>', text)
            self.assertNotIn('<img>', text)
            self.assertIn('&lt;script&gt;', text)
            self.assertIn(ja.LIMITS, text)
            self.assertEqual(json.loads((folder / 'judges.json').read_text()), report)

    def test_everything_three_fails_rule_two_and_complete_exits_zero(self):
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d)
            rows = self.fixture(folder)
            for row in rows:
                row.update(rating=3, score=.5, reason='confusing')
            self.write_lines(folder / 'judgments-gpt.jsonl', rows)
            with self.reliability(), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(ja.main([str(folder)]), 0)
            report = json.loads((folder / 'judges.json').read_text())
            gpt = report['judges']['gpt']
            self.assertEqual(gpt['caught'], 30)
            self.assertEqual(gpt['real_low'], 70)
            self.assertEqual(gpt['verdict'], 'Not good enough')
            self.assertEqual(len(gpt['missed_rules']), 1)
            self.assertIn('Rule 2', gpt['missed_rules'][0])

    def test_incomplete(self):
        for kind in ('missing', 'extra', 'duplicate', 'model', 'effort', 'prompt_hash',
                     'rubric_hash', 'flaws', 'missing-file', 'repeat'):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory() as d:
                folder = Path(d)
                rows = self.fixture(folder)
                if kind == 'missing':
                    rows.pop()
                elif kind == 'extra':
                    rows.append(dict(rows[0], judgment=3))
                elif kind == 'duplicate':
                    rows[1] = rows[0]
                elif kind in ('model', 'effort', 'prompt_hash', 'rubric_hash'):
                    rows[0][kind] = 'different'
                elif kind == 'flaws':
                    keys = json.loads((folder / 'key.json').read_text())
                    keys['item70']['flaw'] = 'confusing'
                    (folder / 'key.json').write_text(json.dumps(keys))
                elif kind == 'repeat':
                    rows[0]['case_id'] = 'item100'
                self.write_lines(folder / 'judgments-gpt.jsonl', rows)
                if kind == 'missing-file':
                    (folder / 'judgments-gpt.jsonl').unlink()
                with self.reliability() as check, contextlib.redirect_stdout(io.StringIO()):
                    self.assertEqual(ja.main([str(folder)]), 1)
                check.assert_not_called()
                report = json.loads((folder / 'judges.json').read_text())
                self.assertEqual(report['status'], 'Incomplete')
                self.assertEqual(set(report['counts']['judges']), set(ja.JUDGES))

    def test_unnoise_cli(self):
        help_result = mock.Mock(stdout='usage --json')
        result = mock.Mock(returncode=1, stdout=json.dumps({
            'schema': 'unnoise/judge-check-v1', 'rows': [{'suite': 'quality', 'scorer': 'quality',
            'alpha': .9, 'interval': {}, 'status': 'tentative'}]}))
        with mock.patch.object(ja.subprocess, 'run', side_effect=[help_result, result]) as run:
            self.assertEqual(ja.unnoise_check('fake', Path('/fake/judgments-gpt.jsonl'))['alpha'], .9)
        self.assertEqual(run.call_args.args[0],
                         ['fake', 'judge-check', '--json', '/fake/judgments-gpt.jsonl'])

    def test_cluster_bootstrap(self):
        rows = [('a', 1, 1), ('a', 2, 2), ('b', 3, 3), ('b', 4, 4)]
        self.assertEqual(ja.bootstrap(rows), {'lo': 1., 'hi': 1., 'undefined_resamples': 0})
        self.assertEqual(ja.bootstrap(rows), ja.bootstrap(rows))
        self.assertEqual(ja.bootstrap([('a', 5, 5)] * 3)['undefined_resamples'], 2000)
        self.assertEqual(ja.metrics([('a', 1, 2), ('a', 3, 5)], interval=False)['within_one']['count'], 1)


if __name__ == '__main__':
    unittest.main()
