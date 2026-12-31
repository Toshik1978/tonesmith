<script setup lang="ts">
import { type ComponentPublicInstance, onMounted, ref, shallowRef, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import EmptyState from '../components/EmptyState.vue'
import { kindLabels } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import UnreachableLibrary from '../components/library/UnreachableLibrary.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import SongEntry from '../components/songs/SongEntry.vue'
import SongLink from '../components/songs/SongLink.vue'
import { buttonVariants } from '../components/ui/button'
import { latestLoad } from '../composables/latestLoad'
import { ask } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSessionEnded } from '../composables/useSessionEnded'

defineOptions({ name: 'SongPage' })

// The song whose id is in the address (router.ts): everything that it has, and what it does not have. The router keeps
// the page when it goes from one song to another.
const props = defineProps<{ id: string }>()

const api = useApi()
const sessionEnded = useSessionEnded()

const song = shallowRef<components['schemas']['Song'] | null>(null)
const notFound = ref(false)
const loadError = ref('')

const heading = ref<HTMLElement | null>(null)
const songsLink = ref<ComponentPublicInstance | null>(null)

// load fetches the song of the address. A load that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { data, response } = await ask(() =>
    api.GET('/api/v1/songs/{id}', { params: { path: { id: props.id } } }),
  )
  if (response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    // An address with something that is no id is refused with 400: there is no song at it either.
    notFound.value = response?.status === 404 || response?.status === 400
    loadError.value = data || notFound.value ? '' : 'The song could not be loaded.'
    song.value = data ?? null
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(
  load,
  () => heading.value,
  () => songsLink.value?.$el,
)

const { playing, play, close } = provideFilePlayer(() => heading.value)

watch(
  () => props.id,
  () => {
    void close()
    song.value = null
    notFound.value = false
    loadError.value = ''

    return load()
  },
)

// What is said of a kind that the song does not have, and the line of its outline. The classes are written out whole, as
// Tailwind finds only whole names in the source.
const lacks = {
  tab: { says: 'You have no tab for this song.', line: 'border-kind-tab-line' },
  track: { says: 'You have no track for this song.', line: 'border-kind-track-line' },
  lesson: {
    says: 'You have no lesson for this song. A video, book or course counts as one, too.',
    line: 'border-kind-lesson-line',
  },
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <EmptyState
      v-if="notFound"
      title="Song not found"
      description="You have no song at this address. It may have been deleted."
    >
      <template #action
        ><RouterLink ref="songsLink" :to="{ name: 'home' }" :class="buttonVariants()"
          >Go to your songs</RouterLink
        ></template
      >
    </EmptyState>
    <LoadFailure v-else-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!song" text="Loading the song…" />

    <section v-else aria-labelledby="song-heading" class="flex flex-col gap-8">
      <div class="flex flex-col gap-1">
        <h2 id="song-heading" ref="heading" tabindex="-1" class="title-page">{{ song.title }}</h2>
        <p class="wrap-anywhere text-muted-foreground">{{ song.artist || 'No artist' }}</p>
      </div>

      <div v-if="song.unreachable_libraries.length" class="flex flex-col gap-4">
        <!-- Two libraries can have one name, so a library has no key but its place. -->
        <UnreachableLibrary
          v-for="(library, index) in song.unreachable_libraries"
          :key="index"
          :library="library"
        />
      </div>

      <section
        v-if="song.entries.length || song.links.length"
        aria-labelledby="have-heading"
        class="flex flex-col gap-3"
      >
        <h3 id="have-heading" class="title-section">What you have</h3>
        <ul
          role="list"
          aria-labelledby="have-heading"
          class="grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          <SongEntry v-for="entry in song.entries" :key="entry.entry_id!" :entry="entry" />
          <SongLink v-for="link in song.links" :key="link.id" :link="link" />
        </ul>
      </section>

      <section
        v-if="song.missing.length"
        aria-labelledby="missing-heading"
        class="flex flex-col gap-3"
      >
        <h3 id="missing-heading" class="title-section">What is missing</h3>
        <ul
          role="list"
          aria-labelledby="missing-heading"
          class="grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          <li
            v-for="kind in song.missing"
            :key="kind"
            data-missing
            :class="[
              'flex min-w-0 flex-col items-start gap-2 rounded-lg border-2 border-dashed p-4 text-foreground',
              lacks[kind].line,
            ]"
          >
            <p class="text-sm font-semibold">{{ kindLabels[kind].name }}</p>
            <p>{{ lacks[kind].says }}</p>
          </li>
        </ul>
      </section>

      <MediaPlayer v-if="playing" :file="playing" @play="play" @close="close" />
    </section>
  </div>
</template>
