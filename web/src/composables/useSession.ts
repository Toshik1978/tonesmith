import { computed, inject, readonly, ref, type InjectionKey } from 'vue'

import { api, type ApiClient } from '../api/client'
import { expectedUser, otherUserSignedIn } from '../api/expectedUser'
import type { components } from '../api/schema'

export type Me = components['schemas']['Me']

// createSession returns the state of the signed-in user, backed by the API. The session itself is an HttpOnly
// cookie that scripts cannot see, so the only way to know who is signed in is to ask the server (GET /api/v1/me).
// Every request of client that changes something names the user the page holds, and otherUser runs when the server
// answers that another one is signed in now (expectedUser.ts).
export function createSession(client: ApiClient, otherUser = () => otherUserSignedIn()) {
  const user = ref<Me | null>(null)
  // One session per client: each call adds the middleware to client once more.
  client.use(expectedUser(() => user.value?.id, otherUser))
  let loading: Promise<void> | undefined

  // refresh asks the server who is signed in. Any answer but a user, an unauthenticated problem or an
  // unreachable server alike, leaves the visitor signed out: the sign-in page is where they can retry.
  async function refresh() {
    let answer: Me | undefined
    try {
      answer = (await client.GET('/api/v1/me')).data
    } catch {
      // The server is unreachable.
    }

    user.value = answer ?? null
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

    return true
  }

  return {
    user: readonly(user),
    isSignedIn: computed(() => user.value !== null),
    ensureLoaded,
    refresh,
    signOut,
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
