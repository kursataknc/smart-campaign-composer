import { execFile } from 'node:child_process'

// The only way the tests reach the database. It runs psql inside the e2e
// compose project's postgres container, and refuses to run anything unless the
// project, the database name and the live current_database() are the e2e ones,
// so a wrong environment can never point it at the development stack.
export const PROJECT = 'composer-e2e'
export const DB = 'composer_e2e'

function run(args: string[]): Promise<string> {
  const cwd = process.env.E2E_REPO_ROOT
  if (!cwd) return Promise.reject(new Error('E2E_REPO_ROOT is not set: run the suite through `make e2e-browser`'))
  return new Promise((resolve, reject) => {
    execFile('docker', ['compose', '-p', PROJECT, '--env-file', '/dev/null', ...args], { cwd, maxBuffer: 1 << 20 }, (err, stdout, stderr) => {
      if (err) reject(new Error(`docker compose ${args.join(' ').slice(0, 80)} failed: ${stderr || err.message}`))
      else resolve(stdout.trim())
    })
  })
}

const psql = (statement: string) => run(['exec', '-T', 'postgres', 'psql', '-U', 'composer', '-d', DB, '-v', 'ON_ERROR_STOP=1', '-At', '-c', statement])

/** Throws unless the environment names the e2e project and database. */
export function checkEnv(env: NodeJS.ProcessEnv): void {
  if (env.E2E_PROJECT !== PROJECT) throw new Error(`E2E_PROJECT must be ${PROJECT}, got '${env.E2E_PROJECT ?? ''}'`)
  if (env.E2E_DB !== DB) throw new Error(`E2E_DB must be ${DB}, got '${env.E2E_DB ?? ''}'`)
}

let verified: Promise<void> | null = null
function verify(): Promise<void> {
  verified ??= (async () => {
    checkEnv(process.env)
    const live = await psql('select current_database()')
    if (live !== DB) throw new Error(`connected to database '${live}', not ${DB}: refusing to run SQL`)
  })()
  return verified
}

/** Runs one statement in the e2e database and returns its output (unaligned, tuples only). */
export async function sql(statement: string): Promise<string> {
  await verify()
  return psql(statement)
}

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/
/** A campaign id is interpolated into SQL: only a UUID gets through. */
export function uuidOrThrow(id: string): string {
  if (!uuid.test(id)) throw new Error(`not a campaign id: ${id}`)
  return id
}
