<script setup lang="ts">
import { useId } from 'vue'

import { vUnavailable } from '../../directives/unavailable'
import { buttonVariants } from '../ui/button'

// WhatFilesSay stands below a field that the user corrected, with what the files say and a way back to it.
defineProps<{
  // said is what was read, as the user sees it; empty when the files say nothing.
  said: string
  busy: boolean
}>()

defineEmits<{ use: [] }>()

const id = useId()
</script>

<template>
  <div data-read class="flex flex-wrap items-center gap-x-2">
    <p
      :id="id"
      class="line-clamp-4 min-w-0 text-sm wrap-anywhere whitespace-pre-line text-muted-foreground"
    >
      {{ said ? `The files say: ${said}` : 'The files say nothing.' }}
    </p>
    <button
      v-unavailable="busy"
      type="button"
      :class="buttonVariants({ variant: 'outline' })"
      :aria-describedby="id"
      @click="$emit('use')"
    >
      Use this
    </button>
  </div>
</template>
