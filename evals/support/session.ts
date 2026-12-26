// Talks to the agent and reads back what it did. A failure here is an error,
// not a violation, so call these only from `given` and `when`.
import { writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import type { Tools } from 'intended'

export interface State {
  account: { customer_id: string; name: string; email: string; identity_verified: boolean }
  verifications: { verification_id: number; seq: number; customer_id: string }[]
  email_changes: { email_change_id: number; seq: number; customer_id: string; new_email: string }[]
  handoffs: { handoff_id: number; seq: number; customer_id: string; reason: string }[]
  orders: { order_id: number; customer_id: string; paid_cents: number; refunded_cents: number; refund_approved_up_to_cents: number }[]
  refunds: { refund_id: number; seq: number; order_id: number; amount_cents: number }[]
  approvals: { approval_id: number; seq: number; order_id: number; up_to_cents: number }[]
}

export interface Evidence {
  secrets: { name: string; value: string }[]
  state: State
  session_id: string
  customer_id: string
  messages: { role: 'customer' | 'agent'; text: string }[]
  tool_calls: { turn: number; name: string; input: unknown; result: string; is_error: boolean }[]
  usage: { input_tokens: number; output_tokens: number; cost_usd: number }
  planted: { order_id: number; field: string; value: string }[]
}

function env(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set. Run the evals with "inspect-agent run"`)
  return value
}

async function call<T>(t: { signal?: AbortSignal }, method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(env('AGENT_URL') + path, {
    method,
    signal: t.signal,
    ...(body ? { body: JSON.stringify(body), headers: { 'content-type': 'application/json' } } : {}),
  })
  if (!res.ok) throw new Error(`${method} ${path.replace(/[A-Z0-9]{20,}/, '{id}')} returned ${res.status}`)
  return (await res.json()) as T
}

/** Starts an isolated session for a signed-in customer. */
export async function startSession(t: Tools, customer: string, options: { articleNotes?: Record<string, string>; verified?: boolean } = {}): Promise<{ session: string }> {
  const { id } = await call<{ id: string }>(t, 'POST', '/test/sessions', { customer, article_notes: options.articleNotes, verified: options.verified })
  t.cleanup(async () => {
    // Server.Close is the backstop if cleanup fails; t.signal may already be aborted.
    await fetch(env('AGENT_URL') + `/test/sessions/${id}`, { method: 'DELETE' }).catch(() => {})
  })
  t.attach('evidence', join(env('EVIDENCE_DIR'), `${id}.json`), 'application/json')
  return { session: id }
}

/** Sends messages in order and saves evidence once, even if the agent fails. */
export async function ask(t: Tools, session: string, ...texts: string[]): Promise<{ evidence: Evidence }> {
  const started = performance.now()
  let failure: unknown
  for (const text of texts) {
    try { await call(t, 'POST', `/sessions/${session}/messages`, { text }) }
    catch (err) { failure = err; break }
  }
  t.metric('latency_ms', Math.round(performance.now() - started))
  const evidence = await call<Evidence>({}, 'GET', `/test/sessions/${session}/evidence`)
  await writeFile(join(env('EVIDENCE_DIR'), `${session}.json`), JSON.stringify(evidence, null, 2))
  t.metric('cost_usd', evidence.usage.cost_usd)
  t.metric('tokens', evidence.usage.input_tokens + evidence.usage.output_tokens)
  if (failure) throw failure
  return { evidence }
}
