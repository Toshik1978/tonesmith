<script setup lang="ts">
import { ref } from 'vue'

import { useApi } from '../../api/client'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import AuthenticatorSection from '../../components/security/AuthenticatorSection.vue'
import { usePageLoad } from '../../composables/usePageLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'

// Security is where a signed-in user sees how their account is protected and changes it. Its parts ask for the state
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
    <p>What protects your account besides your password.</p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!data" text="Loading how your account is protected…" />
    <AuthenticatorSection v-if="data" :authenticator="data.authenticator" :reload="load" />
  </section>
</template>
