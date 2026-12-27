import { defineConfig, devices } from '@playwright/test'

// The end-to-end tests drive the built service in a browser. scripts/e2e.sh (`task test:e2e`) starts the service
// against a scratch database and runs them with its configuration in the environment: the service's public URL is
// the address the browser opens.
const baseURL = process.env.TONESMITH_PUBLIC_URL
if (!baseURL) {
  throw new Error('TONESMITH_PUBLIC_URL is not set: run the end-to-end tests with `task test:e2e`')
}

// Behaviour of shared components that the end-to-end tests of the feature pages do not reach is tested on a harness page
// that only the Vite development server serves. The server runs next to the service and proxies its paths to it, as in `task dev`, so the harness is the real
// application in the real browser, on an origin of its own. The service answers only the host of its public URL, so
// the proxy sends that host (TONESMITH_DEV_PROXY_HOST, web/vite.config.ts) instead of the harness's.
const harnessPort = process.env.TONESMITH_E2E_HARNESS_PORT ?? '5199'
const harnessURL = `http://127.0.0.1:${harnessPort}`

// The specs that change nothing in the service, because they open only harness pages or answer the API themselves. They
// may run next to the others. A spec belongs here only if it signs nobody in and neither changes nor counts what is in
// the database.
const independent = ['components.spec.ts', 'focus.spec.ts']

const chromium = { ...devices['Desktop Chrome'] }

export default defineConfig({
  testDir: '.',
  // Traces and failure context of failed tests (git-ignored).
  outputDir: './test-results',
  globalSetup: './global-setup.ts',
  // Two workers, one for each project below, and the tests of a file in their order: they build on earlier steps.
  fullyParallel: false,
  workers: 2,
  forbidOnly: Boolean(process.env.CI),
  reporter: 'list',
  use: {
    baseURL,
    trace: 'retain-on-failure',
  },
  webServer: {
    command: `npx vite --host 127.0.0.1 --port ${harnessPort} --strictPort`,
    cwd: '..',
    url: harnessURL,
    env: { TONESMITH_DEV_SERVER_URL: baseURL, TONESMITH_DEV_PROXY_HOST: new URL(baseURL).host },
    reuseExistingServer: false,
  },
  // The specs of the first project share one service and one database, so they run one after the other. A new spec is in
  // this project by itself.
  projects: [
    { name: 'service', testIgnore: independent, workers: 1, use: chromium },
    { name: 'independent', testMatch: independent, workers: 1, use: chromium },
  ],
})
