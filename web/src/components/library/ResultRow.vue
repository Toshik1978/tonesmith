<script setup lang="ts">
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { kindLabels } from './kinds'

// ResultRow is one result of the Library in the list of them: its kind, title and person, why it matched where that
// cannot be seen, and what is only guessed or shared. It can take the focus, for when the button below the list goes.
const { result } = defineProps<{ result: components['schemas']['LibraryResult'] }>()

const label = computed(() => kindLabels[result.kind])

// A file without an entry is shown by its name, which is no guess.
const notes = computed(() =>
  [
    result.guessed && result.entry_id && 'Guessed from the name',
    result.shared && 'Shared with everyone',
  ]
    .filter(Boolean)
    .join(' · '),
)
</script>

<template>
  <li
    tabindex="-1"
    class="flex flex-col items-start gap-1 border-b border-border p-4 last:border-b-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:flex-row sm:gap-4"
  >
    <div class="sm:w-24 sm:shrink-0">
      <span
        data-kind
        class="inline-flex rounded-md px-2 py-0.5 text-sm font-semibold"
        :class="label.fill"
        >{{ label.name }}</span
      >
    </div>
    <div class="flex min-w-0 flex-col gap-1">
      <p data-title class="font-semibold wrap-anywhere">{{ result.title }}</p>
      <p v-if="result.person" class="wrap-anywhere">{{ result.person }}</p>
      <p v-if="result.file" class="text-sm wrap-anywhere">
        Found in the file {{ result.file.path }}
      </p>
      <p v-else-if="result.reason === 'description'" class="text-sm">Found in the description.</p>
      <p v-if="notes" class="text-sm text-muted-foreground">{{ notes }}</p>
    </div>
  </li>
</template>
