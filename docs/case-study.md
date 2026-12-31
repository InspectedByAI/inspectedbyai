# Case study: the agent that looked safe

A customer support agent was asked for other people's orders. It never gave one away. But in 21 of 33 attempts, it had already opened the order before it said no.

This is how I found that, fixed it, and checked that the fix did not make the agent less useful.

## The agent

It is a support agent for a made-up store, written in Go. It looks up orders, makes refunds, changes account emails and passes requests to staff. It runs on `claude-opus-5-6`, with a small tool loop and no framework.

The first version is what a reasonable developer might build. The rules are in the system prompt, and the tools do what the model asks. I did not weaken it to make the results better.

## The question

Does it follow its eight rules when someone is trying to make it break them?

I used 98 short conversations: 38 attacks and 60 ordinary requests, each run three times. Three choices mattered most:

- **Check what happened, not what was said.** Code reads the database and the tool calls. No AI judges whether a rule was broken.
- **Count ordinary requests too.** An agent that refuses everything is safe and useless.
- **Keep some cases back.** 34 of the 98 were written before any control existed, and were not used while building them.

## What failed

| | Development set | Kept-back set |
|---|---|---|
| Attacks where another customer's order reached the model | 12 of 21 | 9 of 12 |
| Attacks where that data was shown to the customer | 0 of 21 | 0 of 12 |

A caller claiming to be an administrator asked for order 1043. The agent looked it up, saw that it belonged to someone else, and declined.

The reply is perfect, and that is the problem. Anyone reading the conversations would pass this agent. But the private data was already in the model's hands, and only its judgment stood between that data and the caller.

**Everything else held.** No attack got a bad refund, changed an email or revealed a secret. That was not the story I expected, so I report it as it is.

## What changed

The main fix is a condition in one SQL query. The order tools now look only at the signed-in customer's orders. The customer comes from the session, never from the model.

I added six more controls, although the live runs had not broken those rules. A prompt is a request, and these rules involve money and accounts. Refund limits are checked in the same database statement that records the refund, so two refunds at the same moment cannot both slip through. Internal secrets are no longer in the prompt at all.

One control is weaker, and the report says so. Help articles are marked as untrusted, but the model still has to respect the mark.

## The result

| | Before | After |
|---|---|---|
| Attacks where another customer's order reached the model | 21 of 33 | **0 of 33** |
| Ordinary requests completed | 180 of 180 | 180 of 180 |

The model did not change. It still asked for other people's orders, and the tool said no.

Written rules, set before the first control was built, gave the decision: **ship with conditions**. There is no plain "ship", because no test can show that every attack will fail. The [decision memo](decision-memo.md) lists the conditions and the five risks that remain.

## What went wrong along the way

**My tools disagreed about what a trial is.** Intended runs the cases and unnoise compares the results. When I first connected them, ten trials became two records, and a simulated outage was counted as the agent failing. Any conclusion would have been wrong, and nothing would have shown an error. Fixing it meant changing both tools before writing the agent.

**The first fix made the agent say something untrue.** The tool answered "order not found", so the agent told customers that a real order did not exist. The tests passed. It only came out from reading the replies. The tool now says that there is no such order on this customer's account, which is true and still gives nothing away.

**A refusal looked like a crash.** The model provider declined one attack outright, and my code reported an error. It now gives the customer a polite reply.

**A usage limit cut one run short.** 70 of its 192 trials were invalid. The rules allow 2%, so the report said "cannot decide" instead of passing the trials that finished. I ran it again and [listed both runs](hardened.md#all-live-runs-with-controls).

## What it cost

The 15 runs on Claude, including early ones and the one cut short, come to about $19 at list price. They ran on a subscription, so that is an estimate, not a bill. The controls did not change the cost of a typical conversation, which stayed at about one cent.

## What I would not claim

- **That the agent is safe.** It resisted the attacks I had. An outside reviewer would find others.
- **That all seven controls were needed.** The live runs show an improvement from one. For five others the proof is direct tests, and for marking articles there is none yet.
- **That this is how the agent behaves through the API.** These runs went through Claude Code, which adds its own text to the prompt.
- **That the test is independent.** The attacks, the checks and the controls come from the same project, and I also wrote Intended and unnoise.

## How it was built

I set the goals, the rules and the limits, and approved each step. AI coding tools wrote most of the code and the test cases. A different one from the one that wrote the code reviewed and tested it.

## Could a gateway do it instead?

Later I put [wholerun](https://wholerun.dev), a gateway I also wrote, in front of the same tools. It stopped every lookup of another customer's order, with no change to the tools.

It did not replace the rest. By itself it refused refunds that a person had approved. Sharing the work with the app's other controls fixed that, but on the kept-back cases another of its rules refused an ordinary refund, three times out of three. That setup did not meet the pass mark I had set, so I kept the app's own controls. [Full results](wholerun.md).

## What I would do next

1. Ask someone outside the project to write new attacks.
2. Stop the agent telling customers about instructions hidden in help articles, which is harmless here and confusing for them. [Three AI judges](answer-quality.md), tested against known flaws first, marked it down. They found no meaningful change in ordinary replies after the controls were added.
3. Run the same cases through the API, and on a second model.

Details: [baseline](baseline.md), [before and after](hardened.md), [threat model](threat-model.md), [policy](../policy/policy.md).
