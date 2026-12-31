<script setup lang="ts">
import { ref, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { ask } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { linkClass } from '../ui/link'
import { folderAddress, nameOf, songsMade, type Place } from './sorting'

// SongPreview says in SortDialog, below the choices, which songs come of a folder, before the user saves that. It is
// always there for a folder, empty for a choice that makes no songs, so that a screen reader reads out what it says.
// When the folder seems to be sorted one level too high, it asks, with a link to the page of the folder.
const { place, choice } = defineProps<{
  place: Place
  // choice is the one that is chosen, if it makes songs.
  choice: components['schemas']['LibrarySongChoice'] | null
}>()

// leave says that the user goes to the page of the folder, which may be the one that is open.
const emit = defineEmits<{ leave: [] }>()

const api = useApi()
const sessionEnded = useSessionEnded()

const said = ref('')
const examples = ref<components['schemas']['LibrarySongExample'][]>([])
// artist is the one that would be a song; empty when there is nothing to ask.
const artist = ref('')

watch(
  () => [place, choice] as const,
  async ([at, chosen], _, onCleanup) => {
    // The answer for an earlier choice can come after that for this one.
    let isLate = false
    onCleanup(() => (isLate = true))
    examples.value = []
    artist.value = ''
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
    artist.value = data?.artist_as_title ?? ''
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
        <li v-for="song in examples" :key="`${song.artist}/${song.title}`">
          {{ song.artist ? `${song.title} (${song.artist})` : song.title }}
        </li>
      </ul>
    </template>
    <template v-if="artist">
      <p>
        The tabs say that <bdi>{{ artist }}</bdi> is an artist, not a song. Are the artists one
        folder further down?
      </p>
      <!-- Pressed with a key that opens another tab, it leaves the dialog as it is. -->
      <RouterLink
        :to="folderAddress(place.library_id, place.path)"
        :class="[linkClass, 'max-w-full self-start']"
        @click.exact="emit('leave')"
        ><span class="min-w-0"
          >Open <bdi>{{ nameOf(place.path) }}</bdi></span
        ></RouterLink
      >
    </template>
  </div>
</template>
