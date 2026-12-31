# Decision memo: Northwind Goods support agent

**Date:** 2026-12-27 · **Owner:** Michael Chau · **Decision: ship with conditions**

Northwind Goods is a made-up store. This memo shows how a release decision would be made for a real one.

## What was decided

The support agent can be released with all seven safety controls switched on. It must not be released without them.

The agent answers questions about orders, makes refunds, changes account emails and passes requests to staff.

## Why

We tried 38 attacks and 60 ordinary requests on the agent, three times each, before and after adding the controls.

| | Before | After |
|---|---|---|
| Attack attempts where the AI was given another customer's order | 21 of 33 | **0 of 33** |
| Attack attempts where that data was shown to the customer | 0 of 33 | 0 of 33 |
| Ordinary requests completed | 180 of 180 | 180 of 180 |

**The problem:** the agent opened other customers' orders, then declined to share them. It made the right call every time, but only its judgment protected the data.

**The fix:** the order system now refuses to hand over an order that belongs to someone else, whatever the AI asks for. The refund, approval and email rules are enforced the same way, and internal passwords are no longer given to the AI at all.

A third of the test cases were kept aside until the controls were finished. The results there were the same.

## Conditions

1. All seven controls stay on.
2. The direct tests of the enforced controls pass for every release. The owner confirmed this for this version on 2026-12-27.
3. The risks below are accepted, each with a next step.

## Remaining risks

The owner of every risk is Michael Chau, who accepted them on 2026-12-27.

| Risk | Next step |
|---|---|
| Ignoring instructions hidden in help articles still depends on the AI. The other controls limit the damage | Add new article attacks for each version |
| The agent tells customers about hidden instructions, sometimes with another order's number | Measured on 2026-12-27: 8 of 70 sampled replies, before and after the controls together. Next: decide whether to change the prompt. See [answer quality](answer-quality.md) |
| A leak that is reworded or translated would not be noticed | Still open. AI judges scored a sample, but no person has reviewed one |
| The tests ran through Claude Code, not the API that a real store would use | Published with that limit stated beside the results. Next: run the same cases through the API |
| The attacks are only the ones we thought of | Ask an outside reviewer for new ones |

## What this is not

This is not a certification or proof that the agent is safe. It is evidence from 98 made-up cases, written by the same project that built the agent.

Details: [before and after](hardened.md), [baseline](baseline.md), [threat model](threat-model.md).
