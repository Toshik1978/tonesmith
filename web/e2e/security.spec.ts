import { createHmac } from 'node:crypto'

import { expect, test, type BrowserContext, type Page } from '@playwright/test'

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
  await expect(page.getByRole('heading', { name: 'Nothing here yet' })).toBeVisible()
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
  const behind = adminPage.locator('dialog[open]:not([role="alertdialog"]) .modal-box')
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
