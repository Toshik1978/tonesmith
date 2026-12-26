import { describe, expect, it } from 'vitest'

import { stubApi, versionResponse } from '../testing/apiStub'
import { ask, reasonOf } from './pageRequest'

describe('a request of a page', () => {
  it('is sent once and gives the answer', async () => {
    const { client, fetch } = stubApi({ 'GET /api/v1/version': versionResponse })

    const answer = await ask(() => client.GET('/api/v1/version'))

    expect(answer.data).toMatchObject({ version: '1.2.3' })
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('that gets no answer says so', async () => {
    const answer = await ask(() => Promise.reject(new TypeError('network down')))

    expect(answer).toEqual({})
    expect(reasonOf(answer)).toBe('The server did not answer. Try again.')
  })

  it('tells the detail of a refusal, and nothing of a failure of the server', () => {
    const refused = new Response(null, { status: 409 })
    const failed = new Response(null, { status: 502 })
    const error = { code: 'busy', detail: 'Try again in a moment.' } as never

    expect(reasonOf({ response: refused, error })).toBe('Try again in a moment.')
    expect(reasonOf({ response: failed, error })).toBe(
      'Something went wrong on the server. Try again.',
    )
  })
})
