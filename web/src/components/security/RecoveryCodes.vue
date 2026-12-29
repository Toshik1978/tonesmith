<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'

import { saveFile } from '../../api/downloads'
import { useSession } from '../../composables/useSession'
import ConfirmDialog from '../ConfirmDialog.vue'
import { buttonVariants } from '../ui/button'

// RecoveryCodes shows the recovery codes that the server has just made, this once, to copy or to download. Its owner
// keeps them in memory and takes them away when the user says that they are saved. Until then, leaving the page asks
// first, since nothing shows them again.
const { codes, passwordSignIn } = defineProps<{
  codes: string[]
  // passwordSignIn is whether password sign-in is on, null while that is not known.
  passwordSignIn: boolean | null
}>()
const emit = defineEmits<{ saved: [] }>()

const session = useSession()
const heading = ref<HTMLElement | null>(null)
const headingId = useId()
const status = ref('')

const asking = ref(false)
let answer: ((leave: boolean) => void) | null = null

function answered(leave: boolean) {
  answer?.(leave)
  answer = null
}

// Every way of closing the question other than its confirm button means stay.
watch(asking, (open) => {
  if (!open) {
    answered(false)
  }
})

onBeforeRouteLeave(() => {
  // Somebody who has signed out, or whose session ended, is not held back.
  if (!session.isSignedIn.value) {
    return true
  }
  answered(false)
  asking.value = true

  return new Promise<boolean>((resolve) => {
    answer = resolve
  })
})

// Closing or reloading the tab gets the browser's own question.
function hold(event: BeforeUnloadEvent) {
  event.preventDefault()
}

onMounted(() => {
  window.addEventListener('beforeunload', hold)
  // The button that asked for the codes went when they came.
  heading.value?.focus()
})
onBeforeUnmount(() => window.removeEventListener('beforeunload', hold))

async function copy() {
  try {
    await navigator.clipboard.writeText(codes.join('\n'))
    status.value = 'Copied.'
  } catch {
    status.value = 'The codes could not be copied. Download them, or copy them from the list.'
  }
}

function download() {
  saveFile(
    new Blob([`${codes.join('\n')}\n`], { type: 'text/plain' }),
    'tonesmith-recovery-codes.txt',
  )
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <h5 :id="headingId" ref="heading" tabindex="-1" class="title-sub">Your recovery codes</h5>
    <p v-if="passwordSignIn">
      If you do not have your authenticator app at hand, one of these codes signs you in together
      with your password. Each works once.
    </p>
    <p v-else-if="passwordSignIn === false">
      Password sign-in is turned off on this instance. When it is turned on again, one of these
      codes stands in for your authenticator app. Each works once.
    </p>
    <p v-else>
      If you do not have your authenticator app at hand, one of these codes stands in for it. Each
      works once.
    </p>
    <p>They are shown only now. Keep them somewhere other than on your phone.</p>
    <ul
      data-recovery-codes
      role="list"
      :aria-labelledby="headingId"
      class="grid gap-x-6 gap-y-1 font-mono wrap-anywhere sm:grid-cols-2"
    >
      <li v-for="code in codes" :key="code">{{ code }}</li>
    </ul>
    <div class="flex flex-wrap gap-2">
      <button type="button" :class="buttonVariants({ variant: 'outline' })" @click="copy">
        Copy
      </button>
      <button type="button" :class="buttonVariants({ variant: 'outline' })" @click="download">
        Download
      </button>
      <button type="button" :class="buttonVariants()" @click="emit('saved')">
        I have saved the codes
      </button>
    </div>
    <p role="status" data-copy-status>{{ status }}</p>

    <ConfirmDialog
      v-model:open="asking"
      title="Leave without your recovery codes?"
      confirm="Leave"
      cancel="Stay"
      @confirm="answered(true)"
    >
      The codes are not shown again. If you have not saved them, make new ones later.
    </ConfirmDialog>
  </div>
</template>
