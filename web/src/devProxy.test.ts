// @vitest-environment node
import { createServer as createHttpServer, request, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { createServer, resolveConfig, type ViteDevServer } from 'vite'

// The development server proxies the paths the Go service owns, so the browser talks to one origin and the
// service sees the origin it was configured with (PUBLIC_URL). This starts a real Vite dev server on web/vite.config.ts
// in front of a stand-in service and checks which requests reach the service.
describe('the Vite dev server', () => {
  let service: Server
  let vite: ViteDevServer
  let base: string
  const seen: { path: string; origin: string | undefined }[] = []

  beforeAll(async () => {
    service = createHttpServer((req, res) => {
      seen.push({ path: req.url ?? '', origin: req.headers.origin })
      res.setHeader('content-type', 'text/plain')
      res.end('from the service')
    })
    await new Promise<void>((resolve) => service.listen(0, '127.0.0.1', resolve))
    process.env.TONESMITH_DEV_SERVER_URL = `http://127.0.0.1:${(service.address() as AddressInfo).port}`

    vite = await createServer({
      configFile: 'vite.config.ts',
      server: { port: 0, host: '127.0.0.1' },
      logLevel: 'silent',
    })
    await vite.listen()
    base = `http://127.0.0.1:${(vite.httpServer!.address() as AddressInfo).port}`
  })

  afterAll(async () => {
    delete process.env.TONESMITH_DEV_SERVER_URL
    await vite?.close()
    await new Promise((resolve) => service?.close(resolve))
  })

  it.each(['/api/v1/version', '/healthz/ready'])('proxies %s to the service', async (path) => {
    const response = await fetch(base + path)

    expect(await response.text()).toBe('from the service')
    expect(seen.at(-1)?.path).toBe(path)
  })

  it('passes the browser origin on, so that the service checks the origin the developer opened', async () => {
    // fetch refuses to set the Origin header, as a browser script would.
    await new Promise<void>((resolve, reject) => {
      const outgoing = request(
        base + '/api/v1/sessions',
        { method: 'POST', headers: { origin: 'http://localhost:5183' } },
        (res) => {
          res.resume()
          res.on('end', resolve)
        },
      )
      outgoing.on('error', reject)
      outgoing.end()
    })

    expect(seen.at(-1)?.origin).toBe('http://localhost:5183')
  })

  it('serves the web app itself for every other path', async () => {
    const before = seen.length

    const response = await fetch(base + '/', { headers: { accept: 'text/html' } })

    expect(await response.text()).toContain('<div id="app"></div>')
    expect(seen).toHaveLength(before)
  })
})

describe('the Vite dev server without the variables of `task dev`', () => {
  it('listens on the development port and proxies to the development service', async () => {
    const { server } = await resolveConfig(
      { configFile: 'vite.config.ts', logLevel: 'silent' },
      'serve',
    )

    expect(server.port).toBe(5183)
    expect(server.proxy?.['/api']).toMatchObject({ target: 'http://127.0.0.1:8180' })
  })
})
