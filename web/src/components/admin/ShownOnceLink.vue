<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'

// ShownOnceLink shows a one-time link the server has just issued: the link in a read-only field, a button to copy it,
// when it expires, and the promise that it is shown only once. The link holds a token the server never shows again, so
// whoever shows this keeps it in memory only, never in storage or the address, and decides when it goes away. The default
// slot starts the sentence that says what the link is for and ends before "valid until".
const props = defineProps<{
  // kind names the link in the field's name (invite_url, reset_url).
  kind: 'invite' | 'reset'
  // label is the accessible name of the field.
  label: string
  url: string
  expiresAt: string
  // dismissible adds a Done button, which asks its owner to remove the panel.
  dismissible?: boolean
}>()

const emit = defineEmits<{ dismiss: [] }>()

const fieldId = useId()
const status = ref('')

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

// How the last copy went belongs to the link it was about.
watch(
  () => props.url,
  () => (status.value = ''),
)

// copy puts the link on the clipboard and says how that went; a browser may refuse, in which case the link is still
// there to copy from its field.
async function copy() {
  try {
    await navigator.clipboard.writeText(props.url)
    status.value = 'Copied.'
  } catch {
    status.value = 'The link could not be copied; copy it from the field instead.'
  }
}
</script>

<template>
  <div class="flex flex-col gap-2 rounded-lg border border-border p-4">
    <p>
      <slot />
      valid until <time :datetime="expiresAt">{{ dateTime.format(new Date(expiresAt)) }}</time>. The
      link is shown only once: copy it now and pass it on.
    </p>
    <label :for="fieldId" class="font-semibold">{{ label }}</label>
    <input
      :id="fieldId"
      :name="`${kind}_url`"
      type="text"
      readonly
      :value="url"
      :class="[inputClass, 'font-mono']"
      @focus="($event.target as HTMLInputElement).select()"
    />
    <div class="flex flex-wrap gap-2">
      <button
        type="button"
        :class="buttonVariants({ variant: 'outline' })"
        data-action="copy"
        @click="copy"
      >
        Copy link
      </button>
      <button
        v-if="dismissible"
        type="button"
        :class="buttonVariants({ variant: 'ghost' })"
        data-action="dismiss"
        @click="emit('dismiss')"
      >
        Done
      </button>
    </div>
    <p role="status" data-copy-status>{{ status }}</p>
  </div>
</template>
