import { useRoute, useRouter } from 'vue-router'

import { useSession } from './useSession'
import { useToasts } from './useToasts'

// underway is the telling that runs for a session, so that every request that meets the end together with it joins it.
const underway = new WeakMap<object, Promise<void>>()

// useSessionEnded returns what a page does when the server answers a request of the signed-in user with
// unauthenticated: the session ended, as when it expired or the account was disabled. Retrying cannot help, so the
// page brings the client up to date, says so, and leads to the sign-in page, which returns to the page afterwards. A
// page that is open to all is not returned to: what it was opened with, such as the token of a link, is gone by then.
//
// By the time of the answer somebody may be signed in again, in another tab. There is nothing to say to the same user,
// and a page of another one is loaded anew, as when a change of its was refused (api/expectedUser.ts).
//
// A login in front of the service has no sign-in page here, so the page stays, and AccessNotice.vue tells the user how
// to go on.
//
// A page can ask for several things at once, and each of them meets the end. The user is told once: a request that is
// answered while the telling runs joins it, and one that is answered after it finds the user on the sign-in page.
export function useSessionEnded() {
  const route = useRoute()
  const router = useRouter()
  const session = useSession()
  const toasts = useToasts()

  return async function sessionEnded(): Promise<void> {
    if (session.isExternal.value) {
      return
    }

    const running = underway.get(session)
    if (running) {
      return running
    }
    // On the sign-in page there is nothing to say to a visitor. A user can be signed in there all the same, as while
    // the code step says how many recovery codes are left.
    if (route.name === 'sign-in' && !session.isSignedIn.value) {
      return
    }

    const query = route.meta.public ? {} : { redirect: route.fullPath }
    const userId = session.user.value?.id
    const telling = (async () => {
      await session.refresh()
      const now = session.user.value
      if (now) {
        if (userId !== undefined && now.id !== userId) {
          session.otherUser()
        }

        return
      }
      session.markEnded()
      // Who is on the sign-in page stays, with the address they would return to.
      if (route.name !== 'sign-in') {
        await router.replace({ name: 'sign-in', query })
      }
      toasts.info('Your session has ended. Sign in again.')
    })().finally(() => underway.delete(session))
    underway.set(session, telling)

    return telling
  }
}
