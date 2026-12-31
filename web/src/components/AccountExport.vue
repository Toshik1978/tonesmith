<script setup lang="ts">
import { ref } from 'vue'

import { useApi } from '../api/client'
import { saveDownload } from '../api/downloads'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf } from '../composables/pageRequest'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useSessionEnded } from '../composables/useSessionEnded'
import { vUnavailable } from '../directives/unavailable'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// AccountExport offers the signed-in user the archive of what ToneSmith stores about them. The page fetches it and
// hands it to the browser, so that a refusal is told here in words.
const api = useApi()
const sessionEnded = useSessionEnded()
const toldElsewhere = useGoneRefusal()

const downloading = ref(false)
const error = ref('')
const heading = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

async function download() {
  if (downloading.value) {
    return
  }

  downloading.value = true
  error.value = ''

  const answer = await ask(() => api.POST('/api/v1/me/export', { parseAs: 'blob' }))
  if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (answer.data && answer.response) {
    saveDownload(answer.data, answer.response, 'tonesmith-export.zip')
  } else if (!toldElsewhere(answer, 'Exporting your data failed.')) {
    error.value = reasonOf(answer)
  }
  downloading.value = false
  await focusAfterAction(
    () => button.value,
    () => heading.value,
  )
}
</script>

<template>
  <section aria-labelledby="export-heading" class="flex flex-col gap-4">
    <h4 id="export-heading" ref="heading" tabindex="-1" class="title-sub">Export your data</h4>
    <p>
      Download an archive of what ToneSmith stores about you: your account, your passkeys, your
      linked identities, your active sessions, your settings, your security events, your songs with
      their links, your search sites and what is yours in the Library, with your corrections. Files
      are named in it, not included.
    </p>
    <p v-if="error" role="alert" :class="alertVariants({ variant: 'destructive' })">{{ error }}</p>
    <div class="flex flex-wrap items-center gap-2">
      <button
        ref="button"
        v-unavailable="downloading"
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        @click="download"
      >
        Download my data
      </button>
      <p role="status">{{ downloading ? 'Preparing your data…' : '' }}</p>
    </div>
  </section>
</template>
