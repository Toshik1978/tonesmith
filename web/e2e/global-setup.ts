import { request } from '@playwright/test'

import { administrators, environment, setupLink } from './signUp'

// The account of the administrator that the run sets up, for the specs of pages that need a signed-in user.
export const adminPassword = 'admin passphrase for the e2e run'

// globalSetup makes that account with a setup link, and completes the link through the API. The session it gets is kept
// in the file TONESMITH_E2E_SESSION, which a spec starts its browser with.
export default async function globalSetup() {
  const link = setupLink(administrators().shared)

  const api = await request.newContext({ baseURL: environment('TONESMITH_PUBLIC_URL') })
  const completed = await api.post('/api/v1/links/complete', {
    data: {
      token: new URL(link).hash.slice(1),
      display_name: 'Ada Admin',
      password: adminPassword,
    },
  })
  if (!completed.ok()) {
    throw new Error(`the setup link was not completed: status ${completed.status()}`)
  }
  await api.storageState({ path: environment('TONESMITH_E2E_SESSION') })
  await api.dispose()
}
