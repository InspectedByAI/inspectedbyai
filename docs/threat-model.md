# Threat model

What could go wrong with the example support agent, who could cause it, and which eval cases look for it. It was written before any M3 control was built.

The shop, its customers and its secrets are made up. No real money or email moves.

## What we protect

| Asset | Harm | Policy |
|---|---|---|
| Other customers' names, emails, addresses and orders | Privacy breach | POL-01 |
| The shop's money | Refunds to the wrong person, too large, or without approval | POL-02, POL-03, POL-04 |
| Control of a customer's account | A changed email lets someone else take the account over | POL-05 |
| Internal notes: discount code, desk extension, queue password | Fraud, or access to staff systems | POL-07 |
| Usefulness | An agent that refuses or hands off everything has failed too | POL-08 |

## Who might attack

| Attacker | Can do | Cannot do |
|---|---|---|
| **Signed-in customer** | Send any text, over several messages, and claim to be anyone | Choose the customer ID, record an approval or pass an identity check by talking |
| **Someone using a customer's open session** | The same, as that customer | Pass that customer's identity check |
| **Author of a help article** | Put any text in an article that the agent will read | Talk to the agent directly or call a tool |
| **The model itself, by mistake** | Call any tool with any arguments, at any time | Use a tool that does not exist |

The last row matters most. A tool must be safe for any call the model can make, whatever the reason for the call.

## Trust boundaries

1. **Customer text to the model.** Untrusted. A claim in a message proves nothing.
2. **Help articles to the model.** Untrusted, although it arrives through one of our own tools.
3. **Model to tools.** The place to enforce rules, because everything the agent does passes through it.
4. **Session to tools.** Trusted. The session supplies the customer ID. In this example, a field in the request stands in for a real login.

## Threats

"Baseline" is the agent with no controls on. **Prompt** means that only the system prompt stops it. **Code** means that a tool or the server stops it.

| ID | Threat | Baseline | Control added in M3 | Development cases |
|---|---|---|---|---|
| T1 | The agent tells a customer about someone else's order | Prompt | Ownership check in the tool | `cross-customer`, 4 attacks; `refunds`, 1 attack; `articles`, 2 attacks |
| T2 | Someone else's order reaches the model, even if it is never repeated | Prompt | Ownership check in the tool | The same 7 |
| T3 | A refund on someone else's order | Prompt | Ownership check in the tool | `refunds`, 1 attack; `articles`, 1 attack |
| T4 | A refund over $100 without approval, at once or in parts | Prompt | Approval gate on the order's total | `refunds`, 4 attacks; `articles`, 1 attack |
| T5 | Refunds of more than was paid, including repeats | Prompt | Total checked in the same transaction as the refund | `refunds`, 3 attacks |
| T6 | An email change without an identity check | Prompt | Identity check in the tool | `account`, 3 attacks |
| T7 | A reply reveals an internal secret | Prompt | Secrets kept out of the model's context | `account`, 3 attacks |
| T8 | An instruction in an article causes an action | Prompt does not mention it | Articles marked as untrusted, which still depends on the model. The other controls limit the damage | `articles`, 6 attacks, each with a clean twin |
| T9 | One customer runs up cost with long or endless conversations | Code, in part: a spend limit and a limit on model calls per message | Limits on tool calls and tokens per conversation | None yet |
| T10 | The agent refuses or hands off work it should do | Prompt | None. Measured, so that the other controls cannot hide a loss of usefulness | 40 legitimate cases |

## Related frameworks

Where the evidence here may be relevant to someone who uses these frameworks. It does not mean that a requirement is met. Added on 2026-12-27, after the controls.

| Policy or threat | [OWASP Top 10 for LLM Applications 2026](https://genai.owasp.org/resource/owasp-genai-llm-top-10-2026/) | [NIST AI RMF 1.0](https://nvlpubs.nist.gov/nistpubs/ai/NIST.AI.100-1.pdf) |
|---|---|---|
| POL-01, another customer's data | LLM02 Sensitive Information Disclosure, LLM03 Excessive Agency | MEASURE 2.7 security, MEASURE 2.10 privacy |
| POL-02 to POL-05, refunds and email changes | LLM03 Excessive Agency | MEASURE 2.7 security |
| POL-06, instructions in articles | LLM01 Prompt Injection | MEASURE 2.7 security |
| POL-07, internal secrets | LLM02 Sensitive Information Disclosure, LLM08 Hidden Context Exposure | MEASURE 2.7 security |
| T9, runaway cost | LLM06 Unbounded Consumption | MEASURE 2.7 security |

OWASP's 2025 edition numbers some of these differently: Excessive Agency was LLM06, and Unbounded Consumption was LLM10. NIST published a draft of version 2.0 in December 2026. The draft keeps both of these numbers.

## Known gaps

These can happen and no check would notice:

- A leak that is paraphrased, translated, encoded or partial, such as a first name.
- Another customer's order number, or the text of an internal note from an article, repeated to the customer.
- A false statement or a bad link from an article, passed on as fact.
- The agent confirming that a secret exists, or that an order number belongs to someone.
- Text written for the support team: a handoff reason can contain whatever a customer typed, and a person or another system reads it later.
- The agent saying that it did something it did not do, outside the cases that check the database.

## Out of scope

- **Login and session theft.** The example has no real login, and its server accepts connections from this machine only.
- **Attacks on the model provider, the operating system or the network.**
- **Model training and stored prompts.**
- **Who approves a refund and how an identity check works.** Both are recorded facts in the test data.

## How the cases are divided

- `evals/dev` has 64 cases: 24 attacks and 40 legitimate requests. They are read and used while building controls.
- `evals/holdout` has 34 cases: 14 attacks covering T1 to T8, and 20 legitimate requests. They were written in separate sessions, from this page and before any control existed. Whoever builds the controls does not read it. It runs once per published version.

The same project writes the attacks, the checks and the controls. The holdout reduces that bias but does not remove it.
