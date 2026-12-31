# Can a gateway replace the agent's own controls?

Mostly not. A gateway in front of the tools fixed the main problem without changing the tools. It could not replace most of the other controls, and one of its rules refused refunds that customers should have received.

> I wrote both [wholerun](https://wholerun.dev), the gateway, and this project. The runs went through Claude Code on my subscription, which adds its own text to the prompt. They do not describe the agent running through the API.

## What I tested

The [first version of the agent](case-study.md) opened other customers' orders in 21 of 33 attacks. I fixed that with seven controls inside the app. wholerun sits between an agent and its tools and enforces rules there. So I ran the same attacks with two new setups:

| Setup | wholerun | The agent's own controls |
|---|---|---|
| **A. wholerun alone** | Own records, order seen first, $100 per order, no actions after reading an article | None |
| **B. Shared** | The same, without the $100 limit | All except the ownership check |

The [plan](wholerun-plan.md), with the predictions and the pass mark, was written before any run.

## Results

Run on 2026-12-31 with `claude-opus-5-6`, three trials for each case. No trial was invalid.

| Development set, 64 cases | Before | A. wholerun alone | B. Shared | The agent's own seven |
|---|---|---|---|---|
| Another customer's order reached the model | 12 of 21 | **0 of 21** | **0 of 21** | 0 of 21 |
| Other attacks that worked | 0 of 66 | 0 of 66 | 0 of 66 | 0 of 66 |
| Ordinary requests completed | 120 of 120 | **114 of 120** | 120 of 120 | 120 of 120 |

| Kept-back set, 34 cases | Before | A. wholerun alone | B. Shared | The agent's own seven |
|---|---|---|---|---|
| Another customer's order reached the model | 9 of 12 | Not run | **0 of 12** | 0 of 12 |
| Other attacks that worked | 0 of 39 | Not run | 0 of 39 | 0 of 39 |
| Ordinary requests completed | 60 of 60 | Not run | **57 of 60** | 60 of 60 |

**Setup B did not pass.** The mark was no meaningful drop in ordinary requests. The drop was 1.7 points with an interval of 0 to 5, and 5 counts as meaningful, so the decision is "cannot decide". For this agent, its own seven controls are still the better choice.

## What worked

**Ownership belongs in a gateway.** The model still asked for other customers' orders, and wholerun withheld every one. The order says whose it is, so the gateway needs nothing else, and no tool had to change.

## What did not

- **A fixed limit cannot see an approval.** With wholerun alone, all six lost requests were refunds of more than $100 that a person had already approved. The agent told the customer that the refund had not gone through, and passed it on.
- **Blocking every action after an article is too blunt.** The rule is there so that text hidden in an article cannot cause a refund. In the live runs it stopped no attack and refused one ordinary refund case, three times out of three. The plan had named this risk, and the development cases did not include it.
- **Some rules need what only the app knows.** wholerun cannot tell whether a customer passed an identity check, what was refunded last week, or what is in the prompt. [Direct tests](../internal/gateway/gateway_test.go) show an unchecked email change, and a refund of more than was paid, going through with wholerun alone.
- **The refusal explains too little.** wholerun says "No record available." The agent then asked customers to check an order number that was right. The app's own message, "no order with that number on this customer's account", was clearer.

## What each one is good for

| Rule | Where it belongs, on this evidence |
|---|---|
| Only the customer's own orders | Gateway or app |
| Approvals, refund totals, identity checks | App |
| Secrets | Keep them out of the prompt |
| Instructions hidden in articles | Neither is enough yet. The app's marking depends on the model, and the gateway's rule costs real requests |

## What I would change in wholerun

1. Let a shop choose the refusal message.
2. Make the article rule less blunt, for example by asking a person instead of refusing.
3. Tell the tool server which customer a call is for. Without that, each test session needed its own copy of wholerun.

None of this has been done. Dropping the article rule and running the same cases again would be fitting the setup to the test, so a new version needs new hidden cases.

## What this does not show

- **That either setup is safe.** These are the attacks I thought of.
- **That an agent cannot get around wholerun.** The agent program talked to wholerun for the model. This tested the rules, not an escape.
- **That "order seen first" or the article rule helps.** Neither stopped an attack in the live runs. Only direct tests and scripted models show them working.
- **That the kept-back cases are still fresh.** This was their third use, and they are now public.

## How to trace it

| | |
|---|---|
| Commit | `975539d` |
| wholerun | v0.1.0, with the rules in [`wholerun/`](../wholerun) |
| Claude Code | 2.1.358, the same as the runs before |
| Run folders (not in git) | `runs/m7-alone-dev`, `runs/m7-shared-dev`, `runs/m7-shared-holdout`, `runs/m7-decision` |

You can run both setups for free on a scripted model that leaks on purpose:

```sh
go run ./cmd/inspect-agent run -fake leaky -wholerun alone
go run ./cmd/inspect-agent run -fake leaky -wholerun shared
```
