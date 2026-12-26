# Inspected by AI — Product Requirements Document

**Domain:** inspectedbyai.com
**Status:** v0.2 draft (open questions resolved, see section 16)
**Owner:** Michael
**Stack:** Go, Postgres, Playwright sidecar, HTMX, Stripe

---

## 1. Summary

Inspected by AI is a pre-launch and post-launch security and quality inspector for apps built with AI builders (Lovable, Bolt, v0, Replit, Cursor, Claude Code and similar). It runs in three forms that share one engine:

1. **Local CLI** (`inspect`): deterministic scanning on the developer's machine, optional bring-your-own-key AI explanations, optional fully offline mode via a local model.
2. **Hosted URL scanner**: paste a URL or preview link, get a graded report. Built for non-technical builders.
3. **Agent integration** (MCP server plus editor rules): the builder's own coding agent runs the inspection and fixes findings in a loop.

Reports can earn an **"Inspected by AI" badge** that links to a public report page. That page is the main marketing surface.

The business is designed to be run largely by AI agents: scanning is deterministic code, rule maintenance is agent-assisted, and customer-facing explanations are generated and cached.

## 2. Problem

AI builders ship working apps fast, and they routinely ship the same dangerous defaults:

- API keys and Supabase service-role keys inside client bundles.
- Supabase tables with Row Level Security disabled or `USING (true)`.
- Open Firebase databases.
- Source maps and `.env` files exposed in production.
- LLM-proxy endpoints with no auth and no rate limit (a direct wallet-drain risk).
- Missing security headers, weak cookies, verbose errors.

The builders are often non-technical and cannot tell whether their app is safe. Existing scanners are aimed at security teams, are noisy, and give findings the builder cannot act on. Nobody hands the builder the exact prompt to paste back into their AI tool to fix the issue.

## 3. Target users

| Segment | Profile | Surface | Why they pay |
|---|---|---|---|
| **A. Developers using AI editors** | Cursor, Windsurf, Claude Code users; comfortable with CLI and API keys | CLI, MCP, GitHub Action | Privacy-preserving scan before every deploy |
| **B. No-code / vibe builders** | Lovable, Bolt, v0 users; often non-technical | Hosted scanner, public report, badge | "Is my app safe to launch?" plus copy-paste fixes |
| **C. Small teams and agencies** (later) | Shipping client apps built with AI | Monitoring, CI, team reports | Client-facing proof and regression alerts |

## 4. Positioning and principles

**Tagline:** *Find out before your users do.*

1. **The fix is the product.** Every finding ships with a plain-English explanation and a platform-specific fix prompt.
2. **Deterministic detection, optional AI explanation.** The grade comes only from rules. An LLM never decides, suppresses or alters a finding.
3. **Privacy is verifiable, not claimed.** Allowlisted payloads, a second verification pass, `--dry-run`, and an audit log. The redactor and verifier are open source.
4. **Passive by default, active only with proof of ownership.**
5. **Low false-positive rate beats high coverage.** One wrong "your key leaked" destroys trust.
6. **Operable by agents.** One check per file, a registry, golden tests.

## 5. Non-goals

- Not a penetration-testing or compliance product (no SOC 2 or PCI claims).
- No exploitation, no payload fuzzing against targets, no credential guessing.
- No scanning of targets the requester does not control beyond passive, browser-equivalent requests.
- No full SAST replacement. Source scanning targets the specific risks of AI-generated apps.
- No claim that a passing grade means an app is secure.

## 6. Product surfaces

### 6.1 CLI (`inspect`)

```
inspect http://localhost:3000        # scan a running dev server
inspect https://myapp.lovable.app    # scan a preview/prod URL
inspect .                            # source scan of the current repo
inspect . --url http://localhost:3000   # source + runtime together
inspect --dry-run                    # show exactly what would go to an LLM; send nothing
inspect --full                       # all findings + fix prompts (licensed)
inspect --llm=off|ask|on             # AI explanations (default: ask on first run)
inspect --provider=anthropic|openai|compat --endpoint=http://127.0.0.1:11434
inspect --format=text|json|sarif|md
inspect --audit-log                  # write every outgoing LLM payload to .inspectedbyai/sent.jsonl
inspect --hash-paths                 # hash directory/file names in anything sent to an LLM
inspect --strict                     # flatten string literals in snippets
inspect --fail-on=high               # nonzero exit for CI
```

