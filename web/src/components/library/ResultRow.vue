<script setup lang="ts">
import { RouterLink } from 'vue-router'

import type { components } from '../../api/schema'
import { linkClass } from '../ui/link'
import KindLabel from './KindLabel.vue'
import { notesOf } from './kinds'

// ResultRow is one result of the Library in the list of them: its kind, its title, which leads to the page of the entry,
// and its person, why it matched where that cannot be seen, and what is only guessed or shared. The row can take the
// focus, for when the button below the list goes.
defineProps<{ result: components['schemas']['LibraryResult'] }>()
</script>

<template>
  <li
    tabindex="-1"
    class="flex flex-col items-start gap-1 border-b border-border p-4 last:border-b-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:flex-row sm:items-baseline sm:gap-4"
  >
    <div class="sm:w-24 sm:shrink-0">
      <KindLabel :kind="result.kind" />
    </div>
    <div class="flex min-w-0 flex-col gap-1">
      <p data-title class="font-semibold wrap-anywhere">
        <RouterLink
          v-if="result.entry_id"
          :to="{ name: 'library-entry', params: { id: result.entry_id } }"
          :class="linkClass"
          >{{ result.title }}</RouterLink
        >
        <template v-else>{{ result.title }}</template>
      </p>
      <p v-if="result.person" class="wrap-anywhere">{{ result.person }}</p>
      <p v-if="result.file" class="text-sm wrap-anywhere">
        Found in the file {{ result.file.path }}
      </p>
      <p v-else-if="result.reason === 'description'" class="text-sm">Found in the description.</p>
      <p v-if="notesOf(result)" class="text-sm text-muted-foreground">{{ notesOf(result) }}</p>
    </div>
  </li>
</template>
