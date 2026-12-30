import { createHmac } from 'node:crypto'

import { expect, test, type BrowserContext, type CDPSession, type Page } from '@playwright/test'

import { expectNoViolations, expectToFit } from './helpers'
import { environment } from './signUp'

// Settings, Security against the running service: a user protects their password with an authenticator app, signs in
// with a code of it and with a recovery code, also after a reset link, and removes the app, as an administrator does
// for them later. The user is one of their own, invited through the API, so that nothing here ends the session the
// other specs start with. The steps build on each other and share a browser.

const email = 'sam.secure@example.com'
const userName = 'Sam Secure'
const firstPassword = 'security passphrase for the e2e run'
const newPassword = 'second security passphrase of the e2e run'
let password = firstPassword

test.describe.configure({ mode: 'serial' })

let admin: BrowserContext
let context: BrowserContext
let page: Page
let key = ''
let recoveryCodes: string[] = []

test.beforeAll(async ({ browser }) => {
  admin = await browser.newContext({ storageState: environment('TONESMITH_E2E_SESSION') })
  const invited = await admin.request.post('/api/v1/admin/invites', { data: { email } })
  expect(invited.status()).toBe(201)
  const { url } = (await invited.json()) as { url: string }

  context = await browser.newContext()
  const joined = await context.request.post('/api/v1/links/complete', {
    data: { token: new URL(url).hash.slice(1), display_name: userName, password },
  })
  expect(joined.status()).toBe(204)
  page = await context.newPage()
})

test.afterAll(async () => {
  await context?.close()
  await admin?.close()
})

const step = () => Math.floor(Date.now() / 30_000)

