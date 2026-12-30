<script setup lang="ts">
import ConfirmDialog from '../ConfirmDialog.vue'

// LossDialog asks before a decision about a folder or file deletes entries with what was corrected in them, see
// useLossQuestion. In a shared library that can be the work of another administrator, so it does not say whose it is.
defineEmits<{ confirm: [] }>()

const open = defineModel<boolean>('open', { required: true })
</script>

<template>
  <ConfirmDialog
    v-model:open="open"
    title="Lose corrections?"
    confirm="Go on anyway"
    @confirm="$emit('confirm')"
  >
    <p>
      An entry that is left without files by this goes from the Library, with what was corrected in
      it. The files on the server stay as they are.
    </p>
  </ConfirmDialog>
</template>
