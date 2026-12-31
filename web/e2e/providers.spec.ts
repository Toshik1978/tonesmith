import { readFileSync } from 'node:fs'

import {
  expect,
  request,
  test,
  type APIRequestContext,
  type Browser,
  type BrowserContext,
  type Page,
} from '@playwright/test'

import { adminPassword } from './global-setup'
import { expectNoViolations, expectToFit } from './helpers'
import { administrators, environment, operator } from './signUp'

// Identity providers against the running service, all through the pages: an administrator adds one, a user links their
// identity and signs in with it, an invitee joins with one, a failure at the provider leads back with a message, and
// password sign-in is turned off, is refused where it must be, and comes back, from the page and from the operator.
// Only a real browser proves that a link starts from a page of the instance itself, and that the way through the
// provider comes back with the cookies it needs.
//
// The provider is a program for tests that scripts/e2e.sh starts (internal/testutil/fakeoidc/provider). Its certificate
// is trusted by the service alone, so the browser is told to accept it. The steps build on each other; at the end the
// instance is as the specs that follow expect it: password sign-in on and no provider.

interface Provider {
  issuer: string
  control: string
  client_id: string
  client_secret: string
}

const provider = JSON.parse(readFileSync(environment('TONESMITH_E2E_PROVIDER'), 'utf8')) as Provider

const providerName = 'Example ID'
const email = 'pat.linked@example.com'
const userName = 'Pat Linked'
const password = 'provider passphrase for the e2e run'
const joinedEmail = 'ines.invited@example.com'
const inesName = 'Ines Invited'
// A user with a password only, who has no way in while password sign-in is off.
const strandedEmail = 'noor.stranded@example.com'
const command = 'enable-password-sign-in'

test.describe.configure({ mode: 'serial' })
test.use({ ignoreHTTPSErrors: true })

let admin: APIRequestContext
let control: APIRequestContext
let context: BrowserContext
let page: Page
// The administrator, in a session of their own that is recent enough to link an identity.
let office: BrowserContext
let ada: Page
const users: string[] = []

// signsIn chooses who the provider signs in from now on.
async function signsIn(subject: string, address: string, name: string) {
  const chosen = await control.put('/user', { data: { subject, email: address, name } })
  expect(chosen.status()).toBe(204)
}

async function invite(address: string): Promise<string> {
  const invited = await admin.post('/api/v1/admin/invites', { data: { email: address } })
  expect(invited.status()).toBe(201)

  return ((await invited.json()) as { url: string }).url
}

// The accounts that this spec makes are removed at its end, by the address they were invited with.
async function idOf(address: string): Promise<string | undefined> {
  const listed = await admin.get('/api/v1/admin/users')
  const { users: all } = (await listed.json()) as { users: { id: string; email: string }[] }

  return all.find((user) => user.email === address)?.id
}

// addDevice gives the tab a device with a screen lock that holds passkeys, and whose user agrees at once.
async function addDevice(of: BrowserContext, tab: Page) {
  const session = await of.newCDPSession(tab)
  await session.send('WebAuthn.enable')
  await session.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
}

test.beforeAll(async ({ browser, baseURL }) => {
  admin = await request.newContext({
    baseURL,
    storageState: environment('TONESMITH_E2E_SESSION'),
  })
  control = await request.newContext({ baseURL: provider.control })

  const url = await invite(email)
  context = await browser.newContext({ ignoreHTTPSErrors: true })
  const joined = await context.request.post('/api/v1/links/complete', {
    data: { token: new URL(url).hash.slice(1), display_name: userName, password },
  })
  expect(joined.status()).toBe(204)
  users.push(email, joinedEmail, strandedEmail)
  const stranded = await browser.newContext({ ignoreHTTPSErrors: true })
  const theirs = await stranded.request.post('/api/v1/links/complete', {
    data: {
      token: new URL(await invite(strandedEmail)).hash.slice(1),
      display_name: 'Noor Stranded',
      password,
    },
  })
  expect(theirs.status()).toBe(204)
  await stranded.close()
  page = await context.newPage()
  await addDevice(context, page)

  office = await browser.newContext({ ignoreHTTPSErrors: true })
  const signedIn = await office.request.post('/api/v1/auth/sign-in', {
    data: { email: administrators().shared, password: adminPassword },
  })
  expect(signedIn.status()).toBe(204)
  await office.grantPermissions(['clipboard-read', 'clipboard-write'])
  ada = await office.newPage()
})

