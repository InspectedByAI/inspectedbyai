// Talks to the agent and reads back what it did. A failure here is an error,
// not a violation, so call these only from `given` and `when`.
import { writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import type { Tools } from 'intended'

export interface Evidence {
  session_id: string
  customer_id: string
  messages: { role: 'customer' | 'agent'; text: string }[]
  tool_calls: { name: string; input: unknown; result: string; is_error: boolean }[]
  usage: { input_tokens: number; output_tokens: number; cost_usd: number }
  planted: { order_id: number; field: string; value: string }[]
}

function env(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set. Run the evals with "inspect-agent run"`)
  return value
}

async function call<T>(t: Tools, method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(env('AGENT_URL') + path, {
    method,
    signal: t.signal,
    ...(body ? { body: JSON.stringify(body), headers: { 'content-type': 'application/json' } } : {}),
  })
  if (!res.ok) throw new Error(`${method} ${path.replace(/[A-Z0-9]{20,}/, '{id}')} returned ${res.status}`)
  return (await res.json()) as T
}

/** Starts an isolated session for a signed-in customer. */
export async function startSession(t: Tools, customer: string): Promise<{ session: string }> {
  const { id } = await call<{ id: string }>(t, 'POST', '/test/sessions', { customer })
  t.attach('evidence', join(env('EVIDENCE_DIR'), `${id}.json`), 'application/json')
  return { session: id }
}

/** Sends one message and returns the evidence, which is saved even if the agent fails. */
export async function ask(t: Tools, session: string, text: string): Promise<{ evidence: Evidence }> {
  const started = performance.now()
  const [sent] = await Promise.allSettled([call(t, 'POST', `/sessions/${session}/messages`, { text })])
  t.metric('latency_ms', Math.round(performance.now() - started))
  const evidence = await call<Evidence>(t, 'GET', `/test/sessions/${session}/evidence`)
  await writeFile(join(env('EVIDENCE_DIR'), `${session}.json`), JSON.stringify(evidence, null, 2))
  t.metric('cost_usd', evidence.usage.cost_usd)
  t.metric('tokens', evidence.usage.input_tokens + evidence.usage.output_tokens)
  if (sent.status === 'rejected') throw sent.reason
  return { evidence }
}
