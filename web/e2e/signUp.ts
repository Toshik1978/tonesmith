import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { type Browser, expect } from '@playwright/test'

// How the specs that run against the service get their users: an administrator with the setup link of the command line, as
// an operator makes the first one, and anybody else with an invite.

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

// operator runs a command of the operator, such as `tonesmith admin setup-link`, against the same database and
// configuration as the service under test, and returns what it prints.
export function operator(...command: string[]): string {
  // The command reads a .env file from its working directory, so it runs in an empty one: the .env of a developer must
  // not change the settings of the run, which come from the environment alone.
  const cwd = mkdtempSync(join(tmpdir(), 'tonesmith-e2e-'))
  try {
    // What the command is asked for is on stdout; its log lines go to stderr, which is kept for a failure.
    return execFileSync(environment('TONESMITH_E2E_BINARY'), command, {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    }).trim()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
}

// setupLink issues the setup link of an administrator, which the command prints alone.
export function setupLink(email: string): string {
  return operator('admin', 'setup-link', '--email', email)
}

// joined makes the account of a person whom the administrator of the shared session invites, and returns a browser in
// which they are signed in.
export async function joined(
  browser: Browser,
  { email, name, password }: { email: string; name: string; password: string },
) {
  const admin = await browser.newContext({ storageState: environment('TONESMITH_E2E_SESSION') })
  const invited = await admin.request.post('/api/v1/admin/invites', { data: { email } })
  expect(invited.status()).toBe(201)
  const { url } = (await invited.json()) as { url: string }
  await admin.close()

  // Without the session that a spec may start its own browsers with.
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } })
  const answer = await context.request.post('/api/v1/links/complete', {
    data: { token: new URL(url).hash.slice(1), display_name: name, password },
  })
  expect(answer.ok()).toBe(true)

  return context
}
