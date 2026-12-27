<script setup lang="ts">
import { ref, useId, watch } from 'vue'

// RedirectAddress shows the address to register at an identity provider, in a read-only field with a button that
// copies it. Unlike a one-time link it is no secret and is shown whenever its provider is.
const props = defineProps<{
  url: string
  // describedBy is the id of the title of the provider, where a page has the field more than once.
  describedBy?: string
}>()

const fieldId = useId()
const status = ref('')

// How the last copy went belongs to the address it was about.
watch(
  () => props.url,
  () => (status.value = ''),
)

async function copy() {
  try {
    await navigator.clipboard.writeText(props.url)
    status.value = 'Copied.'
  } catch {
    status.value = 'The address could not be copied; copy it from the field instead.'
  }
}
</script>

<template>
  <div class="flex flex-col gap-1">
    <label :for="fieldId" class="font-medium">Redirect address to register at the provider</label>
    <input
      :id="fieldId"
      name="redirect_uri"
      type="text"
      readonly
      :value="url"
      class="input min-h-11 w-full font-mono"
      :aria-describedby="describedBy"
      @focus="($event.target as HTMLInputElement).select()"
    />
    <div>
      <button type="button" class="btn min-h-11" :aria-describedby="describedBy" @click="copy">
        Copy address
      </button>
    </div>
    <p role="status" data-copy-status>{{ status }}</p>
  </div>
</template>
