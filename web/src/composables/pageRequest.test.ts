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
    const error = { code: 'email_taken', detail: 'The account exists.' } as never

    expect(reasonOf({ response: refused, error })).toBe('The account exists.')
    expect(reasonOf({ response: failed, error })).toBe(
      'Something went wrong on the server. Try again.',
    )
  })

  it.each([
    ['throttled', 429, '1', 'Too many failed sign-ins. Try again in 1 second.'],
    ['throttled', 429, '59', 'Too many failed sign-ins. Try again in 59 seconds.'],
    ['throttled', 429, '61', 'Too many failed sign-ins. Try again in 2 minutes.'],
    ['throttled', 429, null, 'Too many failed sign-ins. Try again later.'],
    ['busy', 503, '10', 'The service is busy right now. Try again in 10 seconds.'],
    ['busy', 503, 'soon', 'The service is busy right now. Try again later.'],
  ])('says when to try again after %s %i with Retry-After %s', (code, status, wait, said) => {
    const headers = wait === null ? undefined : { 'retry-after': wait }
    const response = new Response(null, { status, headers })

    expect(reasonOf({ response, error: { code, detail: 'Later.' } as never })).toBe(said)
  })

  it('names what was refused too often when the page says so', () => {
    const response = new Response(null, { status: 429, headers: { 'retry-after': '30' } })
    const error = { code: 'throttled' } as never

    expect(reasonOf({ response, error }, 'wrong passwords')).toBe(
      'Too many wrong passwords. Try again in 30 seconds.',
    )
  })
})
