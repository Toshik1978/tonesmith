<script setup lang="ts">
import { useId } from 'vue'

import { inputClass } from './ui/field'

// SearchField is the field of a search, for a form with role="search" (composables/useSearchWords.ts): hint says what is
// searched, and error why the server refuses the words.
defineProps<{ hint: string; error: string }>()
const words = defineModel<string>({ required: true })
const emit = defineEmits<{ typed: [] }>()

const id = useId()
</script>

<template>
  <div class="flex min-w-0 flex-col gap-1">
    <label :for="`${id}-words`" class="font-semibold">Search</label>
    <p :id="`${id}-hint`" data-hint class="text-sm text-muted-foreground">{{ hint }}</p>
    <input
      :id="`${id}-words`"
      v-model="words"
      type="search"
      autocomplete="off"
      :class="inputClass"
      :aria-invalid="error ? 'true' : undefined"
      :aria-describedby="error ? `${id}-error ${id}-hint` : `${id}-hint`"
      @input="emit('typed')"
    />
    <p v-if="error" :id="`${id}-error`" class="text-destructive">{{ error }}</p>
  </div>
</template>
