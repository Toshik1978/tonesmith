import { expect, test, type BrowserContext, type Page } from '@playwright/test'

import { adminPassword } from './global-setup'
import { expectNoViolations, expectToFit } from './helpers'
import { administrators, environment, setupLink } from './signUp'

// The accounts against the running service. First the way of the first administrator: they set up their account with the
// link of the command line, sign out and sign in again. Then what an administrator does to other people, from the invite
// to the deletion. The steps of each part build on each other and share a browser.

const publicURL = environment('TONESMITH_PUBLIC_URL')
const { shared, own, spare } = administrators()

const name = 'Grace Admin'
const password = 'first administrator passphrase for the e2e run'

test.describe.configure({ mode: 'serial' })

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

test.describe('the first administrator', () => {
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
    await expect(page.locator('[data-toast]')).toContainText(
      'Your session has ended. Sign in again.',
    )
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
})

// The administrator whose account global-setup.ts made invites a person and then does to their account everything the
// Users page offers. The session of the administrator is the one the other specs start with, so nothing here ends it.
test.describe('an administrator and another account', () => {
  const email = 'uma@example.com'
  const userName = 'Uma User'
  const firstPassword = 'first passphrase of the invited person'
  const secondPassword = 'second passphrase of the invited person'
  const refusal = 'The email or password is not correct.'

  let admin: BrowserContext
  let adminPage: Page
  let person: BrowserContext
  let personPage: Page
  let usedResetLink = ''

  test.beforeAll(async ({ browser }) => {
    admin = await browser.newContext({
      storageState: environment('TONESMITH_E2E_SESSION'),
      permissions: ['clipboard-read', 'clipboard-write'],
    })
    adminPage = await admin.newPage()
    person = await browser.newContext()
    personPage = await person.newPage()
  })

  test.afterAll(async () => {
    await admin.close()
    await person.close()
  })

  const question = () => adminPage.getByRole('alertdialog')
  const details = () => adminPage.getByRole('dialog', { name: userName })
  const listed = (heading: string) => adminPage.getByRole('region', { name: heading })

  async function manage() {
    await adminPage.getByRole('button', { name: `Manage ${userName} (${email})` }).click()
    await expect(details()).toBeVisible()
  }

  // act presses a button of the dialog of the account and answers the question it asks.
  async function act(action: string, answer: string) {
    await details().getByRole('button', { name: action, exact: true }).click()
    await question().getByRole('button', { name: answer, exact: true }).click()
    await expect(question()).toBeHidden()
  }

  // personIsSignedOut expects the next request of the person's browser to be refused.
  async function personIsSignedOut() {
    expect((await personPage.request.get('/api/v1/me')).status()).toBe(401)
    await personPage.goto('/')
    await expect(heading(personPage, 'Sign in')).toBeVisible()
  }

  async function personSignsIn(secret: string) {
    await personPage.goto('/sign-in')
    await signIn(personPage, email, secret)
    await expect(accountButton(personPage, userName)).toBeVisible()
  }

  async function invite(address: string): Promise<string> {
    await adminPage.getByLabel('Email').fill(address)
    await adminPage.getByRole('button', { name: 'Create invite' }).click()
    // Anchored, so that it is the sentence above the link and not the toast that announces it.
    await expect(adminPage.getByText(new RegExp(`^\\s*Invite for ${address}`))).toBeVisible()

    return adminPage.getByLabel('Invite link').inputValue()
  }

  test('invites a person, who joins with the link', async () => {
    await adminPage.goto('/')
    await accountButton(adminPage, 'Ada Admin').click()
    await adminPage.getByRole('link', { name: 'Settings' }).click()
    await expect(heading(adminPage, 'Users')).toBeVisible()
    await expect(adminPage).toHaveURL(`${publicURL}/settings/admin/users`)

    const link = await invite(email)
    await expect(adminPage.getByText(`The invite for ${email} is created.`).last()).toBeVisible()
    await expect(adminPage.getByRole('button', { name: 'Create invite' })).toBeFocused()

    await adminPage.getByRole('button', { name: 'Copy link' }).click()
    await expect(adminPage.getByText('Copied.')).toBeVisible()
    expect(await adminPage.evaluate(() => navigator.clipboard.readText())).toBe(link)
    // The link is shown once: after a reload it is gone, and the invite stays pending.
    await adminPage.reload()
    await expect(listed('Pending invites')).toContainText(email)
    await expect(adminPage.getByLabel('Invite link')).toHaveCount(0)

    await personPage.goto(link)
    await personPage.getByLabel('Display name').fill(userName)
    await personPage.getByLabel('Password').fill(firstPassword)
    await personPage.getByRole('button', { name: 'Create account' }).click()
    await expect(accountButton(personPage, userName)).toBeVisible()

    await adminPage.reload()
    await expect(listed('Accounts')).toContainText(email)
    await expect(listed('Pending invites')).toContainText('No pending invites.')
  })

  test('the person, who is no administrator, is refused the administration', async () => {
    await accountButton(personPage, userName).click()
    await expect(personPage.locator('[data-menu]')).toContainText(email)
    await expect(personPage.getByRole('link', { name: 'Settings' })).toHaveCount(0)

    for (const path of ['/settings', '/settings/admin', '/settings/admin/users']) {
      await personPage.goto(path)
      await expect(personPage).toHaveURL(`${publicURL}/`)
      await expect(heading(personPage, 'Nothing here yet')).toBeVisible()
    }
    expect((await personPage.request.get('/api/v1/admin/users')).status()).toBe(403)
  })

  test('revokes an invite, whose link then works no more', async ({ browser }) => {
    const link = await invite('revoked@example.com')

    await adminPage.getByRole('button', { name: 'Revoke invite' }).click()
    await question().getByRole('button', { name: 'Revoke invite' }).click()
    await expect(listed('Pending invites')).toContainText('No pending invites.')
    await expect(adminPage.getByLabel('Invite link')).toHaveCount(0)

    const visitor = await browser.newContext()
    const page = await visitor.newPage()
    await page.goto(link)
    await expect(heading(page, 'This link cannot be used')).toBeVisible()
    await visitor.close()
  })

  test('issues a reset link, revokes it, and resets the password with another', async ({
    browser,
  }) => {
    await manage()
    const revoke = details().getByRole('button', { name: 'Revoke reset link' })
    await expect(revoke).toHaveCount(0)
    await details().getByRole('button', { name: 'Issue reset link' }).click()
    const revoked = await details().getByLabel('Reset link').inputValue()
    await expect(details()).toContainText('Open reset link')
    await act('Revoke reset link', 'Revoke link')
    await expect(revoke).toHaveCount(0)
    await expect(details().getByLabel('Reset link')).toHaveCount(0)

    await details().getByRole('button', { name: 'Issue reset link' }).click()
    usedResetLink = await details().getByLabel('Reset link').inputValue()
    // Closing the dialog forgets the link; that one is open stays known.
    await details().getByRole('button', { name: 'Close' }).click()
    await manage()
    await expect(details().getByLabel('Reset link')).toHaveCount(0)
    await expect(revoke).toBeVisible()
    await details().getByRole('button', { name: 'Close' }).click()

    const visitor = await browser.newContext()
    const page = await visitor.newPage()
    await page.goto(revoked)
    await expect(heading(page, 'This link cannot be used')).toBeVisible()
    await page.goto(usedResetLink)
    await expect(heading(page, 'Choose a new password')).toBeVisible()
    await page.getByLabel(/^New password/).fill(secondPassword)
    await page.getByRole('button', { name: 'Set password' }).click()
    await expect(accountButton(page, userName)).toBeVisible()
    await visitor.close()

    // The reset ended the earlier session, and the old password is gone.
    await personIsSignedOut()
    await signIn(personPage, email, firstPassword)
    await expect(personPage.getByRole('alert')).toHaveText(refusal)
    await personSignsIn(secondPassword)
  })

  test('ends the sessions of the account', async () => {
    await manage()
    await act('End sessions', 'End sessions')
    await expect(adminPage.getByText(`The sessions of ${userName} are ended.`).last()).toBeVisible()
    await details().getByRole('button', { name: 'Close' }).click()

    await personIsSignedOut()
    await personSignsIn(secondPassword)
  })

  test('disables the account and enables it again', async () => {
    await manage()
    await act('Disable', 'Disable')
    await expect(details().getByRole('button', { name: 'Enable' })).toBeFocused()

    await personIsSignedOut()
    await signIn(personPage, email, secondPassword)
    await expect(personPage.getByRole('alert')).toHaveText(refusal)

    await details().getByRole('button', { name: 'Enable' }).click()
    await expect(details().getByRole('button', { name: 'Disable' })).toBeVisible()
    await details().getByRole('button', { name: 'Close' }).click()
    await personSignsIn(secondPassword)
  })

  test('deletes the account', async () => {
    await manage()
    await act('Delete account', 'Delete account')

    await expect(details()).toBeHidden()
    await expect(listed('Accounts')).not.toContainText(email)
    await expect(heading(adminPage, 'Accounts')).toBeFocused()
    await personIsSignedOut()
    await signIn(personPage, email, secondPassword)
    await expect(personPage.getByRole('alert')).toHaveText(refusal)
  })
})
