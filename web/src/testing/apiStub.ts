import { vi } from 'vitest'

import { createApiClient } from '../api/client'

export const origin = 'http://app.example.com'

type Responder = (request: Request) => Response | Promise<Response>

// stubApi returns the real typed API client wired to a fake fetch that answers the requests named in routes, keyed
// "METHOD /path", and fails the test on any other request. fetch records the Requests it received.
export function stubApi(routes: Record<string, Responder>) {
  const fetch = vi.fn<(request: Request) => Promise<Response>>(async (request) => {
    const key = `${request.method} ${new URL(request.url).pathname}`
    const respond = routes[key]
    if (!respond) {
      throw new Error(`unexpected request: ${key}`)
    }

    return respond(request)
  })

  return { client: createApiClient({ fetch, baseUrl: origin }), fetch }
}

// problem answers with an RFC 9457 problem of the API, the way the server reports every error.
export function problem(status: number, code: string, detail?: string): Response {
  return Response.json(
    {
      type: 'about:blank',
      title: 'Problem',
      status,
      code,
      detail,
      correlation_id: 'test-correlation',
    },
    { status, headers: { 'content-type': 'application/problem+json' } },
  )
}

// problemWithFields answers with the problem the request validation reports for fields that are malformed: status 400
// by default, the code invalid_request and the message of each field named.
export function problemWithFields(
  errors: { field: string; message: string }[],
  status = 400,
  code = 'invalid_request',
): Response {
  return Response.json(
    {
      type: 'about:blank',
      title: 'Problem',
      status,
      code,
      correlation_id: 'test-correlation',
      errors,
    },
    { status, headers: { 'content-type': 'application/problem+json' } },
  )
}

// versionResponse answers GET /api/v1/version with the build information of the service.
export function versionResponse(): Response {
  return Response.json({
    version: '1.2.3',
    commit: '0123456789abcdef0123456789abcdef01234567',
    built_at: '2026-12-01T00:00:00Z',
  })
}
