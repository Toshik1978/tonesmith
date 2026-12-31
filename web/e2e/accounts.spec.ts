import { readFile } from 'node:fs/promises'

import { expect, test, type BrowserContext, type Page } from '@playwright/test'

import { adminPassword } from './global-setup'
import { expectNoViolations, expectToFit, readZip } from './helpers'
import { administrators, environment, joined, setupLink } from './signUp'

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

const heading = (of: Page, text: string) => of.getByRole('heading', { name: text, exact: true })

async function signIn(of: Page, email: string, secret: string) {
  await of.getByLabel('Email').fill(email)
  await of.getByLabel('Password').fill(secret)
  await of.getByRole('button', { name: 'Sign in', exact: true }).click()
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

    await expect(heading(page, 'Songs')).toBeVisible()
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
    // The mark of a known browser stays; it signs nobody in.
    expect((await context.cookies()).map(({ name }) => name)).toEqual(['tonesmith_browser'])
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
    await expect(page.locator('[data-toast]')).toContainText('so what you asked for was not done')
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
    await expect(heading(adminPage, 'Account')).toBeVisible()
    await adminPage.getByRole('link', { name: 'Users' }).click()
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
    await personPage.getByRole('link', { name: 'Settings' }).click()
    await expect(heading(personPage, 'Account')).toBeVisible()
    await expect(personPage).toHaveURL(`${publicURL}/settings/account`)
    await expect(personPage.getByRole('link', { name: 'Users' })).toHaveCount(0)

    for (const path of ['/settings/admin', '/settings/admin/users']) {
      await personPage.goto(path)
      await expect(personPage).toHaveURL(`${publicURL}/`)
      await expect(heading(personPage, 'Songs')).toBeVisible()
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

// A person looks after their own account in two browsers. The account is one of their own, invited through the API, so
// that nothing here ends the session the other specs start with, and the person is no last administrator, who could not
// delete their account. The steps build on each other.
test.describe('a user and their own account', () => {
  const email = 'vera@example.com'
  const userName = 'Vera User'
  const firstPassword = 'first passphrase of the second person'
  const secondPassword = 'second passphrase of the second person'

  let first: BrowserContext
  let firstPage: Page
  let second: BrowserContext
  let secondPage: Page

  test.beforeAll(async ({ browser }) => {
    first = await joined(browser, { email, name: userName, password: firstPassword })
    firstPage = await first.newPage()
    second = await browser.newContext()
    secondPage = await second.newPage()
  })

  test.afterAll(async () => {
    await first.close()
    await second.close()
  })

  const section = (of: Page, path: string) => of.goto(`/settings/${path}`)
  const sessions = (of: Page) => of.locator('[data-sessions-list] > li')
  const toast = (of: Page, text: string) => of.locator('[data-toast]').getByText(text)

  test('a change of the password signs the other browser out', async () => {
    await secondPage.goto('/sign-in')
    await signIn(secondPage, email, firstPassword)
    await expect(accountButton(secondPage, userName)).toBeVisible()
    await section(secondPage, 'account')
    await expect(heading(secondPage, 'Account')).toBeVisible()

    await section(firstPage, 'account')
    await firstPage.getByLabel('Current password').fill(firstPassword)
    await firstPage.getByLabel('New password').fill(secondPassword)
    await firstPage.getByRole('button', { name: 'Change password' }).click()
    await expect(
      toast(firstPage, 'Your password is changed. Your other sessions are signed out.'),
    ).toBeVisible()

    // The other page learns of it with its next request, and leads back after the sign-in.
    await secondPage.getByRole('link', { name: 'Sessions' }).click()
    await expect(heading(secondPage, 'Sign in')).toBeVisible()
    await expect(toast(secondPage, 'Your session has ended. Sign in again.')).toBeVisible()
    await signIn(secondPage, email, firstPassword)
    await expect(secondPage.getByRole('alert')).toHaveText('The email or password is not correct.')
    await signIn(secondPage, email, secondPassword)
    await expect(secondPage).toHaveURL(`${publicURL}/settings/sessions`)
    await expect(heading(secondPage, 'Sessions')).toBeVisible()
  })

  test('the user keeps their own list of search sites', async () => {
    await section(firstPage, 'search-sites')
    const listed = firstPage.getByRole('list', { name: 'Search sites' }).getByRole('heading')
    const press = (name: string) => firstPage.getByRole('button', { name, exact: true }).click()
    const original = ['Ultimate Guitar', 'Songsterr', 'Google']
    await expect(listed).toHaveText(original)

    // An address that would run a script is refused at its field, and what was typed stays.
    await press('Add a site')
    await firstPage.getByLabel('Name').fill('Tab Shelf')
    const address = firstPage.getByLabel('Address')
    await address.fill('javascript:alert(1)')
    await press('Add site')
    await expect(address).toHaveAttribute('aria-invalid', 'true')
    await expect(address).toBeFocused()
    await address.fill('https://tabs.example.com/find?q={query}')
    await press('Add site')
    await expect(toast(firstPage, 'Tab Shelf is added.')).toBeVisible()

    await press('Move up: Tab Shelf')
    await expect(listed).toHaveText(['Ultimate Guitar', 'Songsterr', 'Tab Shelf', 'Google'])
    await press('Remove Songsterr')
    await press('Remove site')
    await expect(listed).toHaveText(['Ultimate Guitar', 'Tab Shelf', 'Google'])
    await press('Change Tab Shelf')
    await firstPage.getByLabel('Name').fill('Tab Loft')
    await press('Save site')
    await expect(listed).toHaveText(['Ultimate Guitar', 'Tab Loft', 'Google'])

    await firstPage.reload()
    await expect(listed).toHaveText(['Ultimate Guitar', 'Tab Loft', 'Google'])

    await press('Restore the original list')
    await press('Restore list')
    await expect(listed).toHaveText(original)
  })

  test('both sessions are listed, the current one marked', async () => {
    await section(firstPage, 'sessions')
    await expect(sessions(firstPage)).toHaveCount(2)
    await expect(sessions(firstPage).filter({ hasText: 'This session' })).toHaveCount(1)
    for (const session of await sessions(firstPage).all()) {
      await expect(session).toContainText('Mozilla/5.0')
      await expect(session).toContainText('127.0.0.1')
      await expect(session.locator('time')).toHaveCount(2)
    }
  })

  test('signing out everywhere ends both sessions', async () => {
    const button = firstPage.getByRole('button', { name: 'Sign out everywhere' })
    const question = firstPage.getByRole('alertdialog', { name: 'Sign out everywhere?' })
    await button.click()
    await expect(question).toContainText('you sign in again on each device')
    await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused()
    await firstPage.keyboard.press('Enter')
    await expect(question).toBeHidden()
    await expect(button).toBeFocused()

    await button.click()
    await question.getByRole('button', { name: 'Sign out everywhere' }).click()

    await expect(heading(firstPage, 'Sign in')).toBeVisible()
    await expect(toast(firstPage, 'You are signed out everywhere.')).toBeVisible()
    expect((await first.request.get('/api/v1/me')).status()).toBe(401)
    expect((await second.request.get('/api/v1/me')).status()).toBe(401)
  })

  test('the export is a ZIP archive that the browser saves', async () => {
    await signIn(firstPage, email, secondPassword)
    await expect(accountButton(firstPage, userName)).toBeVisible()
    await section(firstPage, 'account')

    const saved = firstPage.waitForEvent('download')
    await firstPage.getByRole('button', { name: 'Download my data' }).click()
    const download = await saved

    expect(download.suggestedFilename()).toMatch(/^tonesmith-export-\d{8}\.zip$/)
    const files = readZip(await readFile(await download.path()))
    const documented = [
      'account.json',
      'identities.json',
      'library.json',
      'manifest.json',
      'passkeys.json',
      'security-events.json',
      'sessions.json',
      'settings.json',
      'songs.json',
    ]
    expect([...files.keys()].sort()).toEqual(documented)
    expect(JSON.parse(files.get('manifest.json')!)).toMatchObject({
      format: 'tonesmith-export',
      version: 1,
    })
    expect(JSON.parse(files.get('account.json')!)).toMatchObject({ email, display_name: userName })
  })

  test('after deleting the account the person cannot sign in', async () => {
    await section(firstPage, 'account')
    await firstPage.getByRole('button', { name: 'Delete account' }).click()
    const dialog = firstPage.getByRole('dialog', { name: 'Delete your account' })
    await dialog.getByLabel('Type DELETE to confirm').fill('DELETE')
    await dialog.getByLabel('Your password').fill(firstPassword)
    await dialog.getByRole('button', { name: 'Delete my account' }).click()
    await expect(dialog.getByText('The password is not correct.')).toBeVisible()

    await dialog.getByLabel('Your password').fill(secondPassword)
    await dialog.getByRole('button', { name: 'Delete my account' }).click()

    await expect(heading(firstPage, 'Sign in')).toBeVisible()
    await expect(
      toast(firstPage, 'Your account and its data are deleted. You are signed out.'),
    ).toBeVisible()
    await signIn(firstPage, email, secondPassword)
    await expect(firstPage.getByRole('alert')).toHaveText('The email or password is not correct.')
  })
})
