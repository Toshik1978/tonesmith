<script setup lang="ts">
import { ref, useId } from 'vue'

import { useModalDialog } from '../composables/useModalDialog'

// ConfirmDialog asks before something is lost, such as a deleted entry or text that was not saved. Its slot says what
// is lost. The owner decides when it is open (v-model:open). The confirm event is the only consent: the cancel button,
// Escape and a click on the backdrop just ask to close it. The cancel button comes first, so that the focus starts on
// the safe answer and nobody is one Enter away from the loss. A field in the slot comes before it.
//
// consent marks a question whose answer loses nothing but agrees to something, such as what is sent to another service:
// its action is then not marked as a loss.
const {
  title,
  confirm,
  cancel = 'Cancel',
  consent = false,
} = defineProps<{
  title: string
  // the label of the button that does it, such as "Delete role".
  confirm: string
  cancel?: string
  consent?: boolean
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
    class="modal focus:outline-none"
    tabindex="-1"
    :aria-labelledby="ids.title"
    :aria-describedby="ids.text"
    v-on="listeners"
  >
    <div v-if="open" class="modal-box flex flex-col gap-4">
      <h2 :id="ids.title" class="text-lg font-semibold break-words">{{ title }}</h2>
      <div :id="ids.text"><slot /></div>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn min-h-11" data-action="cancel" @click="open = false">
          {{ cancel }}
        </button>
        <button
          type="button"
          class="btn min-h-11"
          :class="consent ? 'btn-primary' : 'btn-error'"
          data-action="confirm"
          @click="confirmed"
        >
          {{ confirm }}
        </button>
      </div>
    </div>
  </dialog>
</template>