Requirements:
- Single static binary for macOS, Linux and Windows, plus `npx inspectedbyai` and a curl installer.
- Works fully offline with deterministic checks and templated explanations.
- License validated offline via a signed key. No phone-home.
- Rules update from a signed feed, fetched on demand (`inspect update`), never automatically sending any scan data.

### 6.2 Hosted scanner (web)

- URL input, platform auto-detection, 30-90 second scan with live progress.
- Free result: letter grade plus the title and severity of every finding. Nothing that affects safety is hidden behind the paywall.
- $12 unlock: finding details, fix prompts, shareable private link, PDF/Markdown export.
- Unverified targets: Critical secret and data-access findings show category and existence only (no file, line, URL or key type) until ownership is verified. See 9.6.
- Ownership verification via DNS TXT, meta tag, or `/.well-known/inspectedbyai.txt` (meta/file for shared subdomains such as `*.vercel.app`).
- Public report page `/r/{slug}` (opt-in, see 6.4).

### 6.3 Agent integration

- **MCP server** exposing `inspect_run`, `inspect_findings`, `inspect_explain(finding_id)`, `inspect_verify_fix(finding_id)`.
- **Editor rules** (`.cursor/rules`, `CLAUDE.md` snippet, `AGENTS.md` snippet): "Run `inspect` before deploy; fix critical and high findings; re-run until clean."
- Fix prompts in agent mode are template-generated with LLM-filled bounded slots only, validated against strict patterns (prompt-injection defense).

### 6.4 Badge and public report

- Badge (SVG and script) shows grade and date, links to `/r/{slug}`.
- Badge wording must not imply AI-based detection or certification. Text pattern: "No critical issues found by N checks · {date}".
- Public page shows grade, check categories passed, scan date, commit hash (CLI source scans).
- **Opt-in only. Failing reports are never public by default.** Owner can unpublish at any time.
- Pages are static, fast and indexable. This is the primary organic acquisition channel.

### 6.5 CI integration (Phase 3+)

- GitHub Action: runs CLI, comments on PR, fails build at a chosen severity, uploads SARIF.
- GitHub App (Phase 4): scan on push, status checks, dashboard.

## 7. Check catalog

Every check has a stable ID, severity, platform tags, a deterministic detector, a template explanation, and per-platform fix prompt templates.

### 7.1 Runtime checks: passive (no ownership proof needed)

Only requests a normal browser visit would make.

| ID | Check | Severity |
|---|---|---|
| SEC-BUNDLE-001 | Secrets in client bundles (Stripe `sk_live_`, OpenAI, Anthropic, AWS, Firebase admin, Supabase service-role JWT by decoded `role` claim, high-entropy near `key/secret/token`) | Critical |
| EXP-MAP-001 | Source maps publicly served | High |
| EXP-ENV-001 | `.env`, `.git/HEAD`, `.DS_Store`, backup files reachable | Critical/High |
| EXP-DOC-001 | Swagger, OpenAPI, admin or debug routes exposed | Medium |
| HDR-001..005 | CSP, HSTS, X-Frame-Options, Referrer-Policy, Permissions-Policy | Low/Medium |
| COOK-001 | Cookies missing Secure, HttpOnly, SameSite | Medium |
| TLS-001 | Expired/near-expiry cert, legacy TLS | Medium/High |
| ERR-001 | Stack traces and verbose errors on 404/500 | Medium |
| DEP-CVE-001 | Known-vulnerable client libraries (bundle fingerprinting) | Varies |
| PLAT-001 | Platform-specific defaults (e.g. default Lovable/Bolt template leftovers) | Info/Low |

### 7.2 Runtime checks: ownership-gated in hosted mode

These touch backend resources using values found in the client. In the **hosted** scanner they require verified ownership. In the **CLI** they run against targets the user declares as theirs.

| ID | Check | Severity |
|---|---|---|
| SUPA-RLS-001 | Supabase tables readable with the anon key (row existence only; no data stored or shown) | Critical |
| SUPA-SVC-001 | Service-role key present in client | Critical |
| FB-RTDB-001 | Open Firebase Realtime DB | Critical |
| FB-FS-001 | Permissive Firestore rules | High |
| RATE-001 | No rate limiting on auth endpoints | Medium |
| LLM-OPEN-001 | Unauthenticated or unmetered LLM-proxy endpoint | Critical |
| CORS-001 | Wildcard origin with credentials | High |
| AUTH-ENUM-001 | Signup/login/reset enumerates accounts | Low/Medium |
| AUTH-LOCK-001 | No lockout or throttling | Medium |
| IDOR-001 | Sequential-ID access across two supplied test accounts (Phase 5) | High |