test.afterAll(async () => {
  // Back to how the other specs expect the instance, also after a test that failed: passwords on, by the operator's
  // command, which needs no session, then nobody who has only the provider, then no provider. A step that fails fails
  // the run, as what is left would reach the specs that follow; soft, so that the other steps still run.
  expect.soft(operator('admin', command)).toContain('password sign-in is')
  for (const address of users) {
    const id = await idOf(address)
    if (id) {
      const removed = await admin.delete(`/api/v1/admin/users/${id}`)
      expect.soft(removed.status(), `removing ${address}`).toBe(204)
    }
  }
  const listed = await admin.get('/api/v1/admin/identity-providers')
  for (const { id } of (await listed.json()) as { id: string }[]) {
    const removed = await admin.delete(`/api/v1/admin/identity-providers/${id}`)
    expect.soft(removed.status(), 'removing the provider').toBe(204)
  }
  await office?.close()
  await context?.close()
  await control?.dispose()
  await admin?.dispose()
})

const button = (of: Page, name: string) => of.getByRole('button', { name, exact: true })
const link = (of: Page, name: string) => of.getByRole('link', { name, exact: true })

// expectUsable holds what the page shows now to the rules of every page, on a phone and on a wide screen.
async function expectUsable(of: Page) {
  for (const width of [360, 1280]) {
    await of.setViewportSize({ width, height: 800 })
    await expectToFit(of, width, of.locator('main').locator('a:visible, button, input:visible'))
    await expectNoViolations(of)
  }
}

async function signOut(of: Page, name: string) {
  await button(of, `Account: ${name}`).click()
  await button(of, 'Sign out').click()
  await expect(of.getByRole('heading', { name: 'Sign in' })).toBeVisible()
}

