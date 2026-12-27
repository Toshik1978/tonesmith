import { computed, ref } from 'vue'

import { passkeysSupported } from '../api/passkeys'
import { useSession, type CanSignInAgain } from './useSession'

// useSignInAgain is what a page needs to know before it leads a user to sign out: whether they could sign in again, and
// what to tell them when they could not. The server decides it (Me.can_sign_in_again). "Not known" counts as "could
// not": a sign-out that locks the user out cannot be undone.
//
// The server counts a passkey as a way in wherever it was made. A browser that cannot use one has no such way, so
// whoever has no password could not sign in again here.
//
// Nothing is known until check has asked the server, which a page does right before it offers the sign-out or does it.
export function useSignInAgain() {
  const session = useSession()
  const answer = ref<CanSignInAgain>('unknown')
  const supported = passkeysSupported()

  // A way in that this browser cannot use.
  const unusable = computed(
    () =>
      !supported && session.user.value?.has_password === false && session.user.value.has_passkey,
  )

  async function check(): Promise<CanSignInAgain> {
    const told = await session.checkSignInAgain()
    answer.value = told === 'yes' && unusable.value ? 'no' : told

    return answer.value
  }

  // reason says why the user should not sign out, after "but".
  const reason = computed(() => {
    if (answer.value !== 'no') {
      return 'it could not be checked whether you could sign in again now'
    }

    return unusable.value
      ? 'you could not sign in again now: this browser cannot use passkeys and you have no password'
      : 'you could not sign in again now: you have no password'
  })

  // help is what they can do instead, after "stay signed in and" or "before you sign out,".
  const help = computed(() =>
    answer.value === 'no'
      ? 'ask an administrator for a password reset link'
      : 'try again, or ask an administrator for help',
  )

  // passkey is whether a passkey is one of the ways to sign in again from this browser.
  const passkey = computed(() => supported && session.user.value?.has_passkey === true)

  return { canSignInAgain: computed(() => answer.value === 'yes'), check, reason, help, passkey }
}
