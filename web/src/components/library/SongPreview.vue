<script setup lang="ts">
import { ref, watch } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { ask } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { songsMade, type Place } from './sorting'

// SongPreview says in SortDialog, below the choices, which songs come of a folder, before the user saves that. It is
// always there for a folder, empty for a choice that makes no songs, so that a screen reader reads out what it says.
const { place, choice } = defineProps<{
  place: Place
  // choice is the one that is chosen, if it makes songs.
  choice: components['schemas']['LibrarySongChoice'] | null
}>()

const api = useApi()
const sessionEnded = useSessionEnded()

const said = ref('')
const examples = ref<components['schemas']['LibrarySongExample'][]>([])

watch(
  () => [place, choice] as const,
  async ([at, chosen], _, onCleanup) => {
    // The answer for an earlier choice can come after that for this one.
    let isLate = false
    onCleanup(() => (isLate = true))
    examples.value = []
    said.value = chosen ? 'Counting the songs…' : ''
    if (!chosen) {
      return
    }

    const { library_id, path } = at
    const { data, response } = await ask(() =>
      api.GET('/api/v1/library/song-preview', {
        params: { query: { library_id, path, choice: chosen } },
      }),
    )
    if (isLate) {
      return
    }
    if (response?.status === 401) {
      await sessionEnded()

      return
    }
    said.value = data ? songsMade(data) : 'The songs could not be counted. You can still save.'
    examples.value = data?.examples ?? []
  },
  { immediate: true },
)
</script>

<template>
  <div role="status" data-preview :class="['flex flex-col gap-1 wrap-anywhere', { 'pt-2': said }]">
    <p v-if="said">{{ said }}</p>
    <template v-if="examples.length">
      <p>Such as</p>
      <ul class="list-disc ps-6">
        <li v-for="{ title, artist } in examples" :key="`${artist}/${title}`">
          {{ artist ? `${title} (${artist})` : title }}
        </li>
      </ul>
    </template>
  </div>
</template>
