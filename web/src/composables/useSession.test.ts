import { describe, expect, it } from 'vitest'

import { meResponse, problem, stubApi } from '../testing/apiStub'
import { createSession, type Me } from './useSession'

describe('session', () => {
  it('starts without a user and loads the signed-in user once, however many callers ask', async () => {
    const { client, fetch } = stubApi({ 'GET /api/v1/me': () => meResponse() })
    const session = createSession(client)
    expect(session.user.value).toBeNull()

    await Promise.all([session.ensureLoaded(), session.ensureLoaded()])
    await session.ensureLoaded()

    expect(fetch).toHaveBeenCalledTimes(1)
    expect(session.user.value?.display_name).toBe('Ada Admin')
    expect(session.isSignedIn.value).toBe(true)
  })

  it('is signed out when the server answers unauthenticated', async () => {
    const { client } = stubApi({ 'GET /api/v1/me': () => problem(401, 'unauthenticated') })
    const session = createSession(client)

    await session.ensureLoaded()

    expect(session.user.value).toBeNull()
    expect(session.isSignedIn.value).toBe(false)
  })

  it('is signed out when the server cannot be reached', async () => {
    const { client } = stubApi({
      'GET /api/v1/me': () => {
        throw new TypeError('network down')
      },
    })
    const session = createSession(client)

    await session.ensureLoaded()

    expect(session.isSignedIn.value).toBe(false)
  })

  it('loads the user again on refresh, for example after signing in', async () => {
    let signedIn = false
    const { client, fetch } = stubApi({
      'GET /api/v1/me': () => (signedIn ? meResponse() : problem(401, 'unauthenticated')),
    })
    const session = createSession(client)
    await session.ensureLoaded()
    expect(session.isSignedIn.value).toBe(false)

    signedIn = true
    await session.refresh()

    expect(fetch).toHaveBeenCalledTimes(2)
    expect(session.isSignedIn.value).toBe(true)
  })

  it('signs out through the API and forgets the user', async () => {
    const { client, fetch } = stubApi({
      'GET /api/v1/me': () => meResponse(),
      'POST /api/v1/auth/sign-out': () => new Response(null, { status: 204 }),
    })
    const session = createSession(client)
    await session.ensureLoaded()

    await expect(session.signOut()).resolves.toBe(true)

    expect(fetch.mock.calls[1]![0].method).toBe('POST')
    expect(session.user.value).toBeNull()
    await session.ensureLoaded()
    expect(fetch).toHaveBeenCalledTimes(2) // signing out is known, so the user is not asked for again
  })

  it('keeps the user when the refusal has no body, as of a proxy in front of the service', async () => {
    const { client } = stubApi({
      'GET /api/v1/me': () => meResponse(),
      'POST /api/v1/auth/sign-out': () =>
        new Response(null, { status: 502, headers: { 'content-length': '0' } }),
    })
    const session = createSession(client)
    await session.ensureLoaded()

    await expect(session.signOut()).rejects.toThrow('502')
    expect(session.isSignedIn.value).toBe(true)
  })

  it('says that the session had already ended, and leaves the user for the page to bring up to date', async () => {
    const { client } = stubApi({
      'GET /api/v1/me': () => meResponse(),
      'POST /api/v1/auth/sign-out': () => problem(401, 'unauthenticated'),
    })
    const session = createSession(client)
    await session.ensureLoaded()

    await expect(session.signOut()).resolves.toBe(false)

    expect(session.isSignedIn.value).toBe(true)
  })

  it('stays signed in and tells the caller when signing out fails', async () => {
    const { client } = stubApi({
      'GET /api/v1/me': () => meResponse(),
      'POST /api/v1/auth/sign-out': () => problem(500, 'internal_error'),
    })
    const session = createSession(client)
    await session.ensureLoaded()

    await expect(session.signOut()).rejects.toThrow()

    expect(session.isSignedIn.value).toBe(true)
  })

  it('takes a change of the user as answered, and none for a user it does not hold', async () => {
    const { client, fetch } = stubApi({
      'GET /api/v1/me': () => meResponse(),
      'POST /api/v1/auth/sign-out': () => new Response(null, { status: 204 }),
    })
    const session = createSession(client)
    await session.ensureLoaded()
    const me = (await meResponse({ display_name: 'Ada Lovelace' }).json()) as Me

    session.update({ ...me, id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa' })
    expect(session.user.value?.display_name).toBe('Ada Admin')

    session.update(me)
    expect(session.user.value?.display_name).toBe('Ada Lovelace')
    expect(fetch).toHaveBeenCalledTimes(1)

    // An answer that arrives after the sign-out does not sign the user in again.
    await session.signOut()
    session.update(me)
    expect(session.user.value).toBeNull()
  })
})

describe('session behind a login in front of the service', () => {
  it('keeps the user on the page when the access ends, and opens again with the next answer', async () => {
    let ended = false
    const { client } = stubApi({
      'GET /api/v1/me': () =>
        ended ? new Response('', { status: 401 }) : meResponse({ external_auth: true }),
    })
    const session = createSession(client)
    await session.ensureLoaded()
    expect(session.isExternal.value).toBe(true)
    expect(session.access.value).toBe('open')

    ended = true
    await session.refresh()

    expect(session.access.value).toBe('ended')
    expect(session.isSignedIn.value).toBe(true)

    ended = false
    await session.refresh()

    expect(session.access.value).toBe('open')
  })

  it('stays deleted, whatever a request that was still running answers', async () => {
    const { client } = stubApi({ 'GET /api/v1/me': () => meResponse({ external_auth: true }) })
    const session = createSession(client)
    await session.ensureLoaded()

    session.markDeleted()
    await client.GET('/api/v1/me')

    expect(session.access.value).toBe('deleted')
    expect(session.isSignedIn.value).toBe(false)
  })
})