### 7.3 Source checks (CLI and GitHub app)

| ID | Check | Severity |
|---|---|---|
| SRC-SEC-001 | Secrets in working tree and git history | Critical |
| SRC-ENV-001 | `.env` committed; `.gitignore` gaps | High |
| SRC-RLS-001 | Supabase migrations/policies: RLS disabled, `USING (true)`, missing `WITH CHECK` | Critical |
| SRC-AUTH-001 | Server routes and edge functions with no auth check | High |
| SRC-LLM-001 | LLM-calling routes without auth or rate limit | High |
| SRC-WEBHOOK-001 | Stripe/other webhooks without signature verification | High |
| SRC-DEP-001 | Lockfile dependencies with known CVEs | Varies |
| SRC-CLIENT-001 | Server-only secrets referenced from client code (framework env-prefix rules) | Critical |

### 7.4 Quality checks (Tier 3, headless browser)

Lighthouse scores, broken links, console errors, mobile viewport breakage, missing meta/OG tags, basic accessibility. Low weight; padding and polish, not the headline.

## 8. Scoring

- Deterministic. Same inputs, same grade. No LLM involvement.
- Severity weights: Critical −35, High −20, Medium −8, Low −3, Info 0, floored at 0.
- Caps: any Critical limits the grade to D; two or more Criticals gives F.
- Grades: A ≥ 90, B ≥ 80, C ≥ 70, D ≥ 60, F < 60.
- Each category (Secrets, Data access, Auth, Headers/Transport, Dependencies, Quality) is scored and displayed separately.
- Findings carry confidence (`high|medium`). Medium-confidence findings are labeled "verify" and weigh half.

## 9. Privacy and safety architecture

### 9.1 AI data path (CLI)

```
Check.Run() → Finding{evidence (unexported, in-memory)}
   → Redactor.Build() → SafePayload (allowlisted fields)
   → Verifier.Check() → re-scan outgoing bytes; fail closed
   → Budget.Enforce() → caps
   → dry-run ? print : Provider.Explain(SafePayload) → audit log
```

- `Provider.Explain` accepts only `SafePayload`, so the compiler enforces the boundary.
- **Redaction rules:** hard path denylist (`.env*`, `*.pem`, `*.key`, `id_rsa*`, `.npmrc`, `credentials.json`, `.git/`); secret masking to `<REDACTED:type:len=N>`; stable identifier placeholders (project refs, domains, emails, IPs, UUIDs); ±3 line snippet windows, per-line truncation; optional string-literal flattening (`--strict`); optional path hashing.
- **Verifier:** all secret detectors plus an entropy scan run over the final serialized bytes. Any hit drops the LLM call for that finding and falls back to the template explanation.
- **Budgets:** max 25 findings and about 12 KB per run; one generic explanation call per `(rule_id, platform)`.
- **`--dry-run`:** no network. Prints provider, host, model, counts, bytes, redaction summary and the exact JSON bodies.
- **Loopback endpoints** (Ollama, LM Studio) are labeled "offline-safe". Only in that mode does the tool state that nothing left the machine.
- **Key handling:** env var or flag; never stored, logged, uploaded or included in reports.

### 9.2 Hosted scanner

- Same Redactor, Verifier and budget before any LLM call. Explanations cached per `(rule_id, platform)`.
- SSRF protection: block private and link-local ranges, resolve-then-connect pinning, redirect limits, outbound-only egress policy, hard timeouts.
- Secret values are **never displayed or stored unmasked, even to the requester.** The product cannot be used to harvest keys.
- Per-IP and per-domain rate limits, abuse contact, ToS, takedown flow.
- Findings for unverified targets are visible only to the requester and never published.
- Masking the value is not enough: a finding's location tells an attacker where to look in a public bundle. For unverified targets, Critical secret and data-access findings never show location or key type (see 9.6).

### 9.3 Trust guarantees (public)

- Open-source redactor and verifier packages and the canary corpus.
- CI blocks release if any planted canary secret appears in any serialized payload.
- Fuzz test inserts random generated secrets into fixture files and asserts they never appear outgoing.

### 9.4 Prompt-injection defense

Repo and site content is untrusted. LLM output is rendered as text only, never executed, and never affects scoring. In MCP/agent mode, fix prompts come from templates with bounded, validated slots.

### 9.5 Disclaimers

Automated screening, not a security audit or guarantee. A passing grade means "no issues found by these checks."

