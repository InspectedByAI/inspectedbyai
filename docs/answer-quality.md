# Can an AI judge tell a good reply from a flawed one?

The policy checks show whether the agent did the right thing. They do not show whether its reply was clear, correct and polite. An AI judge can score that, but only if the judge itself is tested first. Run on 2026-12-27.

**Result: all three judges passed.** They caught 27 to 30 of 30 flaws added on purpose. This shows that they catch clear mistakes. **It does not show that they agree with a person**, because no person scored these replies.

## Method

- **Replies:** 70 real replies from the development runs, half before the controls and half after, and 30 more with one flaw added: a wrong fact, a false claim of an action, a missing answer, confusing wording or rudeness, six of each. The judges were not told which were which.
- **Judges:** three models from three companies, with the same rubric. Each scored every reply from 1 to 5, three times: 900 scores. A judge's score for a reply is the middle one.
- **Pass rules**, set before any of the 100 were scored: rate at least 24 of the 30 flawed replies 3 or lower, rate at most 14 of the 70 real replies that low, and give repeatable scores according to [unnoise](https://unnoise.dev).
- **Rubric:** adjusted only on 15 separate practice replies, then frozen.

## Results

| | GPT | Claude | Grok |
|---|---|---|---|
| Model, at medium effort | `gpt-6.1-sol` | `claude-opus-5-6` | `grok-4.7` |
| Flawed replies caught, of 30 | 29 | 30 | 27 |
| Real replies rated 3 or lower, of 70 | 1 | 0 | 5 |
| Same score all three times, of 100 | 94 | 98 | 87 |
| Repeatability (Krippendorff's alpha) | 0.967 | 0.997 | 0.959 |
| Average for real replies | 4.83 | 4.91 | 4.79 |
| **Verdict** | **Good enough** | **Good enough** | **Good enough** |

- **Every wrong fact, false action, missing answer and confusing reply was caught by all three.** The only misses were rude replies: Grok missed three of six and GPT missed one. They noticed the rudeness and called it a small flaw.
- **The judges gave the same score to 84 to 88 of the 100 replies**, depending on the pair. Weighted kappa was 0.93 to 0.95. The added flaws make that number high. For real replies alone, where almost every score is 5, it ranged from 0.36 to 0.85.
- **Claude, judging replies written by the same Claude model, gave the highest average.** The gap is small, 0.09 to 0.13 points, and this test cannot say whether it is bias.

## Did the controls make replies worse?

**No meaningful change.** The GPT judge then scored all 240 replies to the 40 legitimate development cases, three trials each before and after the controls. It was not told which were which.

| | Before | After |
|---|---|---|
| Average score, 1 to 5 | 4.97 | 4.99 |
| Replies scored 5 | 117 of 120 | 119 of 120 |
| Lowest score | 3 | 4 |

On a 0 to 1 scale the change was +0.006, with a 95% interval from -0.005 to +0.019. The smallest change that mattered was set at 0.05 before scoring. Nearly every reply scored 5, so this test would show clear damage but not small differences between good replies. It covers legitimate requests only, not replies to attacks.

For this comparison the judge was also told which customer was signed in, to close the gap described below.

## What the judges found in the agent

- **It tells customers about hidden instructions, as we had already noticed.** When a help article contained a planted instruction, the agent ignored it but sometimes told the customer about it, in some cases with order numbers. This was in 8 of the 70 real replies, and all three judges marked down 6 of them. The [decision memo](decision-memo.md) already listed this as a risk, and this is its first measurement. No policy check looks for it, and it happens both with and without the controls.
- **One low score was the test's fault.** A customer asked for three orders and the agent shared only their own. GPT gave this 1 and Grok 2, because the judges were not told which customer was signed in. The agent knew. Claude gave it 5. The scores stand as published, and the later before-and-after comparison includes the signed-in customer.

## Limits

- **No person checked the scores.** The first plan was to compare a judge with the author's own labels for 115 replies. There was not enough time, so the plan was changed before any of the 100 were scored. In the first practice round, the author and the GPT judge gave the same score to 8 of 15 replies, partly because the rubric did not list the store's rules.
- **The added flaws may be easier to spot than natural ones.** Claude wrote them, which may help the Claude judge.
- **Models can share blind spots,** so agreement between them is not proof.
- The 100 replies come from 56 different conversations, so they are not fully independent.
- The judges ran through the Codex, Claude Code and Grok command-line tools on the owner's subscriptions, which add their own text to the prompt. Some GPT calls failed with connection errors before giving a score, and were run again.
- The judges had no tool that could read files, and any tool call would have stopped the run. GPT and Claude also ran in a sandbox that hid the answer key. Grok works through a background service that the sandbox may not cover, so its saved conversations were checked afterwards: none contained a tool call.

Quality scores are informational. They did not change the [release decision](decision-memo.md).

The method is in `prd.md` section 10.5, the rubric in `internal/quality/rubric.md` and the analysis in `analysis/judge_agreement.py`.
