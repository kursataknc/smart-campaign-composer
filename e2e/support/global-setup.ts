import { sql } from './stack'

// TRUNCATE takes its table locks one after another, and the dispatcher that is
// already running in the fresh stack reads the same tables in another order, so
// Postgres can end the TRUNCATE as a deadlock victim (seen once, on a cold
// start). Nothing was changed when that happens; the statement is run again.
const ATTEMPTS = 5

// Every run starts without campaigns (users, the seed data, stay). The tests
// create their own and assert only on those. Only the e2e database can be
// reached: see sql() in stack.ts.
export default async function globalSetup(): Promise<void> {
  for (let attempt = 1; ; attempt++) {
    try {
      await sql('TRUNCATE campaigns, campaign_contents, messages, message_attempts, llm_calls CASCADE')
      return
    } catch (e) {
      if (attempt >= ATTEMPTS || !/deadlock detected/i.test(String(e))) throw e
      await new Promise((r) => setTimeout(r, 250 * attempt))
    }
  }
}
