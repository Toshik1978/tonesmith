import { describe, expect, it, vi } from 'vitest'

import { createApiClient } from './client'

// fetchStub answers every request with the given response and records the Request it was called with.
function fetchStub(response: Response) {
  return vi.fn<(request: Request) => Promise<Response>>().mockResolvedValue(response)
}

const origin = 'http://app.example.com'

describe('api client', () => {
  it('requests a path of the contract and types the JSON response body', async () => {
    const fetch = fetchStub(Response.json({ version: 'v1.2.3', commit: 'abc', built_at: 'now' }))
    const client = createApiClient({ fetch, baseUrl: origin })

    const { data, error } = await client.GET('/api/v1/version')

    expect(error).toBeUndefined()
    expect(data?.version).toBe('v1.2.3')
    const request = fetch.mock.calls[0]![0]
    expect(request.method).toBe('GET')
    expect(request.url).toBe(`${origin}/api/v1/version`)
  })

  it('sends the session cookie to the same origin only', async () => {
    const fetch = fetchStub(new Response(null, { status: 204 }))
    const client = createApiClient({ fetch, baseUrl: origin })

    await client.GET('/api/v1/version')

    expect(fetch.mock.calls[0]![0].credentials).toBe('same-origin')
  })

  it('returns problem details as the error', async () => {
    const problem = { type: 'about:blank', title: 'Not found', status: 404, code: 'not_found' }
    const fetch = fetchStub(
      Response.json(problem, {
        status: 404,
        headers: { 'content-type': 'application/problem+json' },
      }),
    )
    const client = createApiClient({ fetch, baseUrl: origin })

    const { data, error } = await client.GET('/api/v1/version')

    expect(data).toBeUndefined()
    expect(error).toMatchObject({ status: 404, code: 'not_found' })
  })
})
