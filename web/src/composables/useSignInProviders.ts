import { computed, ref } from 'vue'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import { latestLoad } from './latestLoad'
import { ask } from './pageRequest'

export type PublicProvider = components['schemas']['PublicProvider']

// useSignInProviders reads what the instance offers to sign in with: whether password sign-in is on, whether it can
// have passkeys, and the identity providers that are enabled. A page calls load when it needs them.
//
// What the instance offers is on its way (loading), could not be read (failed, for the page to offer another try) or is
// known. Unless it is known, passwordSignIn and passkeys are null and providers is empty: nothing of it is a fact that a
// page may tell or act on as one. Each page says what it does meanwhile.
export function useSignInProviders() {
  const api = useApi()
  const status = ref<'loading' | 'failed' | 'known'>('loading')
  const options = ref<components['schemas']['SignInOptions'] | null>(null)

  // Only the newest load changes what the page shows: a retry can run beside the load that follows a refusal. A load
  // that follows another keeps what that one said until it is answered.
  const load = latestLoad(async () => {
    const { data } = await ask(() => api.GET('/api/v1/auth/options'))

    return () => {
      options.value = data ?? null
      status.value = data ? 'known' : 'failed'
    }
  })

  return {
    status,
    providers: computed<PublicProvider[]>(() => options.value?.providers ?? []),
    passwordSignIn: computed(() => options.value?.password_sign_in ?? null),
    passkeys: computed(() => options.value?.passkeys ?? null),
    load,
  }
}
