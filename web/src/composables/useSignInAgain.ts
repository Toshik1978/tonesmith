import { computed, ref } from 'vue'

import { useApi } from '../api/client'
import { passkeysSupported } from '../api/passkeys'
import { ask } from './pageRequest'
import { useSession, type CanSignInAgain } from './useSession'
import { useSignInProviders } from './useSignInProviders'

// useSignInAgain is what a page needs to know before it leads a user to sign out: whether they could sign in again, how,
// and what to tell them when they could not. The server decides it (Me.can_sign_in_again). "Not known" counts as "could
// not": a sign-out that locks the user out cannot be undone.
//
// The server counts a passkey as a way in wherever it was made. A browser that cannot use one has no such way, so
// whoever has nothing else could not sign in again here. What else they have the page asks for: whether password
// sign-in is on, and which of their identities belong to a provider that is enabled. When that cannot be read, a yes of
// the server holds only if a passkey of this browser explains it; otherwise it is not known.
//
// Nothing is known until check has asked the server, which a page does right before it offers the sign-out or does it.
export function useSignInAgain() {
  const api = useApi()
  const session = useSession()
  const { status, providers, passwordSignIn, load: loadOptions } = useSignInProviders()
  const answer = ref<CanSignInAgain>('unknown')
  const supported = passkeysSupported()
  // The providers that the user can sign in with, by name; null when that could not be read.
  const identities = ref<string[] | null>(null)

  const byPassword = computed(
    () => passwordSignIn.value === true && session.user.value?.has_password === true,
  )
  const byPasskey = computed(() => supported && session.user.value?.has_passkey === true)

  // A passkey that this browser cannot use is all there is.
  const unusable = computed(
    () =>
      status.value === 'known' &&
      !supported &&
      session.user.value?.has_passkey === true &&
      !byPassword.value &&
      identities.value?.length === 0,
  )

  async function loadWays() {
    const [linked] = await Promise.all([ask(() => api.GET('/api/v1/me/identities')), loadOptions()])
    const enabled = new Set(providers.value.map((provider) => provider.slug))
    identities.value =
      linked.data && status.value === 'known'
        ? linked.data
            .filter((identity) => enabled.has(identity.provider_slug))
            .map((identity) => identity.provider_name)
        : null
  }

  async function check(): Promise<CanSignInAgain> {
    const [told] = await Promise.all([session.checkSignInAgain(), loadWays()])
    // Without the options or the identities, what the server counted cannot be told from what this browser can use.
    const allKnown = status.value === 'known' && identities.value !== null
    if (told === 'yes' && !allKnown && !byPasskey.value && !byPassword.value) {
      answer.value = 'unknown'
    } else {
      answer.value = told === 'yes' && unusable.value ? 'no' : told
    }

    return answer.value
  }

  // reason says why the user should not sign out, after "but".
  const reason = computed(() => {
    if (answer.value !== 'no') {
      return 'it could not be checked whether you could sign in again now'
    }

    const couldNot = 'you could not sign in again now:'
    const hasPassword = session.user.value?.has_password === true
    if (unusable.value) {
      return hasPassword
        ? `${couldNot} this browser cannot use passkeys, password sign-in is turned off, and you have no linked identity that can sign you in`
        : `${couldNot} this browser cannot use passkeys, and you have no password or linked identity that can sign you in`
    }

    // The server counts a password unless password sign-in is off.
    return hasPassword
      ? `${couldNot} password sign-in is turned off, and you have no passkey or linked identity that can sign you in`
      : `${couldNot} you have no password, passkey or linked identity that can sign you in`
  })

  // help is what they can do instead, after "stay signed in and" or "before you sign out,". A user without a password
  // needs a reset link too, which is issued only while password sign-in is on.
  const help = computed(() => {
    if (answer.value !== 'no') {
      return 'try again, or ask an administrator for help'
    }
    const hasPassword = session.user.value?.has_password === true
    if (hasPassword) {
      return 'ask an administrator to turn password sign-in on'
    }

    if (passwordSignIn.value === null) {
      return 'ask an administrator for help'
    }

    return passwordSignIn.value
      ? 'ask an administrator for a password reset link'
      : 'ask an administrator to turn password sign-in on and give you a password reset link'
  })

  return {
    canSignInAgain: computed(() => answer.value === 'yes'),
    check,
    reason,
    help,
    // Whether the password, a passkey in this browser, and which providers are ways to sign in again.
    password: byPassword,
    passkey: byPasskey,
    identities: computed(() => identities.value ?? []),
  }
}
