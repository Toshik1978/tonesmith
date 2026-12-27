<script setup lang="ts">
import { ref } from 'vue'

import { useApi } from '../../api/client'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import AuthenticatorSection from '../../components/security/AuthenticatorSection.vue'
import PasskeysSection from '../../components/security/PasskeysSection.vue'
import PasswordRemoval from '../../components/security/PasswordRemoval.vue'
import { usePageLoad } from '../../composables/usePageLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'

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
</script>

<template>
  <section aria-labelledby="security-heading" class="flex flex-col gap-4">
    <h3 id="security-heading" ref="heading" tabindex="-1" class="text-lg font-semibold">
      Security
    </h3>
    <p>How you sign in, and what protects your account.</p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!data" text="Loading how your account is protected…" />
    <div v-if="data" class="flex flex-col gap-8">
      <AuthenticatorSection :authenticator="data.authenticator" :reload="load" />
      <PasskeysSection
        :passkeys="data.passkeys"
        :available="data.passkeys_available"
        :reload="load"
      />
      <PasswordRemoval
        :removable="data.password_removable"
        :available="data.passkeys_available"
        :authenticator="data.authenticator !== null"
        :reload="load"
      />
    </div>
  </section>
</template>