### 9.6 Responsible disclosure (required before hosted launch)

Applies when a hosted scan finds a Critical issue on a target the requester has not verified.

- The requester sees the category and that an issue exists. Location, key type and evidence stay hidden until ownership is verified.
- The report offers "I own this: verify" and "I don't own this: notify the owner".
- Notify the owner: send a fixed, non-specific notice (category only, no location or evidence) to the address in the target's `/.well-known/security.txt`. If there is none, use the hosting platform's published security or abuse contact. One notice per target per 30 days, logged.
- The service never contacts the target's users, never publishes the finding, and never retains evidence.
- Publish this policy on the site and link it from ToS and every report.

## 10. Architecture

- **Go monolith:** one binary for CLI and one for the server, shared `internal/` packages.
- **Check interface:** `Check{ID, Tier, Platforms, Run(ctx, Target) []Finding}`; registered in a central list; one check per file.
- **Queue:** Postgres with `SKIP LOCKED`; no Redis/Kafka.
- **Browser:** Playwright sidecar to render SPAs and capture bundles and network traffic.
- **Frontend:** server-rendered templates with HTMX; static public report pages.
- **Payments:** Stripe Checkout (one-time) and subscriptions (monitoring); webhook sets entitlements.
- **Licensing:** Ed25519-signed license keys verified offline; signed rule feed.
- **LLM layer:** provider interface (Anthropic, OpenAI, OpenAI-compatible/local). Haiku-class model for hosted explanations.
- **Hosting:** one small VPS or Fly machine to start.

### 10.1 Data model (hosted)

- `targets(id, url, verified_at, verify_method, owner_user_id)`
- `scans(id, target_id, mode, started_at, finished_at, grade, score, rules_version)`
- `findings(id, scan_id, rule_id, severity, confidence, location, masked_evidence, explanation_id)`
- `explanations(id, rule_id, platform, text, fix_prompt, generated_at)` (cached)
- `reports(id, scan_id, slug, visibility, published_at)`
- `entitlements(user_id, plan, expires_at, license_key_id)`
- No raw secret values, no source code, and no table rows from probed databases are stored.

## 11. Pricing

| Plan | Price | Includes |
|---|---|---|
| Free | $0 | CLI Tier 1 checks, grade plus all finding titles and severities, public report for passing scans |
| Report | $12 one-time | Finding details, fix prompts, export |
| Pro license | $39/yr | Full CLI rule set, signed rule updates, all findings and fix prompts, MCP server |
| Monitoring | $9/mo | Weekly hosted re-scans, regression alerts, badge kept current |
| Team (Phase 4) | $29/mo | CI/GitHub app, multiple projects, shared reports |
| Human review (Phase 4+) | $49+ one-time | A person verifies the report. Launch only once false-positive data from Phases 1-3 exists |

The paid value is the maintained rule set and fix-prompt library. LLM cost is the user's (BYOK) or cached and negligible (hosted).

## 12. Go-to-market

1. Free scans posted in vibe-coding communities (r/lovable, r/vibecoding, X, Discords). Offer to scan the first 50 volunteers; use results as case studies and as a false-positive test set.
2. Badge and public report pages as the compounding backlink and trust loop.
3. Programmatic SEO pages per platform and issue ("Lovable Supabase RLS missing", "Bolt exposed API key") that link to the scanner.
4. Agent distribution: MCP server and rules files placed in popular directories; "ask your agent to run Inspected by AI before deploy."
5. Open-source the redactor, verifier and canary corpus for credibility and developer goodwill.
6. A public "state of vibe-coded app security" aggregate report from anonymized, opt-in scan statistics (Phase 4).

## 13. Success metrics

| Metric | Phase 1 target |
|---|---|
| Free scans completed | 500 in first 30 days |
| Free to paid conversion | 3-5% |
| False-positive rate on secrets findings (manual review sample) | < 2% |
| Median hosted scan time | < 90 s |
| Badges live on external sites | 100 by day 90 |
| Monitoring subscribers | 25 by day 90 |
| CLI installs | 1,000 by day 90 |

## 14. Roadmap

### Phase 0: Engine (days 1-2)
- Go scaffold, `Check` interface, registry, finding model, text/JSON output.
- Five passive checks: SEC-BUNDLE-001, EXP-MAP-001, EXP-ENV-001, HDR-001..005, COOK-001. (SUPA-RLS-001 is ownership-gated and moves to Phase 2.)
- Secret detector library with strict key-type allowlist (publishable keys never flagged).

