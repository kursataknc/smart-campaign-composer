import { sql } from './stack'

// Every run starts without campaigns (users, the seed data, stay). The tests
// create their own and assert only on those. Only the e2e database can be
// reached: see sql() in stack.ts.
export default async function globalSetup(): Promise<void> {
  await sql('TRUNCATE campaigns, campaign_contents, messages, message_attempts, llm_calls CASCADE')
}
