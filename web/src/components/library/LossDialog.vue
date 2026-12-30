<script setup lang="ts">
import ConfirmDialog from '../ConfirmDialog.vue'

// LossDialog asks before a decision about a folder or file deletes entries with what the user changed in them, see
// useLossQuestion.
defineEmits<{ confirm: [] }>()

const open = defineModel<boolean>('open', { required: true })
</script>

<template>
  <ConfirmDialog
    v-model:open="open"
    title="Lose what you changed?"
    confirm="Go on anyway"
    @confirm="$emit('confirm')"
  >
    <p>
      An entry that is left without files by this goes from the Library, with what you changed in
      it. The files on the server stay as they are.
    </p>
  </ConfirmDialog>
</template>
