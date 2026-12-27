<script setup lang="ts">
import { ref, useId } from 'vue'

import { useModalDialog } from '../composables/useModalDialog'

// DetailDialog is the large dialog that shows one thing and what can be done to it. It fills the screen on a phone and
// is a large window from the sm breakpoint up. The owner decides when it is open (v-model:open): the dialog only asks to
// be closed, from its close button, Escape or a click on the backdrop. useModalDialog makes it modal.
const { title } = defineProps<{
  title: string
}>()

const open = defineModel<boolean>('open', { required: true })

const titleId = useId()
const dialog = ref<HTMLDialogElement | null>(null)
const listeners = useModalDialog(open, dialog)
</script>

<template>
  <dialog
    ref="dialog"
    class="modal focus:outline-none"
    tabindex="-1"
    :aria-labelledby="titleId"
    v-on="listeners"
  >
    <div
      v-if="open"
      class="modal-box flex h-dvh max-h-none w-full max-w-none flex-col overflow-hidden rounded-none p-0 sm:h-[90dvh] sm:w-11/12 sm:max-w-5xl sm:rounded-box"
    >
      <div class="flex items-center justify-between gap-2 border-b border-base-300 px-4 py-3">
        <h2 :id="titleId" class="min-w-0 text-lg font-semibold break-words">{{ title }}</h2>
        <button
          type="button"
          class="btn btn-ghost btn-square min-h-11 min-w-11"
          aria-label="Close"
          @click="open = false"
        >
          <span aria-hidden="true">&times;</span>
        </button>
      </div>
      <div data-dialog-body class="min-h-0 flex-1 overflow-y-auto p-4">
        <slot />
      </div>
    </div>
  </dialog>
</template>
