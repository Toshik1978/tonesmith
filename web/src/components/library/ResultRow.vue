<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'

import type { components } from '../../api/schema'
import { useFilePlayer } from '../../composables/useFilePlayer'
import { linkClass } from '../ui/link'
import FileControls from './FileControls.vue'
import KindLabel from './KindLabel.vue'
import SharedBadge from './SharedBadge.vue'

// ResultRow is one result of the Library in the list of them: its kind, whether it is shared, its title, which leads to
// the page of the entry, and its person, that its files are missing, why it matched where that cannot be seen, and
// whether it is only guessed. One that is a single file is played, opened or downloaded here. The row can take the
// focus, for when the button below the list goes.
const { result } = defineProps<{ result: components['schemas']['LibraryResult'] }>()

const { playing } = useFilePlayer()
const current = computed(
  () => playing.value !== null && playing.value.id === result.single_file?.id,
)
</script>

<template>
  <li
    tabindex="-1"
    :class="[
      'flex flex-col items-start gap-1 border-b border-border p-4 last:border-b-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:flex-row sm:items-baseline sm:gap-4',
      current && 'bg-accent',
    ]"
  >
    <div class="flex flex-wrap gap-1 sm:w-24 sm:shrink-0">
      <KindLabel :kind="result.kind" />
      <SharedBadge v-if="result.shared" />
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
      <p v-if="result.missing" class="text-sm text-warning">Missing</p>
      <p v-if="result.file" class="text-sm wrap-anywhere">
        Found in the file {{ result.file.path }}
      </p>
      <p v-else-if="result.reason === 'description'" class="text-sm">Found in the description.</p>
      <p v-if="result.guessed" class="text-sm text-muted-foreground">Guessed from the name</p>
      <div v-if="result.single_file" class="flex flex-wrap items-center gap-x-4">
        <FileControls :file="result.single_file" verb />
        <p v-if="current" class="text-sm font-semibold">In the player</p>
      </div>
    </div>
  </li>
</template>
