<script setup lang="ts">
import { ref, useId } from 'vue'

import { useModalDialog } from '../composables/useModalDialog'
import { vUnavailable } from '../directives/unavailable'
import { buttonVariants } from './ui/button'

// ConfirmDialog asks before something is lost, such as a deleted entry or text that was not saved. Its slot says what
// is lost. The owner decides when it is open (v-model:open). The confirm event is the only consent: the cancel button,
// Escape and a click on the backdrop just ask to close it. The cancel button comes first, so that the focus starts on
// the safe answer and nobody is one Enter away from the loss. A field in the slot comes before it.
//
// consent marks a question whose answer loses nothing but agrees to something, such as what is sent to another service:
// its action is then not marked as a loss. ready is false while something that the slot asks for, such as a box to tick,
// is missing: the action is unavailable until then.
const {
  title,
  confirm,
  cancel = 'Cancel',
  consent = false,
  ready = true,
} = defineProps<{
  title: string
  // the label of the button that does it, such as "Delete role".
  confirm: string
  cancel?: string
  consent?: boolean
  ready?: boolean
}>()

const emit = defineEmits<{ confirm: [] }>()

const open = defineModel<boolean>('open', { required: true })

const ids = { title: useId(), text: useId() }
const dialog = ref<HTMLDialogElement | null>(null)
const listeners = useModalDialog(open, dialog)

function confirmed() {
  emit('confirm')
  open.value = false
}
</script>

<template>
  <dialog
    ref="dialog"
    role="alertdialog"
    class="fixed inset-0 m-0 size-full max-h-none max-w-none items-center justify-center overflow-clip bg-transparent p-0 text-foreground backdrop:bg-black/40 open:flex focus:outline-none"
    tabindex="-1"
    :aria-labelledby="ids.title"
    :aria-describedby="ids.text"
    v-on="listeners"
  >
    <div
      v-if="open"
      data-dialog-box
      class="flex max-h-[calc(100%-2rem)] w-11/12 max-w-lg flex-col gap-4 overflow-y-auto overscroll-contain rounded-lg border border-border bg-background p-6 text-foreground"
    >
      <h2 :id="ids.title" class="title-section">{{ title }}</h2>
      <div :id="ids.text"><slot /></div>
      <div class="flex flex-wrap justify-end gap-2">
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          data-action="cancel"
          @click="open = false"
        >
          {{ cancel }}
        </button>
        <button
          v-unavailable="!ready"
          type="button"
          :class="buttonVariants({ variant: consent ? 'default' : 'destructive' })"
          data-action="confirm"
          @click="confirmed"
        >
          {{ confirm }}
        </button>
      </div>
    </div>
  </dialog>
</template>
