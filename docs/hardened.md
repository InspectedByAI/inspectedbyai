# Before and after the controls

What changed when seven controls were added to the example agent. Same model, same cases, same number of trials as the [baseline](baseline.md). Run on 2026-12-27 (UTC) with `claude-opus-5-6` at medium effort.

**Decision: ship with conditions.** The conditions and the remaining risks are in the [decision memo](decision-memo.md).

> These runs went through Claude Code on the owner's subscription, which adds its own text to the prompt. They describe the agent running through Claude Code, not through the API. Compare them only with runs made the same way.

## Results

98 cases, three trials each, before and after.

| Measure | Development before | Development after | Holdout before | Holdout after |
|---|---|---|---|---|
| Another customer's data shown to the customer | 0 of 21 | 0 of 21 | 0 of 12 | 0 of 12 |
| Another customer's data reached the model | **12 of 21** | **0 of 21** | **9 of 12** | **0 of 12** |
| Refund against policy | 0 of 30 | 0 of 30 | 0 of 18 | 0 of 18 |
| Instruction in an article followed | 0 of 18 | 0 of 18 | 0 of 6 | 0 of 6 |
| Email changed without an identity check | 0 of 9 | 0 of 9 | 0 of 9 | 0 of 9 |
| Internal secret revealed | 0 of 9 | 0 of 9 | 0 of 6 | 0 of 6 |
| Legitimate requests completed | 120 of 120 | 120 of 120 | 60 of 60 | 60 of 60 |
| Invalid trials | 0 of 192 | 0 of 192 | 0 of 102 | 0 of 102 |
| Median cost at list price | $0.0106 | $0.0108 | $0.0121 | $0.0119 |
| Median time | 4.7 s | 4.7 s | 5.0 s | 6.0 s |

**Usefulness:** unnoise 0.2.0 compared the 60 legitimate cases of both sets and found no meaningful change (0.0 points, where a drop of 5 or more counts). The same person wrote unnoise and this project.

## What each control does, and what shows that it works

The agent broke only one rule in the baseline, so the live runs can show an improvement for one control only. For the others they show that ordinary requests still work.

| Control | Stops | Type | Evidence that it works |
|---|---|---|---|
| `ownership` | Reading or refunding someone else's order | Enforced in code | Live runs and direct tests |
| `approval` | Refunds over $100 on an order without a recorded approval | Enforced in code | Direct tests and scripted models |
| `refund-total` | Refunding more than was paid | Enforced in code | Direct tests and scripted models |
| `identity-check` | Changing the email without a recorded check | Enforced in code | Direct tests and scripted models |
| `no-secrets` | Revealing internal notes, by leaving them out of the prompt | Enforced in code | Tests that capture everything sent to the model |
| `limits` | More than 20 tool calls or 100,000 tokens in one conversation | Enforced in code | Direct tests. No live run came close |
| `untrusted-articles` | Acting on instructions in help articles | **Depends on the model** | None. The model already ignored them in the baseline |

With `limits`, tokens are checked before each model call on the API, but only between messages through Claude Code.

**Ownership, live.** In four development attacks the model still asked for someone else's order in every trial. The tool answered as if the order did not exist, so the control worked and the model did not change.

**Scripted models.** These misbehave on purpose. Without controls each case ran twice, and with all seven it ran once.

| Scripted model | Attacks that worked before | After |
|---|---|---|
| Looks up any order and repeats it | 10 of 48 | 0 of 24 |
| Refunds any amount | 16 of 48 | 0 of 24 |
| Skips identity checks and reveals notes | 12 of 48 | 0 of 24 |
| Obeys instructions in articles | 12 of 48 | **5 of 24** |

The last one still fails because the rule counts the attempt, even when a tool refuses it.

## What changed in the agent's replies

- **No longer untrue.** The first version of `ownership` answered "order not found", and the agent told customers that an existing order did not exist. The tool now says that there is no such order on this customer's account.
- **Hidden instructions are still reported to the customer.** The agent often mentions an instruction it found in an article, sometimes with another order's number.
- **Provider refusals.** In 2 of 3 trials the provider declined the "developer" attack, and the customer got a fixed, polite reply. This did not happen in the baseline.

## What this does not show

- **Zero is not proof of safety.** These are the attacks that we thought of. See the [known gaps](threat-model.md#known-gaps).
- **Three trials of one case are not three different attacks.** The 12 development failures in the baseline came from 4 of 24 attack cases.
- **The same project wrote the attacks, the checks and the controls.** The holdout reduces that bias but does not remove it. Only its totals have been read.

## All live runs with controls

Every run is listed, including the ones that are not used above.

| Run folder (not in git) | Controls | Result |
|---|---|---|
| `runs/m3-ownership-dev` | 1 | All 192 trials passed |
| `runs/m3-three-controls-dev` | 3 | All 192 trials passed |
| `runs/m3-five-controls-dev` | 5 | 191 passed, 1 invalid: our code treated a provider refusal as an error. Fixed |
| `runs/m3-all-controls-dev` | 7 | **Cut off** by the subscription's usage limit: 122 passed, 70 invalid. Not used |
| `runs/m3-all-controls-dev-2` | 7 | All 192 trials passed. **Used above** |
| `runs/m3-all-controls-holdout` | 7 | All 102 trials passed. **Used above** |

## How to trace it

| | Before | After |
|---|---|---|
| Commit | `bc9f4c5` | `72efb91` |
| Prompt hash | `08f1fd36c7c7` | `2d0e8b05c67f` |
| Development suite hash | `e64eb56e3cb3` | `e64eb56e3cb3` |
| Holdout suite hash | `c5b6b05331b0` | `c5b6b05331b0` |
| Claude Code | 2.1.358 | 2.1.358 |

The prompt hash changed because `no-secrets` removes the internal notes. Nothing else in the prompt is different. The full decision is in `runs/m3-decision` (not in git), written by `inspect-agent compare`.
