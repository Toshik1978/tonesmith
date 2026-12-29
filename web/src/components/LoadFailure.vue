<script setup lang="ts">
import { ref, watch } from 'vue'

import { vUnavailable } from '../directives/unavailable'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// LoadFailure says that the content of a page could not be loaded and, unless no other try can help (the user is not
// allowed to see it), offers another try; the page loads again on the retry event, which brings the button that asked.
// While a try runs (busy) the button stays where it is and is unavailable, so that a screen reader and the keyboard user
// do not lose it, and a second press does nothing. told is the failure that the message tells, for a page whose
// failures do not all come from a try: another one is told again, also in the same words.
const props = withDefaults(
  defineProps<{
    message: string
    retry?: boolean
    busy?: boolean
    told?: object
  }>(),
  { retry: true, busy: false, told: undefined },
)

const emit = defineEmits<{ retry: [button: HTMLElement] }>()

// A live region announces what changes in it, and the same words put in again are no change: a second failure with the
// same message would be silent. The words are a new element each time a try ends, and each time another failure is told,
// which is a change.
const tries = ref(0)
watch(
  () => props.busy,
  (busy, wasBusy) => {
    if (wasBusy && !busy) {
      tries.value++
    }
  },
)
watch(
  () => props.told,
  () => tries.value++,
)
</script>

<template>
  <!-- The alert holds the message only, so that it is announced without the button. -->
  <div :class="alertVariants({ variant: 'destructive' })" data-load-failure>
    <div role="alert">
      <span :key="tries">{{ message }}</span>
    </div>
    <button
      v-if="retry"
      v-unavailable="busy"
      type="button"
      :class="buttonVariants({ variant: 'outline' })"
      data-action="retry"
      @click="emit('retry', $event.currentTarget as HTMLElement)"
    >
      Try again
    </button>
  </div>
</template>
