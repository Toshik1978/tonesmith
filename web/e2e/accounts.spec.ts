import { expect, test, type BrowserContext, type Page } from '@playwright/test'

import { adminPassword } from './global-setup'
import { expectNoViolations, expectToFit } from './helpers'
import { administrators, environment, setupLink } from './signUp'

// The way of the first administrator against the running service: they set up their account with the link of the
// command line, sign out and sign in again. The steps build on each other and share one browser.

const publicURL = environment('TONESMITH_PUBLIC_URL')
const { shared, own, spare } = administrators()

const name = 'Grace Admin'
const password = 'first administrator passphrase for the e2e run'

test.describe.configure({ mode: 'serial' })

let context: BrowserContext
let page: Page
let usedLink = ''

test.beforeAll(async ({ browser }) => {
  context = await browser.newContext()
  page = await context.newPage()
  usedLink = setupLink(own)
})

test.afterAll(async () => {
  await context.close()
})

const accountButton = (of: Page, user = name) =>
  of.getByRole('button', { name: `Account: ${user}` })

const heading = (of: Page, text: string) => of.getByRole('heading', { name: text })

async function signIn(of: Page, email: string, secret: string) {
  await of.getByLabel('Email').fill(email)
  await of.getByLabel('Password').fill(secret)
  await of.getByRole('button', { name: 'Sign in' }).click()
}

async function signOut(of: Page, user = name) {
  await accountButton(of, user).click()
  await of.getByRole('button', { name: 'Sign out' }).click()
}

test('the administrator creates their account with the setup link', async () => {
  await page.goto(usedLink)

  await expect(heading(page, 'Set up your account')).toBeVisible()
  await expect(page.getByLabel('Email')).toHaveValue(own)
  await page.getByLabel('Display name').fill(name)
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()

  await expect(heading(page, 'Nothing here yet')).toBeVisible()
  await accountButton(page).click()
  await expect(page.locator('[data-menu]')).toContainText(name)
  await expect(page.locator('[data-menu]')).toContainText(own)
  await accountButton(page).click()
})

test('signing out ends the session and leads to the sign-in page', async () => {
  const cookies = await context.cookies()

  await signOut(page)

  await expect(heading(page, 'Sign in')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Menu' })).toBeFocused()
  expect(await context.cookies()).toEqual([])
  // The session ended on the server too: its cookie, put back, signs nobody in.
  await context.addCookies(cookies)
  await page.goto('/')
  await expect(heading(page, 'Sign in')).toBeVisible()
  await context.clearCookies()
})

test('a wrong password is refused, and the right one leads to the page asked for', async () => {
  await page.goto('/?from=bookmark#top')
  await expect(heading(page, 'Sign in')).toBeVisible()

  await signIn(page, own, 'not the right passphrase')
  await expect(page.getByRole('alert')).toHaveText('The email or password is not correct.')

  await signIn(page, own, password)
  await expect(accountButton(page)).toBeVisible()
  await expect(page).toHaveURL(`${publicURL}/?from=bookmark#top`)
})

test('a signed-in user is told to sign out before a link, and can do both there', async () => {
  const open = setupLink(spare)

  await page.goto(open)

  await expect(heading(page, 'Someone is already signed in')).toBeVisible()
  await expect(page.getByRole('alert')).toContainText(own)
  await expect(page.getByLabel('Password')).toHaveCount(0)
  await signOut(page)
  await expect(heading(page, 'Sign in')).toBeVisible()

  // The link was left as it was.
  await page.goto(open)
  await expect(heading(page, 'Set up your account')).toBeVisible()
  await expect(page.getByLabel('Email')).toHaveValue(spare)
})

test('a used link cannot be used again', async () => {
  await page.goto(usedLink)

  await expect(heading(page, 'This link cannot be used')).toBeVisible()
  await expect(page.getByLabel('Password')).toHaveCount(0)
})

test('a page whose session ended in another tab says so and leads back', async () => {
  await page.goto('/sign-in')
  await signIn(page, own, password)
  await expect(accountButton(page)).toBeVisible()
  await page.goto('/?tab=first')
  await expect(accountButton(page)).toBeVisible()
  const other = await context.newPage()
  await other.goto('/')
  await signOut(other)
  await expect(heading(other, 'Sign in')).toBeVisible()
  await other.close()

  await signOut(page)

  await expect(heading(page, 'Sign in')).toBeVisible()
  await expect(page.locator('[data-toast]')).toContainText('Your session has ended. Sign in again.')
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await expectToFit(page, width, page.locator('header button:visible, main input:visible'))
    await expectNoViolations(page)
  }
  await signIn(page, own, password)
  await expect(page).toHaveURL(`${publicURL}/?tab=first`)
})

test('a page does not sign out the user who signed in after it was opened', async () => {
  const other = await context.newPage()
  await other.goto('/')
  await signOut(other)
  await signIn(other, shared, adminPassword)
  await expect(accountButton(other, 'Ada Admin')).toBeVisible()

  await signOut(page)

  // The page is loaded anew, for the account that is signed in now, and says why.
  await expect(accountButton(page, 'Ada Admin')).toBeVisible()
  await expect(page.locator('[data-toast]')).toContainText('so nothing was changed')
  await other.reload()
  await expect(accountButton(other, 'Ada Admin')).toBeVisible()
  await other.close()
})
