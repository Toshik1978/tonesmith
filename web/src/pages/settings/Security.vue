<script setup lang="ts">
import { onMounted, ref } from 'vue'

import { useApi } from '../../api/client'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import AuthenticatorSection from '../../components/security/AuthenticatorSection.vue'
import PasskeysSection from '../../components/security/PasskeysSection.vue'
import PasswordRemoval from '../../components/security/PasswordRemoval.vue'
import { usePageLoad } from '../../composables/usePageLoad'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useSignInProviders } from '../../composables/useSignInProviders'

// Security is where a signed-in user sees how they sign in and what protects their account, and changes it. Its parts ask for the state
// again after a change, since the server says what is set up.
defineOptions({ name: 'SettingsSecurity' })

const api = useApi()
const sessionEnded = useSessionEnded()
const heading = ref<HTMLElement | null>(null)

const { data, loadError, load, retrying, retry } = usePageLoad(
  async () => {
    const answer = await api.GET('/api/v1/me/security')
    if (answer.response.status === 401) {
      await sessionEnded()
    }

    return answer
  },
  'The security of your account could not be loaded.',
  () => heading.value,
)

// What the parts say of the password depends on whether password sign-in is on.
const { status: optionsStatus, passwordSignIn, load: loadOptions } = useSignInProviders()
const optionsRetry = useRetryLoad(loadOptions, () => heading.value)
onMounted(loadOptions)
</script>

<template>
  <section aria-labelledby="security-heading" class="flex flex-col gap-4">
    <h3 id="security-heading" ref="heading" tabindex="-1" class="text-lg font-semibold">
      Security
    </h3>
    <p>How you sign in, and what protects your account.</p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage
      v-else-if="!data || optionsStatus === 'loading'"
      text="Loading how your account is protected…"
    />
    <LoadFailure
      v-if="optionsStatus === 'failed'"
      message="Whether password sign-in is on could not be loaded."
      :busy="optionsRetry.retrying.value"
      @retry="optionsRetry.retry"
    />
    <div v-if="data" class="flex flex-col gap-8">
      <AuthenticatorSection
        :authenticator="data.authenticator"
        :password-sign-in="passwordSignIn"
        :reload="load"
      />
      <PasskeysSection
        :passkeys="data.passkeys"
        :available="data.passkeys_available"
        :reload="load"
      />
      <PasswordRemoval
        :removable="data.password_removable"
        :available="data.passkeys_available"
        :authenticator="data.authenticator !== null"
        :password-sign-in="passwordSignIn"
        :reload="load"
      />
    </div>
  </section>
</template>
