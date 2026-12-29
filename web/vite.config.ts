/// <reference types="vitest/config" />
import tailwindcss from '@tailwindcss/vite'
import vue from '@vitejs/plugin-vue'
import { writeFileSync } from 'node:fs'
import { defineConfig, type Plugin } from 'vite'

// Vite empties dist before a build. The Go embed directive needs web/dist/.gitkeep to compile on a checkout
// without a built web app, so it is written again after every build.
const keepEmbedPlaceholder = (): Plugin => ({
  name: 'keep-embed-placeholder',
  apply: 'build',
  closeBundle() {
    writeFileSync('dist/.gitkeep', '')
  },
})

// `task dev` runs the Go service next to the Vite dev server and passes the service's address on in
// TONESMITH_DEV_SERVER_URL. The service owns these path prefixes (the API, the browser's steps of a sign-in at an
// identity provider and the health probes); the browser reaches them through the Vite origin, so there is one origin and
// the service's PUBLIC_URL is the address the developer opens.
const serviceUrl = process.env.TONESMITH_DEV_SERVER_URL ?? 'http://127.0.0.1:8180'
const proxiedPaths = ['/api', '/auth/', '/healthz']

// The service answers only requests for the host of its PUBLIC_URL. The proxy passes on the host the browser asked
// for, which in `task dev` is the Vite origin and so that host; Vite's shorthand, a bare address, would send the
// service's address instead (changeOrigin). The end-to-end harness (web/e2e/playwright.config.ts) serves on an origin
// of its own and names the service's host in TONESMITH_DEV_PROXY_HOST, which the proxy then sends.
const proxyHost = process.env.TONESMITH_DEV_PROXY_HOST
const proxyOptions = {
  target: serviceUrl,
  ...(proxyHost ? { headers: { host: proxyHost } } : {}),
}

export default defineConfig({
  plugins: [vue(), tailwindcss(), keepEmbedPlaceholder()],
  server: {
    // `task dev` passes its own port (DEV_WEB_PORT); this one is for `npm run dev` without the Taskfile.
    port: 5183,
    proxy: Object.fromEntries(proxiedPaths.map((path) => [path, proxyOptions])),
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // The licences of the bundled packages, in dist/.vite/license.md, which the image carries (Dockerfile).
    license: true,
    // The content security policy says font-src 'self', so a font is never inlined as a data: address, however small its
    // file. Every other file keeps the default of Vite.
    assetsInlineLimit: (filePath) => (/\.(woff2?|ttf|otf|eot)$/.test(filePath) ? false : undefined),
    // The application is one bundle that is embedded in the service, so there is no gain in splitting it by page and
    // Vite's default limit of 500 kB would only warn as the pages grow.
    chunkSizeWarningLimit: 1000,
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
    coverage: {
      provider: 'v8',
      // lcov is the report SonarQube imports (task sonar).
      reporter: ['text-summary', 'json-summary', 'lcovonly'],
      include: ['src/**/*.{ts,vue}'],
      exclude: ['src/**/*.test.ts', 'src/**/*.d.ts', 'src/testing/**'],
    },
  },
})
