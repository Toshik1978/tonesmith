import { describe, expect, it, vi } from 'vitest'

import { createSession } from '../composables/useSession'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import {
  expectedUser,
  expectedUserHeader,
  otherUserNote,
  otherUserSignedIn,
  takeOtherUserNote,
} from './expectedUser'

const ada = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10'

// clientFor returns a client that names expected in what it changes, with what it sent and what it did about another
// account that is signed in.
function clientFor(expected: string | undefined) {
  const answers: Record<string, () => Response> = {
    'GET /api/v1/me': () => meResponse(),
    'POST /api/v1/links/complete': () => new Response(null, { status: 204 }),
    'POST /api/v1/auth/sign-out': () => new Response(null, { status: 204 }),
    'POST /api/v1/me/export': () => new Response('zip'),
  }
  const { client, fetch } = stubApi(
    Object.fromEntries(Object.keys(answers).map((key) => [key, () => answers[key]!()])),
  )
  const signedInElsewhere = vi.fn()
  client.use(expectedUser(() => expected, signedInElsewhere))
  const sent = (index = 0) => fetch.mock.calls[index]![0]

  return { client, answers, sent, signedInElsewhere }
}

describe('the expected user', () => {
  it('is named in every request that changes something', async () => {
    const { client, sent } = clientFor(ada)

    await client.POST('/api/v1/links/complete', {
      body: { token: 'made-up-token', password: 'a made-up passphrase' },
    })
    await client.POST('/api/v1/auth/sign-out')

    for (const index of [0, 1]) {
      expect(sent(index).headers.get(expectedUserHeader)).toBe(ada)
    }
  })

  it('is not named in a request that only reads', async () => {
    const { client, sent } = clientFor(ada)

    await client.GET('/api/v1/me')

    expect(sent().headers.has(expectedUserHeader)).toBe(false)
  })

  it("is named in the download of the user's data, which is kept as that user's own", async () => {
    const { client, sent } = clientFor(ada)

    await client.POST('/api/v1/me/export', { parseAs: 'blob' })

    expect(sent().headers.get(expectedUserHeader)).toBe(ada)
  })

  it('is not named while nobody is signed in on the page', async () => {
    const { client, sent } = clientFor(undefined)

    await client.POST('/api/v1/auth/sign-out')

    expect(sent().headers.has(expectedUserHeader)).toBe(false)
  })

  it('has the page told and reloaded when the server says that another account is signed in', async () => {
    const { client, answers, signedInElsewhere } = clientFor(ada)
    answers['POST /api/v1/auth/sign-out'] = () => problem(409, 'other_user_signed_in', 'Another.')

    const { error } = await client.POST('/api/v1/auth/sign-out')

    expect(signedInElsewhere).toHaveBeenCalledTimes(1)
    // The page that made the request still reads the answer.
    expect(error?.code).toBe('other_user_signed_in')
  })

  it('leaves every other answer to the page', async () => {
    const { client, answers, signedInElsewhere } = clientFor(ada)
    answers['POST /api/v1/auth/sign-out'] = () => problem(409, 'signed_in')

    await client.POST('/api/v1/auth/sign-out')
    answers['POST /api/v1/auth/sign-out'] = () => new Response('not json', { status: 409 })
    await client.POST('/api/v1/auth/sign-out', { parseAs: 'text' })

    expect(signedInElsewhere).not.toHaveBeenCalled()
  })

  it('is the user the session of the page holds', async () => {
    const { client, fetch } = stubApi({
      'GET /api/v1/me': () => meResponse({ id: ada }),
      'POST /api/v1/auth/sign-out': () => new Response(null, { status: 204 }),
    })
    const session = createSession(client)
    await session.ensureLoaded()

    await session.signOut()

    expect(fetch.mock.calls[1]![0].headers.get(expectedUserHeader)).toBe(ada)
  })
})

describe('another account that is signed in', () => {
  it('is told after the reload, once', () => {
    const reload = vi.fn()

    otherUserSignedIn(reload)

    expect(reload).toHaveBeenCalledTimes(1)
    expect(takeOtherUserNote()).toBe(otherUserNote)
    expect(takeOtherUserNote()).toBeNull()
  })
})