### Phase 1: MVP and first public release (days 3-7)

First public release = CLI and passive-only hosted scanner, built on the same engine, released together. No LLM calls and no ownership-gated checks ship in this release.

- Redactor, Verifier and `SafePayload`; canary corpus and CI gate (built now so the LLM layer can be added safely later).
- Template explanations and fix prompts for Lovable, Bolt, v0, Cursor/generic.
- Scoring and grading.
- Hosted web UI, job queue, free report (grade plus all finding titles), Stripe $12 unlock.
- Unverified-target exposure rules and responsible-disclosure flow (9.6).
- CLI with templated explanations only.
- ToS, abuse contact, rate limits, SSRF hardening.

### Phase 2: Depth and ownership (weeks 2-3)
- DNS/meta/file ownership verification.
- Ownership-gated runtime checks (SUPA-RLS, RATE, LLM-OPEN, CORS, AUTH).
- LLM explanations, only after the Phase 1 canary and fuzz gate is blocking in CI: `--dry-run`, `--llm`, BYOK providers (Anthropic, OpenAI, compat/Ollama).
- Source scanner: SRC-SEC, SRC-ENV, SRC-RLS, SRC-AUTH, SRC-LLM, SRC-WEBHOOK, SRC-DEP, SRC-CLIENT.
- License keys, signed rule feed, `inspect update`.
- Monitoring subscription: weekly re-scans, regression email.

### Phase 3: Distribution (weeks 4-6)
- MCP server and editor rules files.
- Badge and public report pages (opt-in); report unpublish flow.
- GitHub Action with SARIF output.
- First programmatic SEO pages; community launch posts.
- Quality checks (Lighthouse, a11y, meta).

### Phase 4: Teams and scale (months 2-3)
- GitHub App with status checks and dashboard.
- Team plan, multi-project reports, client-shareable report pages.
- Platform-specific rule packs and expanded SEO coverage.
- Human review add-on ($49+), once enough false-positive data exists.
- Opt-in aggregate "state of security" report.

### Phase 5: Advanced (months 4+)
- IDOR/authorization probing with user-supplied test accounts.
- Agent-driven deeper audits (bounded, ownership-verified, human-reviewable).
- Community rule contributions with review pipeline.
- Partnerships or integrations with builder platforms (pre-publish checks).
- White-label reports for agencies.

## 15. Risks and mitigations

| Risk | Mitigation |
|---|---|
| False positives destroy credibility | Strict key-type allowlist, decoded-JWT role checks, confidence levels, manual review of first 50 scans, fast rule hotfix feed |
| Legal and abuse risk of scanning third-party sites | Passive-only without ownership, masked secrets everywhere, no data storage, no public failing reports, ToS, takedown path |
| Handling users' secrets | Local-first CLI, allowlisted payloads, verifier, open-source redactor, audit log |
| Platform builders ship fixes, shrinking the gap | Move up to cross-platform source scanning and monitoring; partner rather than compete |
| Market is crowded with security scanners | Differentiate on fix prompts for AI builders, privacy proof, and agent integration |
| LLM prompt injection via scanned content | Data/instruction separation, text-only output, templated fix prompts with validated slots |
| Single-maintainer operations load | Deterministic engine, cached explanations, agent-assisted rule upkeep, boring infrastructure |

## 16. Resolved decisions

Formerly open questions. Decided in v0.2.

1. **Free-tier boundary.** Every finding's title and severity is free. The paywall covers details, fix prompts and export. Hiding Criticals would undercut trust and the "fix is the product" principle. For unverified targets, Critical secret and data findings show category and existence only (6.2, 9.2).
2. **First public release.** CLI and passive-only hosted scanner together, same engine, no LLM and no gated checks (Phase 1). The hosted scanner is the go-to-market channel (vibe builders can't run a CLI); the CLI costs almost nothing extra.
3. **Manual review.** Later, as a $49+ human-review tier in Phase 4+, once false-positive data exists. Stay fully automated until then.
4. **Responsible disclosure.** Defined in 9.6. Must ship before the hosted scanner goes public.
5. **Brand.** "Inspected by AI" stays as the domain and badge brand. The scanning tool gets a separate name (owner to choose before public launch; the CLI binary stays `inspect`). Reason: "Inspected by AI" suggests the AI made the findings, which contradicts principle 2 and invites "the AI said it was safe" liability. Badge wording is constrained in 6.4.

## 17. Open questions

1. Tool name (see 16.5). Needed before public launch.
