<script setup lang="ts">
import { ref, useId } from 'vue'

import { inputClass } from '../ui/field'

// NoteField is the field for the note of an entry that a song has.
defineProps<{ hint: string; error: string; busy: boolean }>()

const note = defineModel<string>({ required: true })

const id = useId()
const ids = { note: `${id}-note`, hint: `${id}-hint`, error: `${id}-error` }
const input = ref<HTMLInputElement | null>(null)

// input takes the focus after a refusal.
defineExpose({ input })
</script>

<template>
  <div class="flex flex-col gap-1">
    <label :for="ids.note" class="font-semibold">Note</label>
    <p :id="ids.hint" data-hint class="text-sm text-muted-foreground">{{ hint }}</p>
    <input
      :id="ids.note"
      ref="input"
      v-model="note"
      name="note"
      type="text"
      autocomplete="off"
      :class="inputClass"
      :readonly="busy"
      :aria-invalid="error ? 'true' : undefined"
      :aria-describedby="error ? `${ids.error} ${ids.hint}` : ids.hint"
    />
    <p v-if="error" :id="ids.error" class="text-destructive">{{ error }}</p>
  </div>
</template>
