import { computed, ref } from 'vue'

import { useSession, type CanSignInAgain } from './useSession'

// useSignInAgain is what a page needs to know before it leads a user to sign out: whether they could sign in again, and
// what to tell them when they could not. The server decides it (Me.can_sign_in_again). "Not known" counts as "could
// not": a sign-out that locks the user out cannot be undone.
//
// Nothing is known until check has asked the server, which a page does right before it offers the sign-out or does it.
export function useSignInAgain() {
  const session = useSession()
  const answer = ref<CanSignInAgain>('unknown')

  async function check(): Promise<CanSignInAgain> {
    answer.value = await session.checkSignInAgain()

    return answer.value
  }

  // reason says why the user should not sign out, after "but".
  const reason = computed(() =>
    answer.value === 'no'
      ? 'you could not sign in again now: you have no password'
      : 'it could not be checked whether you could sign in again now',
  )

  // help is what they can do instead, after "stay signed in and" or "before you sign out,".
  const help = computed(() =>
    answer.value === 'no'
      ? 'ask an administrator for a password reset link'
      : 'try again, or ask an administrator for help',
  )

  return { canSignInAgain: computed(() => answer.value === 'yes'), check, reason, help }
}
