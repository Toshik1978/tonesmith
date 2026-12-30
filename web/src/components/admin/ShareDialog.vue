<script setup lang="ts">
import { ref, watch } from 'vue'

import ConfirmDialog from '../ConfirmDialog.vue'
import { checkboxClass } from '../ui/field'

// ShareDialog asks before a library is shared with everyone. The administrator has to say that they have the right to,
// each time anew; whoever sends the request says so in it.
const { name, isPrivate = false } = defineProps<{
  name: string
  // isPrivate says that the library is that of a user until now, so that what they changed in it goes.
  isPrivate?: boolean
}>()

defineEmits<{ confirm: [] }>()

const open = defineModel<boolean>('open', { required: true })

const hasRight = ref(false)
watch(open, () => {
  hasRight.value = false
})
</script>

<template>
  <ConfirmDialog
    v-model:open="open"
    :title="`Share ${name} with everyone?`"
    confirm="Share with everyone"
    :consent="!isPrivate"
    :ready="hasRight"
    @confirm="$emit('confirm')"
  >
    <div class="flex flex-col gap-2">
      <p>
        Every user of this instance will be able to open and download everything in it. You are
        responsible for having the right to share it. ToneSmith does not check that.
      </p>
      <p v-if="isPrivate">
        Every correction made to its entries, and everything that was sorted by hand, is removed, so
        that nothing private is shared with it. This cannot be undone.
      </p>
      <p v-if="isPrivate">
        Files you removed since the last reading are still listed by name. If you removed any, read
        the library again first.
      </p>
      <label class="flex min-h-11 items-center gap-2 font-semibold">
        <input v-model="hasRight" name="right" type="checkbox" required :class="checkboxClass" />
        I have the right to share everything in it
      </label>
    </div>
  </ConfirmDialog>
</template>