// codeOf is the code of the authenticator app for a key at a time step (RFC 6238).
function codeOf(secretKey: string, at: number): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  const bits = [...secretKey]
    .map((char) => alphabet.indexOf(char).toString(2).padStart(5, '0'))
    .join('')
  const secret = Buffer.from(bits.match(/.{8}/g)!.map((byte) => parseInt(byte, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(at))
  const hash = createHmac('sha1', secret).update(counter).digest()
  const number = hash.readUInt32BE(hash[19]! & 15) & 0x7fffffff

  return String(number % 1_000_000).padStart(6, '0')
}

// A code works once, so each call for a key takes a later time step than the one before. The service accepts the step
// after the current one too, so two calls need no waiting.
const lastSteps = new Map<string, number>()
function nextCode(secretKey: string): string {
  const at = Math.max(step(), (lastSteps.get(secretKey) ?? 0) + 1)
  lastSteps.set(secretKey, at)

  return codeOf(secretKey, at)
}

// wrongCode is a code that the service refuses, whichever of the steps around now it reads.
function wrongCode(secretKey: string): string {
  const right = [-1, 0, 1, 2].map((offset) => codeOf(secretKey, step() + offset))

  return ['000000', '111111', '222222', '333333', '444444'].find((code) => !right.includes(code))!
}

const button = (name: string) => page.getByRole('button', { name, exact: true })
const codeField = () => page.getByRole('textbox', { name: 'Code', exact: true })
const shownCodes = () =>
  page.getByRole('list', { name: 'Your recovery codes' }).getByRole('listitem')
const account = () => button(`Account: ${userName}`)

// expectUsable holds what the page shows now to the rules of every page, on a phone and on a wide screen.
async function expectUsable(of: Page = page) {
  for (const width of [360, 1280]) {
    await of.setViewportSize({ width, height: 800 })
    await expectToFit(of, width, of.locator('main').locator('a:visible, button, input:visible'))
    await expectNoViolations(of)
  }
}

// expectQuestion holds an open question to the same rules, with the focus on the answer that loses nothing.
async function expectQuestion(of: Page, safe: string) {
  const question = of.getByRole('alertdialog')
  await expect(question.getByRole('button', { name: safe, exact: true })).toBeFocused()
  for (const width of [360, 1280]) {
    await of.setViewportSize({ width, height: 800 })
    await expectToFit(of, width, question.locator('button'))
    await expectNoViolations(of, { within: '[role="alertdialog"]' })
  }
}

async function signOut() {
  await account().click()
  await button('Sign out').click()
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
}

async function givePassword() {
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password').fill(password)
  await button('Sign in').click()
}

async function giveCode(code: string) {
  await codeField().fill(code)
  await button('Continue').click()
}

// setUp turns the app on from the Security section and leaves the codes on the screen.
async function setUp() {
  await page.goto('/settings/security')
  await button('Set up an authenticator app').click()
  await expect(page.getByRole('img', { name: 'QR code' })).toBeVisible()
  key = (await page.locator('[data-key]').innerText()).replace(/\s/g, '')
  await giveSetupCode(nextCode(key))
  await expect(shownCodes()).toHaveCount(10)
}

async function giveSetupCode(code: string) {
  await codeField().fill(code)
  await button('Turn it on').click()
}

async function saved() {
  await button('I have saved the codes').click()
  await expect(shownCodes()).toHaveCount(0)
}

// leaveForApp follows the name of the product instead of pressing Continue: whoever does that is signed in already.
async function leaveForApp() {
  await page.getByRole('link', { name: 'ToneSmith' }).click()
  await expect(page.getByRole('heading', { name: 'Library', exact: true })).toBeVisible()
  await expect(account()).toBeVisible()
}

// expectRefused gives a code after the password and expects it to sign nobody in.
async function expectRefused(code: string) {
  await giveCode(code)
  await expect(page.getByRole('alert')).toBeVisible()
  await expect(codeField()).toHaveValue('')
  await expectNobodySignedIn()
}

// expectNobodySignedIn says that the step before the code has signed nobody in.
async function expectNobodySignedIn() {
  expect((await context.request.get('/api/v1/me')).status()).toBe(401)
}

test('the user sets up an authenticator app and keeps the recovery codes', async () => {
  await page.goto('/settings/security')
  await expect(button('Set up an authenticator app')).toBeVisible()
  await expectUsable()

  await button('Set up an authenticator app').click()
  const qrCode = page.getByRole('img', { name: 'QR code' })
  await expect(qrCode).toBeVisible()
  // The policy of the page lets the image of the answer load.
  await expect
    .poll(() => qrCode.evaluate((image: HTMLImageElement) => image.naturalWidth))
    .toBeGreaterThan(0)
  await expectUsable()
  key = (await page.locator('[data-key]').innerText()).replace(/\s/g, '')

  await giveSetupCode(wrongCode(key))
  await expect(codeField()).toHaveAttribute('aria-invalid', 'true')
  await expect(codeField()).toBeFocused()
  await expectUsable()

  await giveSetupCode(nextCode(key))
  await expect(shownCodes()).toHaveCount(10)
  await expectUsable()
  recoveryCodes = await shownCodes().allInnerTexts()
  const download = page.waitForEvent('download')
  await button('Download').click()
  expect((await download).suggestedFilename()).toBe('tonesmith-recovery-codes.txt')

  // Leaving without saying that they are saved asks first.
  await page.getByRole('link', { name: 'Sessions' }).click()
  await expectQuestion(page, 'Stay')
  await page.getByRole('alertdialog').getByRole('button', { name: 'Stay' }).click()
  await expect(shownCodes()).toHaveCount(10)

  await saved()
  await expect(page.getByText('10 recovery codes left')).toBeVisible()
  await expectUsable()
})

test('the password signs in only with a code of the app', async () => {
  await signOut()
  await givePassword()
  await expect(codeField()).toBeFocused()
  await expectNobodySignedIn()
  await expectUsable()

  await giveCode(wrongCode(key))
  await expect(page.getByRole('alert')).toBeVisible()
  await expect(codeField()).toBeFocused()
  await expect(codeField()).toHaveValue('')
  await expectUsable()
  await expectNobodySignedIn()

  await giveCode(nextCode(key))
  await expect(account()).toBeVisible()
})

test('a recovery code signs in once, and the page says how many are left', async () => {
  await signOut()
  await givePassword()
  await giveCode(recoveryCodes[0]!)

  await expect(page.getByText('You have 9 recovery codes left.')).toBeVisible()
  await expect(button('Continue')).toBeFocused()
  // The notice still shows, and the page knows already who is signed in.
  await expect(account()).toBeVisible()
  await expectUsable()
  await leaveForApp()

  await signOut()
  await givePassword()
  await expectRefused(recoveryCodes[0]!)

  await giveCode(recoveryCodes[1]!)
  await expect(page.getByText('You have 8 recovery codes left.')).toBeVisible()
  await button('Continue').click()
  await expect(account()).toBeVisible()
})

test('a password that was reset by a link still asks for a code', async () => {
  const listed = await admin.request.get('/api/v1/admin/users')
  const { users } = (await listed.json()) as { users: { id: string; email: string }[] }
  const id = users.find((user) => user.email === email)!.id
  const issued = await admin.request.post(`/api/v1/admin/users/${id}/reset-link`)
  expect(issued.status()).toBe(201)
  const { url } = (await issued.json()) as { url: string }

  await signOut()
  await page.goto(url)
  password = newPassword
  await page.getByLabel(/^New password/).fill(password)
  await button('Set password').click()

  await expect(page.getByRole('heading', { name: 'Enter your code' })).toBeVisible()
  await expect(codeField()).toBeFocused()
  await expectNobodySignedIn()
  await expectUsable()
  await giveCode(recoveryCodes[2]!)
  await expect(page.getByText('You have 7 recovery codes left.')).toBeVisible()
  await expect(account()).toBeVisible()
  await leaveForApp()
})

test('new recovery codes replace the earlier ones', async () => {
  await page.goto('/settings/security')
  await button('Make new recovery codes').click()
  await expectQuestion(page, 'Cancel')
  await button('Make new codes').click()

  await expect(shownCodes()).toHaveCount(10)
  const renewed = await shownCodes().allInnerTexts()
  expect(renewed).not.toContain(recoveryCodes[3])
  await saved()
  await expect(page.getByText('10 recovery codes left')).toBeVisible()

  // An earlier code, never used, signs in no more; a new one does.
  await signOut()
  await givePassword()
  await expectRefused(recoveryCodes[3]!)
  await giveCode(renewed[0]!)
  await expect(page.getByText('You have 9 recovery codes left.')).toBeVisible()
  await button('Continue').click()
  await expect(account()).toBeVisible()
})

test('without the app the password signs in by itself again', async () => {
  await page.goto('/settings/security')
  await button('Remove the authenticator app').click()
  await expectQuestion(page, 'Cancel')
  await button('Remove').click()
  await expect(button('Set up an authenticator app')).toBeVisible()

  await signOut()
  await givePassword()
  await expect(account()).toBeVisible()
})

// The lost phone: whoever has neither the app nor a recovery code has it removed by an administrator.
test('an administrator removes the app of a user, whose sessions end', async () => {
  await setUp()
  await saved()

  const adminPage = await admin.newPage()
  await adminPage.goto('/settings/admin/users')
  await adminPage.getByRole('button', { name: `Manage ${userName} (${email})` }).click()
  const details = adminPage.getByRole('dialog', { name: userName })
  const remove = details.getByRole('button', { name: 'Remove authenticator app' })
  for (const width of [360, 1280]) {
    await adminPage.setViewportSize({ width, height: 800 })
    await expectToFit(adminPage, width, details.locator('button:visible'))
    await expectNoViolations(adminPage, { within: 'dialog[open]' })
  }
  await remove.click()
  const question = adminPage.getByRole('alertdialog')
  await expect(question).toContainText('signed out everywhere')
  // axe does not know that one modal dialog covers another, and leaves the contrast of the upper one unmeasured over
  // the text below. That text is inert and behind the backdrop, so it is taken out of the picture while axe looks.
  const behind = adminPage.locator('dialog[open]:not([role="alertdialog"]) [data-dialog-box]')
  await behind.evaluate((box: HTMLElement) => (box.style.visibility = 'hidden'))
  await expectQuestion(adminPage, 'Cancel')
  await behind.evaluate((box: HTMLElement) => (box.style.visibility = ''))
  await question.getByRole('button', { name: 'Remove authenticator app' }).click()

  await expect(details.getByText('Not set up')).toBeVisible()
  await expect(remove).toHaveCount(0)
  await adminPage.close()

  await expectNobodySignedIn()
  await page.goto('/')
  await givePassword()
  await expect(account()).toBeVisible()
})

// Passkeys against the running service, with the virtual authenticator of the browser: a user adds one, signs in with
// it and lets it be all they have, and gets a password back with a reset link. The user is one of their own, and the
// authenticator lives in their tab.
test.describe('passkeys', () => {
  const patEmail = 'pat.passkey@example.com'
  const patName = 'Pat Passkey'
  const patPassword = 'passkey passphrase for the e2e run'

  let pat: BrowserContext
  let tab: Page
  let authenticator: { session: CDPSession; id: string }
  // The key of the authenticator app that the account has for a time.
  let appKey = ''

  test.beforeAll(async ({ browser }) => {
    const invited = await admin.request.post('/api/v1/admin/invites', { data: { email: patEmail } })
    expect(invited.status()).toBe(201)
    const { url } = (await invited.json()) as { url: string }

    pat = await browser.newContext()
    const joined = await pat.request.post('/api/v1/links/complete', {
      data: { token: new URL(url).hash.slice(1), display_name: patName, password: patPassword },
    })
    expect(joined.status()).toBe(204)
    tab = await pat.newPage()

    // A device with a screen lock that holds discoverable passkeys, and whose user agrees at once.
    const session = await pat.newCDPSession(tab)
    await session.send('WebAuthn.enable')
    const { authenticatorId } = await session.send('WebAuthn.addVirtualAuthenticator', {
      options: {
        protocol: 'ctap2',
        transport: 'internal',
        hasResidentKey: true,
        hasUserVerification: true,
        isUserVerified: true,
        automaticPresenceSimulation: true,
      },
    })
    authenticator = { session, id: authenticatorId }
  })

  test.afterAll(async () => {
    await pat?.close()
  })

  const press = (name: string) => tab.getByRole('button', { name, exact: true }).click()
  const menu = () => tab.getByRole('button', { name: `Account: ${patName}` })
  const rows = () => tab.getByRole('region', { name: 'Passkeys' }).getByRole('listitem')
  const signedOutHeading = () => tab.getByRole('heading', { name: 'Sign in' })

  // agrees says whether the person at the device passes its screen lock. A browser ends the request of one who does
  // not as it ends one that was cancelled.
  async function agrees(isUserVerified: boolean) {
    await authenticator.session.send('WebAuthn.setUserVerified', {
      authenticatorId: authenticator.id,
      isUserVerified,
    })
  }

  async function addPasskey(name: string) {
    await tab.getByLabel('Name of the new passkey').fill(name)
    await press('Add a passkey')
  }

  async function signOutOfPat() {
    await menu().click()
    await press('Sign out')
    await expect(signedOutHeading()).toBeVisible()
  }

  async function signInWithPasskey() {
    await press('Sign in with a passkey')
    await expect(menu()).toBeVisible()
  }

  const signedIn = async (context: BrowserContext) =>
    (await context.request.get('/api/v1/me')).status()

  test('a user adds a passkey, which the page lists, and cannot add it twice', async () => {
    await tab.goto('/settings/security')
    await expect(tab.getByText('You have no passkey yet.')).toBeVisible()
    await expectUsable(tab)

    // Closing the dialog of the device is no failure, and leaves the page as it was.
    await agrees(false)
    await addPasskey('Work laptop')
    await expect(tab.getByRole('status').filter({ hasText: 'Waiting' })).toHaveCount(0)
    await expect(tab.getByRole('button', { name: 'Add a passkey' })).not.toHaveAttribute(
      'aria-disabled',
    )
    await expect(tab.getByRole('alert')).toHaveCount(0)
    await expect(rows()).toHaveCount(0)

    await agrees(true)
    await press('Add a passkey')
    await expect(rows()).toHaveCount(1)
    await expect(rows()).toContainText('Work laptop')
    await expect(rows()).toContainText('Never used.')
    await expectUsable(tab)

    await addPasskey('Again')
    await expect(tab.getByRole('alert')).toHaveText(
      'This device has a passkey of your account already.',
    )
    await expect(rows()).toHaveCount(1)
    await expectUsable(tab)

    await press('Rename')
    await expect(tab.getByLabel('New name')).toBeFocused()
    await expectUsable(tab)
    await tab.keyboard.type(' at home')
    await tab.keyboard.press('Enter')
    await expect(rows()).toContainText('Work laptop at home')
    await expect(tab.getByRole('button', { name: 'Rename', exact: true })).toBeFocused()
  })

  test('the passkey signs in without an address, a password or a code', async () => {
    // With an authenticator app, the password would ask for a code.
    await tab.goto('/settings/security')
    await press('Set up an authenticator app')
    appKey = (await tab.locator('[data-key]').innerText()).replace(/\s/g, '')
    await tab.getByRole('textbox', { name: 'Code', exact: true }).fill(nextCode(appKey))
    await press('Turn it on')
    await press('I have saved the codes')

    await signOutOfPat()
    await expectUsable(tab)
    await agrees(false)
    await press('Sign in with a passkey')
    const passkeyButton = tab.getByRole('button', { name: 'Sign in with a passkey' })
    await expect(passkeyButton).not.toHaveAttribute('aria-disabled')
    await expect(tab.getByRole('alert')).toHaveCount(0)
    expect(await signedIn(pat)).toBe(401)

    await agrees(true)
    await passkeyButton.focus()
    await tab.keyboard.press('Enter')
    await expect(menu()).toBeVisible()
    await tab.goto('/settings/security')
    await expect(rows()).toContainText('Last used')
  })

  test('a passkey signs in again for a change that needs a recent sign-in', async () => {
    // The session is not old enough for the server to refuse, so the refusal is made up.
    await tab.route('**/api/v1/me/passkeys/start', (route) =>
      route.fulfill({
        status: 403,
        contentType: 'application/problem+json',
        json: { code: 'reconfirmation_required' },
      }),
    )
    await addPasskey('Another')
    await expect(tab.getByRole('alert')).toContainText(
      'Sign in again with your passkey, or with your password and a code',
    )
    await expectUsable(tab)
    await tab.unroute('**/api/v1/me/passkeys/start')

    await press('Sign out and sign in again')
    await expect(signedOutHeading()).toBeVisible()
    await signInWithPasskey()
    await expect(tab).toHaveURL(/\/settings\/security$/)
  })

  test('without the password the passkey is the only way in, and cannot be removed', async ({
    browser,
  }) => {
    const elsewhere = await browser.newContext()
    const second = await elsewhere.newPage()
    await second.goto('/')
    await second.getByLabel('Email').fill(patEmail)
    await second.getByLabel('Password').fill(patPassword)
    await second.getByRole('button', { name: 'Sign in', exact: true }).click()
    await second.getByRole('textbox', { name: 'Code', exact: true }).fill(nextCode(appKey))
    await second.getByRole('button', { name: 'Continue' }).click()
    await expect(second.getByRole('button', { name: `Account: ${patName}` })).toBeVisible()
    expect(await signedIn(elsewhere)).toBe(200)

    await tab.goto('/settings/security')
    await press('Remove the password')
    await expect(tab.getByRole('alertdialog')).toContainText(
      'Your authenticator app and its recovery codes go with it.',
    )
    await expectQuestion(tab, 'Cancel')
    await tab.getByRole('alertdialog').getByRole('button', { name: 'Remove the password' }).click()

    await expect(tab.getByText('Your account has no password. You can set one')).toBeVisible()
    await expect(tab.getByRole('heading', { name: 'Password', exact: true })).toBeFocused()
    await expect(tab.getByText('there is nothing that an authenticator app')).toBeVisible()
    await expectUsable(tab)
    // The other sessions end with the password, and this one goes on.
    expect(await signedIn(elsewhere)).toBe(401)
    expect(await signedIn(pat)).toBe(200)
    await elsewhere.close()
    // A toast moves into a dialog that opens, and is not what the question is measured with.
    await tab.locator('[data-toast] button').click()

    await press('Remove')
    await expectQuestion(tab, 'Cancel')
    await tab.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
    await expect(tab.getByRole('alert')).toHaveText(
      'This is your last way to sign in. Add another one first.',
    )
    await expect(rows()).toHaveCount(1)
    await expectUsable(tab)

    await signOutOfPat()
    await signInWithPasskey()
  })

  test('a browser or an instance without passkeys says so and offers none', async ({ browser }) => {
    const without = await browser.newContext()
    await without.addCookies(await pat.cookies())
    await without.addInitScript(() => {
      Reflect.deleteProperty(window, 'PublicKeyCredential')
    })
    const old = await without.newPage()
    await old.goto('/settings/security')
    await expect(old.getByText('This browser cannot use passkeys.')).toBeVisible()
    await expect(old.getByRole('button', { name: 'Add a passkey' })).toHaveCount(0)
    await expectUsable(old)

    // Signing out here would lock the user out, so they are asked first.
    await old.getByRole('button', { name: `Account: ${patName}` }).click()
    await old.getByRole('button', { name: 'Sign out', exact: true }).click()
    await expect(old.getByRole('alertdialog')).toContainText('this browser cannot use passkeys')
    await expectQuestion(old, 'Cancel')
    await old.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click()
    expect(await signedIn(without)).toBe(200)

    await without.clearCookies()
    await old.goto('/sign-in')
    await expect(old.getByRole('heading', { name: 'Sign in' })).toBeVisible()
    await expect(old.getByRole('button', { name: 'Sign in with a passkey' })).toHaveCount(0)
    await without.close()

    // The run has a domain name, so the answer of an instance without one is made up.
    await tab.route('**/api/v1/me/security', async (route) => {
      const answer = await route.fetch()
      await route.fulfill({
        response: answer,
        json: { ...(await answer.json()), passkeys_available: false },
      })
    })
    await tab.goto('/settings/security')
    await expect(tab.getByText('This instance cannot use passkeys: it needs')).toBeVisible()
    await expect(tab.getByRole('button', { name: 'Add a passkey' })).toHaveCount(0)
    await expectUsable(tab)
    await tab.unroute('**/api/v1/me/security')
  })

  test('a reset link gives a password back and shows the passkeys that remain', async () => {
    const listed = await admin.request.get('/api/v1/admin/users')
    const { users } = (await listed.json()) as { users: { id: string; email: string }[] }
    const id = users.find((user) => user.email === patEmail)!.id

    const adminPage = await admin.newPage()
    await adminPage.goto('/settings/admin/users')
    await adminPage.getByRole('button', { name: `Manage ${patName} (${patEmail})` }).click()
    const details = adminPage.getByRole('dialog', { name: patName })
    await expect(details.locator('dt:text-is("Ways to sign in") + dd')).toHaveText('Passkey')
    await adminPage.close()

    const issued = await admin.request.post(`/api/v1/admin/users/${id}/reset-link`)
    expect(issued.status()).toBe(201)
    const { url } = (await issued.json()) as { url: string }

    await signOutOfPat()
    await tab.goto(url)
    await tab.getByLabel(/^New password/).fill(patPassword)
    await press('Set password')

    await expect(tab.getByRole('heading', { name: 'Your password is set' })).toBeFocused()
    await expect(tab.getByRole('main').getByRole('listitem')).toContainText('Work laptop at home')
    await expectUsable(tab)
    await press('Continue')
    await expect(tab.getByRole('heading', { name: 'Library', exact: true })).toBeVisible()

    // With a password again, the last passkey can go.
    await tab.goto('/settings/security')
    await press('Remove')
    await tab.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
    await expect(tab.getByText('You have no passkey yet.')).toBeVisible()
  })
})
