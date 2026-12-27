import { describe, expect, it, vi } from 'vitest'

import { problem, stubApi } from '../testing/apiStub'
import { reportAccess } from './access'

// answered sends one request that is answered with response, and returns what was reported of it.
async function answered(response: Response) {
  const reported = vi.fn()
  const { client } = stubApi({ 'GET /api/v1/me': () => response })
  client.use(reportAccess(reported))
  await client.GET('/api/v1/me')

  return reported.mock.calls
}

describe('access', () => {
  it('marks every request as one of a script, which Cloudflare Access then answers with 401', async () => {
    const { client, fetch } = stubApi({ 'GET /api/v1/me': () => problem(401, 'unauthenticated') })

    await client.GET('/api/v1/me')

    expect(fetch.mock.calls[0]?.[0].headers.get('X-Requested-With')).toBe('XMLHttpRequest')
  })

  it.each([
    ['Cloudflare Access itself', () => new Response('<html></html>', { status: 401 })],
    ['the service, without a valid token', () => problem(401, 'external_sign_in_required')],
    ['a service that got the login in front since', () => problem(409, 'external_sign_in')],
  ])('has ended when the refusal is of %s', async (_, response) => {
    expect(await answered(response())).toEqual([['ended']])
  })

  it('is refused to a person who may not use the instance', async () => {
    expect(await answered(problem(403, 'no_access'))).toEqual([['refused']])
  })

  it('is open again as soon as a request succeeds', async () => {
    expect(await answered(Response.json({}))).toEqual([['open']])
  })

  it.each([
    [401, 'unauthenticated'],
    [403, 'forbidden'],
    [409, 'other_user_signed_in'],
    [503, 'external_sign_in_unavailable'],
  ])('says nothing for %i %s', async (status, code) => {
    expect(await answered(problem(status, code))).toEqual([])
  })
})