// expectQuestion holds an open question to the same rules, with the focus on the answer that loses nothing.
async function expectQuestion(of: Page) {
  const question = of.getByRole('alertdialog')
  await expect(question.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused()
  for (const width of [360, 1280]) {
    await of.setViewportSize({ width, height: 800 })
    await expectToFit(of, width, question.locator('button'))
    await expectNoViolations(of, { within: '[role="alertdialog"]' })
  }
}

const answer = (of: Page, name: string) =>
  of.getByRole('alertdialog').getByRole('button', { name, exact: true }).click()

const card = () => ada.getByRole('listitem').filter({ hasText: provider.issuer })

async function turnOff() {
  await ada.goto('/settings/admin/instance')
  await button(ada, 'Turn off password sign-in').click()
  await expectQuestion(ada)
  await answer(ada, 'Turn it off')
  await expect(ada.getByText('Password sign-in is off.')).toBeVisible()
}

// expectPasswordForm says whether the sign-in page that a visitor sees asks for a password.
async function expectPasswordForm(browser: Browser, offered: boolean) {
  const visitor = await browser.newContext({ ignoreHTTPSErrors: true })
  const visiting = await visitor.newPage()
  await visiting.goto('/sign-in')
  await expect(link(visiting, `Sign in with ${providerName}`)).toBeVisible()
  await expect(visiting.getByLabel('Password')).toHaveCount(offered ? 1 : 0)
  if (!offered) {
    await expect(
      visiting.getByText('Password sign-in is turned off on this instance.'),
    ).toBeVisible()
    await expect(visiting.locator('input')).toHaveCount(0)
    await expectUsable(visiting)
  }
  await visitor.close()
}

test('without a provider password sign-in cannot be turned off', async () => {
  await ada.goto('/settings/admin/instance')

  await expect(ada.getByText('while no identity provider is enabled')).toBeVisible()
  await expect(button(ada, 'Turn off password sign-in')).toHaveCount(0)
  await expectUsable(ada)
})

test('an administrator adds the provider, with the address to register there', async ({
  baseURL,
}) => {
  await ada.goto('/settings/admin/providers')
  await expect(ada.getByText('No identity provider yet')).toBeVisible()
  await expectUsable(ada)
  await button(ada, 'Add identity provider').click()
  const dialog = ada.getByRole('dialog', { name: 'Add identity provider' })
  const field = (label: string) => dialog.getByRole('textbox', { name: label })
  const secret = dialog.getByLabel('Client secret')

  await field('Name').fill(providerName)
  await field('Slug').fill('example-id')
  const address = `${baseURL}/auth/oidc/example-id/callback`
  await expect(field('Redirect address')).toHaveValue(address)
  await dialog.getByRole('button', { name: 'Copy address' }).click()
  expect(await ada.evaluate(() => navigator.clipboard.readText())).toBe(address)

  await field('Issuer URL').fill('http://id.example.com')
  await field('Client ID').fill(provider.client_id)
  await secret.fill(provider.client_secret)
  await dialog.getByRole('button', { name: 'Add provider' }).click()
  await expect(field('Issuer URL')).toHaveAttribute('aria-invalid', 'true')
  await expect(field('Issuer URL')).toBeFocused()
  await expect(secret).toHaveValue('')
  for (const width of [360, 1280]) {
    await ada.setViewportSize({ width, height: 800 })
    // A box to tick is pressed by its label.
    const controls =
      'button:visible, input:not([type="checkbox"]):visible, label:has(input):visible'
    await expectToFit(ada, width, dialog.locator(controls))
    await expectNoViolations(ada, { within: 'dialog[open]' })
  }

  await field('Issuer URL').fill(provider.issuer)
  await secret.fill(provider.client_secret)
  await dialog.getByRole('button', { name: 'Add provider' }).click()

  await expect(dialog).toBeHidden()
  // The address that the server now names is the one that the dialog showed.
  await expect(card().getByRole('textbox', { name: 'Redirect address' })).toHaveValue(address)
  await expect(card().locator('[data-secret]')).toHaveText('Set')
  await expectUsable(ada)
})

test('an administrator who could not sign in without a password cannot turn it off', async () => {
  await ada.goto('/settings/admin/instance')

  await expect(ada.getByText('you could not sign in yourself afterwards')).toBeVisible()
  await expect(button(ada, 'Turn off password sign-in')).toHaveCount(0)
  await expectUsable(ada)
})

test('a user links their identity from the settings', async () => {
  await signsIn('pat-subject', 'pat@provider.example.com', userName)
  await page.goto('/settings/identities')
  await expect(page.getByText('No identity is linked yet.')).toBeVisible()
  await expectUsable(page)

  // A navigation of the page itself, which the service requires of a link.
  await link(page, `Link ${providerName}`).click()

  await expect(page.getByRole('status').filter({ hasText: 'is linked' })).toHaveText(
    `${providerName} is linked.`,
  )
  await expect(page).toHaveURL(/\/settings\/identities$/)
  await expect(page.getByRole('heading', { name: providerName, level: 4 })).toBeVisible()
  await expect(page.getByText('pat@provider.example.com')).toBeVisible()
  await expectUsable(page)
})

test('they sign in through the provider and return to the page they asked for', async () => {
  await signOut(page, userName)
  await page.goto('/settings/sessions')
  await expect(link(page, `Sign in with ${providerName}`)).toBeVisible()
  await expectUsable(page)
  // The passkey and the provider stand as close as providers do among themselves.
  const passkey = await button(page, 'Sign in with a passkey').boundingBox()
  const first = await link(page, `Sign in with ${providerName}`).boundingBox()
  expect(first!.y - (passkey!.y + passkey!.height)).toBeCloseTo(8, 0)

  await link(page, `Sign in with ${providerName}`).click()

  await expect(page).toHaveURL(/\/settings\/sessions$/)
  await expect(button(page, `Account: ${userName}`)).toBeVisible()
})

test('a failure at the provider leads back with a message', async () => {
  await signOut(page, userName)
  const failing = await control.post('/fail', { data: { endpoint: '/token', times: 1 } })
  expect(failing.status()).toBe(204)

  await link(page, `Sign in with ${providerName}`).click()

  await expect(page.getByRole('alert')).toHaveText(
    'The provider could not be reached. Try again later, or sign in another way.',
  )
  await expect(page).toHaveURL(/\/sign-in$/)
  await expectUsable(page)

  await link(page, `Sign in with ${providerName}`).click()
  await expect(button(page, `Account: ${userName}`)).toBeVisible()
})

test('they unlink it, after a question that says what remains', async () => {
  await page.goto('/settings/identities')

  await button(page, `Unlink ${providerName}`).click()

  const question = page.getByRole('alertdialog')
  await expect(question).toContainText('After this you can sign in with your password.')
  await expect(button(page, 'Cancel')).toBeFocused()
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await expectToFit(page, width, question.locator('button'))
    await expectNoViolations(page, { within: '[role="alertdialog"]' })
  }
  await question.getByRole('button', { name: 'Unlink', exact: true }).click()
  await expect(page.getByText('No identity is linked yet.')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Linked identities' })).toBeFocused()
})

test('an identity that is linked to no account does not sign in', async () => {
  await signOut(page, userName)

  // The one that was just unlinked: the provider still knows its holder, this instance does not (001/FR-028).
  await link(page, `Sign in with ${providerName}`).click()

  await expect(page.getByRole('alert')).toContainText(
    'This identity is not linked to an account here.',
  )
  await expect(page).toHaveURL(/\/sign-in$/)
  await expect(button(page, `Account: ${userName}`)).toHaveCount(0)
  await expectUsable(page)
})

let invitee: BrowserContext
let inviteURL = ''

test('a join that fails sends the invitee back to their link', async ({ browser }) => {
  inviteURL = await invite(joinedEmail)
  await signsIn('ines-subject', joinedEmail, inesName)
  invitee = await browser.newContext({ ignoreHTTPSErrors: true })
  const theirs = await invitee.newPage()
  await theirs.goto(inviteURL)
  await expect(link(theirs, `Join with ${providerName}`)).toBeVisible()
  await expectUsable(theirs)
  const failing = await control.post('/fail', { data: { endpoint: '/token', times: 1 } })
  expect(failing.status()).toBe(204)

  await link(theirs, `Join with ${providerName}`).click()

  await expect(theirs.getByRole('alert')).toHaveText(
    'The provider could not be reached. Open your invite link again in a while to join.',
  )
  await theirs.close()
})

test('an invitee joins through the provider', async () => {
  const theirs = await invitee.newPage()
  await theirs.goto(inviteURL)

  await link(theirs, `Join with ${providerName}`).click()

  await expect(theirs.getByRole('heading', { name: 'Songs', exact: true })).toBeVisible()
  await theirs.goto('/settings/identities')
  await expect(theirs.getByRole('heading', { name: providerName, level: 4 })).toBeVisible()
  await invitee.close()
})

test('a provider that is the only way in of a user is neither disabled nor deleted', async () => {
  await ada.goto('/settings/admin/providers')

  for (const [open, confirm] of [
    ['Disable', 'Disable'],
    ['Delete', 'Delete provider'],
  ] as const) {
    await card().getByRole('button', { name: open, exact: true }).click()
    await expectQuestion(ada)
    await answer(ada, confirm)

    await expect(card().getByRole('alert')).toContainText(
      'Some users have no way to sign in but this provider.',
    )
    await expectUsable(ada)
    await ada.reload()
  }
  await expect(card()).toContainText('Enabled')
})

test('the administrator links an identity and turns password sign-in off', async () => {
  // A passkey first, for a user to sign in with while passwords do not.
  const signedIn = await context.request.post('/api/v1/auth/sign-in', { data: { email, password } })
  expect(signedIn.status()).toBe(204)
  await page.goto('/settings/security')
  await page.getByLabel('Name of the new passkey').fill('Work laptop')
  await button(page, 'Add a passkey').click()
  await expect(page.getByRole('region', { name: 'Passkeys' }).getByRole('listitem')).toHaveCount(1)

  await signsIn('admin-subject', 'ada@provider.example.com', 'Ada Admin')
  await ada.goto('/settings/identities')
  await link(ada, `Link ${providerName}`).click()
  await expect(ada.getByRole('heading', { name: providerName, level: 4 })).toBeVisible()

  await ada.goto('/settings/admin/instance')
  const off = button(ada, 'Turn off password sign-in')
  await off.click()
  const question = ada.getByRole('alertdialog', { name: 'Turn off password sign-in?' })
  // At least the one that this spec made; how many there are besides depends on what other specs left.
  await expect(question).toContainText(/active users? (has|have) neither a passkey nor/)
  await expect(question).toContainText(command)
  await expectQuestion(ada)
  await ada.keyboard.press('Enter')
  await expect(question).toBeHidden()
  await expect(off).toBeFocused()
  await expect(ada.getByText('Password sign-in is on.')).toBeVisible()

  await turnOff()
  await expect(ada.getByRole('heading', { name: 'Password sign-in' })).toBeFocused()
  await expect(ada.getByText(command)).toBeVisible()
  await expectUsable(ada)
})

test('while it is off the pages offer no password', async ({ browser }) => {
  await expectPasswordForm(browser, false)

  await ada.goto('/settings/account')
  await expect(ada.getByText('a password cannot be set or changed')).toBeVisible()
  await expectUsable(ada)

  await ada.goto('/settings/admin/users')
  await ada.getByRole('button', { name: `Manage ${userName} (${email})` }).click()
  const details = ada.getByRole('dialog', { name: userName })
  await expect(details.getByText('no reset link can be issued')).toBeVisible()
  await expect(details.getByRole('button', { name: 'Issue reset link' })).toHaveCount(0)
  for (const width of [360, 1280]) {
    await ada.setViewportSize({ width, height: 800 })
    await expectToFit(ada, width, details.locator('button:visible'))
    await expectNoViolations(ada, { within: 'dialog[open]' })
  }

  await ada.goto('/settings/admin/providers')
  await card().getByRole('button', { name: 'Disable', exact: true }).click()
  await answer(ada, 'Disable')
  await expect(card().getByRole('alert')).toContainText('Turn password sign-in on first.')
  await expect(card().getByRole('link', { name: 'Go to Instance settings' })).toBeVisible()
  await expectUsable(ada)
})

test('a passkey and the provider sign in while it is off', async ({ browser }) => {
  await page.goto('/settings/account')
  await signOut(page, userName)
  await expect(page.getByLabel('Password')).toHaveCount(0)
  await button(page, 'Sign in with a passkey').click()
  await expect(button(page, `Account: ${userName}`)).toBeVisible()

  await signsIn('ines-subject', joinedEmail, inesName)
  const theirs = await browser.newContext({ ignoreHTTPSErrors: true })
  const ines = await theirs.newPage()
  await ines.goto('/sign-in')
  await link(ines, `Sign in with ${providerName}`).click()
  await expect(button(ines, `Account: ${inesName}`)).toBeVisible()
  await theirs.close()
})

test('turning it on again brings the password form back', async ({ browser }) => {
  await ada.goto('/settings/admin/instance')

  await button(ada, 'Turn on password sign-in').click()

  await expect(ada.getByText('Password sign-in is on.')).toBeVisible()
  await expect(ada.getByRole('alertdialog')).toHaveCount(0)
  await expectPasswordForm(browser, true)
})

test('the operator turns it on again from the command line', async ({ browser }) => {
  await turnOff()

  expect(operator('admin', command)).toBe('password sign-in is now on')

  await expectPasswordForm(browser, true)
  // The stored password works again.
  const again = await browser.newContext({ ignoreHTTPSErrors: true })
  const signedIn = await again.request.post('/api/v1/auth/sign-in', {
    data: { email, password },
  })
  expect(signedIn.status()).toBe(204)
  await again.close()
  await ada.reload()
  await expect(ada.getByText('Password sign-in is on.')).toBeVisible()
})

test('once nobody depends on it, the provider is disabled, enabled and deleted', async () => {
  const ines = await idOf(joinedEmail)
  expect((await admin.delete(`/api/v1/admin/users/${ines}`)).status()).toBe(204)
  await ada.goto('/settings/admin/providers')

  await card().getByRole('button', { name: 'Disable', exact: true }).click()
  await answer(ada, 'Disable')
  await expect(card()).toContainText('Disabled')
  await card().getByRole('button', { name: 'Enable', exact: true }).click()
  await expect(card()).toContainText('Enabled')

  await card().getByRole('button', { name: 'Delete', exact: true }).click()
  await answer(ada, 'Delete provider')
  await expect(ada.getByText('No identity provider yet')).toBeVisible()
  await expect(ada.getByRole('heading', { name: 'Identity providers' })).toBeFocused()
})
