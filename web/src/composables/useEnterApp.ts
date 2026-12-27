import { ref } from 'vue'
import { useRouter } from 'vue-router'

import { useRetryLoad } from './useRetryLoad'
import { useSession } from './useSession'

// useEnterApp takes a page that has just signed the user in on to the application, to the path that destination
// gives. The application needs to know who is signed in first. When that cannot be read the user stays, failed says so,
// and retry tries again: going on would only lead back to the sign-in page, as if signing in had not worked.
//
// holds is asked once it is known who signed in; while it answers true the page has something to show first and stays.
export function useEnterApp(
  destination: () => string,
  heading: () => HTMLElement | null,
  holds: () => Promise<boolean> = async () => false,
) {
  const router = useRouter()
  const session = useSession()
  const failed = ref(false)

  async function enter() {
    await session.refresh()
    failed.value = !session.isSignedIn.value
    if (!failed.value && !(await holds())) {
      await router.replace(destination())
    }
  }

  return { failed, enter, ...useRetryLoad(enter, heading) }
}
