import { computed, inject, readonly, ref, type InjectionKey } from 'vue'

import { reportAccess, type Access } from '../api/access'
import { api, type ApiClient } from '../api/client'
import { expectedUser, otherUserSignedIn } from '../api/expectedUser'
import type { components } from '../api/schema'
import { ask } from './pageRequest'

export type Me = components['schemas']['Me']

// CanSignInAgain is whether the user could sign in again after signing out now; "unknown" when the server did not say,
// and "ended" when it knows no session any more.
export type CanSignInAgain = 'yes' | 'no' | 'unknown' | 'ended'

// createSession returns the state of the signed-in user, backed by the API. The session itself is an HttpOnly
// cookie that scripts cannot see, so the only way to know who is signed in is to ask the server (GET /api/v1/me).
// Every request of client that changes something, and the download of the user's data, names the user the page holds,
// and otherUser runs when the server answers that another one is signed in now (expectedUser.ts).
export function createSession(client: ApiClient, otherUser = () => otherUserSignedIn()) {
  const user = ref<Me | null>(null)
  // One session per client: each call adds the middleware to client once more.
  client.use(expectedUser(() => user.value?.id, otherUser))
  // access is whether a login in front of the service still lets the page through, or that the account is deleted,
  // which no later answer takes back.
  const access = ref<Access | 'deleted'>('open')
  client.use(
    reportAccess((reported) => {
      if (access.value !== 'deleted') {
        access.value = reported
      }
    }),
  )
  // isExternal is whether a login in front of the service replaces the built-in one.
  const isExternal = computed(() => user.value?.external_auth === true)
  let loading: Promise<void> | undefined
  // How many sessions this page has seen end, by signing out or as the server said. A user who is gone from memory is
  // not one of them: refresh drops them also when it cannot read the account, while the session goes on.
  const ends = ref(0)

  function markEnded() {
    ends.value++
  }

  // refresh asks the server who is signed in. Any answer but a user, an unauthenticated problem or an
  // unreachable server alike, leaves the visitor signed out: the sign-in page is where they can retry. With a login in
  // front of the service there is no such page, so the user stays, and access says what happened.
  async function refresh() {
    let answer: Me | undefined
    try {
      answer = (await client.GET('/api/v1/me')).data
    } catch {
      // The server is unreachable.
    }

    if (access.value !== 'deleted' && (answer || !isExternal.value)) {
      user.value = answer ?? null
    }
  }

  // markDeleted forgets the user, whose account is deleted, without asking the server: with a login in front of the
  // service any request would create a new account for them.
  function markDeleted() {
    access.value = 'deleted'
    user.value = null
  }

  // ensureLoaded asks once, however many callers need to know, and answers from memory after that.
  function ensureLoaded() {
    loading ??= refresh()

    return loading
  }

  // signOut ends the session on the server, and answers whether there was still one to end. When it had ended already,
  // the user is kept: the page brings that up to date (useSessionEnded.ts), which has to know whom it was loaded for.
  // Any other failure is thrown and leaves the user signed in, so the interface never claims a sign-out that did not
  // happen.
  async function signOut(): Promise<boolean> {
    // The status decides, not the problem document: a refusal without a body has none.
    const { response } = await client.POST('/api/v1/auth/sign-out')
    if (response.status === 401) {
      return false
    }
    if (!response.ok) {
      throw new Error(`signing out failed with status ${response.status}`)
    }

    user.value = null
    loading = Promise.resolve()
    markEnded()

    return true
  }

  // update takes the signed-in user as the server answered a change of them, so that every part of the page shows it at
  // once. An answer about a user the page no longer holds, as one that arrives after signing out, changes nothing.
  function update(changed: Me) {
    if (user.value?.id === changed.id) {
      user.value = changed
    }
  }

  // checkSignInAgain asks the server again whether the user could sign in after signing out now, and brings the user up
  // to date with its answer. Unlike refresh it keeps the user when the server does not answer or knows no session: the
  // page has to know whom it was loaded for (useSessionEnded.ts). An answer about another user says nothing about this
  // one.
  async function checkSignInAgain(): Promise<CanSignInAgain> {
    const id = user.value?.id
    const { data, response } = await ask(() => client.GET('/api/v1/me'))
    if (response?.status === 401) {
      return 'ended'
    }
    if (!data || id === undefined) {
      return 'unknown'
    }
    if (data.id !== id) {
      otherUser()

      return 'unknown'
    }
    update(data)

    return data.can_sign_in_again ? 'yes' : 'no'
  }

  return {
    user: readonly(user),
    isSignedIn: computed(() => user.value !== null),
    isExternal,
    access: readonly(access),
    markDeleted,
    ensureLoaded,
    refresh,
    signOut,
    update,
    checkSignInAgain,
    ends: readonly(ends),
    // For a page that was told that the session is over (useSessionEnded.ts).
    markEnded,
    // For a page that finds another user signed in where it expected its own (useSessionEnded.ts).
    otherUser,
  }
}

export type Session = ReturnType<typeof createSession>

// appSession is the session of the running application.
export const appSession = createSession(api)

export const sessionKey: InjectionKey<Session> = Symbol('session')

// useSession returns the session provided to the application, or the application's own when none is provided.
export function useSession(): Session {
  return inject(sessionKey, appSession)
}
