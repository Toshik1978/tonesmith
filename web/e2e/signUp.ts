import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

// How the specs that run against the service get their users: with the setup link of the command line, as an operator
// makes the first administrator.

// environment is a setting of the run, which scripts/e2e.sh makes.
export function environment(name: string): string {
  const value = process.env[name]
  if (!value) {
    throw new Error(`${name} is not set: run the end-to-end tests with \`task test:e2e\``)
  }

  return value
}

// administrators are the addresses that the service under test names as administrators. Each has one use, so that no
// spec depends on another having run: shared gets the account whose session the specs of other pages start with
// (global-setup.ts), own is set up in the browser by accounts.spec.ts, and spare never gets an account, so that a link
// for it stays open.
export function administrators() {
  const [shared, own, spare] = environment('TONESMITH_ADMIN_EMAILS').split(',')
  if (!shared || !own || !spare) {
    throw new Error(
      'TONESMITH_ADMIN_EMAILS does not name three administrators, as scripts/e2e.sh does',
    )
  }

  return { shared, own, spare }
}

// setupLink issues the setup link of an administrator with `tonesmith admin setup-link`, run against the same database
// and configuration as the service under test.
export function setupLink(email: string): string {
  // The command reads a .env file from its working directory, so it runs in an empty one: the .env of a developer must
  // not change the settings of the run, which come from the environment alone.
  const cwd = mkdtempSync(join(tmpdir(), 'tonesmith-e2e-'))
  try {
    // The command prints the link alone on stdout; its log lines go to stderr, which is kept for a failure.
    return execFileSync(
      environment('TONESMITH_E2E_BINARY'),
      ['admin', 'setup-link', '--email', email],
      { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] },
    ).trim()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
}
