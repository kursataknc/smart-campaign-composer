import { sql, uuidOrThrow } from './stack'

/**
 * Marks messages of a campaign that really was sent as failed, with the attempt
 * rows a failed send leaves: `transient` (HTTP 503) and `timeout_ambiguous` (no
 * answer, so possibly delivered). The mock provider replays an idempotency key,
 * so no fault rate can make a message end ambiguous on demand (ADR-0008 update);
 * everything after this call (the failed view, the confirmation gate, the
 * server's round checks, the resend and the dispatcher) is the real code.
 */
export async function forgeFailures(campaignId: string, n: { transient: number; ambiguous: number }): Promise<void> {
  const id = uuidOrThrow(campaignId)
  const t = Math.trunc(n.transient)
  const total = t + Math.trunc(n.ambiguous)
  const out = await sql(`
    WITH picked AS (
      SELECT id, row_number() OVER (ORDER BY id) AS n FROM messages
      WHERE campaign_id = '${id}' AND status = 'sent' AND channel = 'sms' ORDER BY id LIMIT ${total}
    ), upd AS (
      UPDATE messages m SET status = 'failed', attempts = m.attempt_base + 5, provider_message_id = NULL, sent_at = NULL, locked_until = NULL,
             last_error = CASE WHEN p.n <= ${t} THEN 'transient: http 503' ELSE 'ambiguous: timeout' END
      FROM picked p WHERE m.id = p.id RETURNING m.id, p.n
    ), ins AS (
      INSERT INTO message_attempts (message_id, attempt_no, outcome, http_status, latency_ms)
      SELECT id, 5, CASE WHEN n <= ${t} THEN 'transient' ELSE 'timeout_ambiguous' END, CASE WHEN n <= ${t} THEN 503 END, 20 FROM upd
      RETURNING 1
    ) SELECT count(*) FROM ins`)
  if (Number(out) !== total) throw new Error(`forged ${out} failures, wanted ${total}: the campaign has too few sent SMS messages`)
}
