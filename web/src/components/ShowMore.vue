<script setup lang="ts">
import { vUnavailable } from '../directives/unavailable'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

// ShowMore stands below a list that the server gives page by page: the button for the next page, as long as there is
// more, and why that did not come (composables/useShowMore.ts). A page with two such lists says in label of which.
const { label = 'Show more' } = defineProps<{
  more: boolean
  busy: boolean
  error: string
  label?: string
}>()
const emit = defineEmits<{ show: [button: HTMLElement] }>()
</script>

<template>
  <p v-if="error" role="alert" :class="alertVariants({ variant: 'destructive' })">{{ error }}</p>
  <div v-if="more">
    <button
      v-unavailable="busy"
      type="button"
      :class="buttonVariants({ variant: 'outline' })"
      @click="emit('show', $event.currentTarget as HTMLElement)"
    >
      {{ label }}
    </button>
  </div>
</template>
