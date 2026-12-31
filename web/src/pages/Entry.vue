<script setup lang="ts">
import { type ComponentPublicInstance, computed, onMounted, ref, shallowRef, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import BookCover from '../components/library/BookCover.vue'
import EntryFiles from '../components/library/EntryFiles.vue'
import EntryForm from '../components/library/EntryForm.vue'
import EntryPlaces from '../components/library/EntryPlaces.vue'
import FileRow from '../components/library/FileRow.vue'
import KindLabel from '../components/library/KindLabel.vue'
import { canBeSong, persons } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import MissingFiles from '../components/library/MissingFiles.vue'
import SharedBadge from '../components/library/SharedBadge.vue'
import UnreachableLibrary from '../components/library/UnreachableLibrary.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import AddToSong from '../components/songs/AddToSong.vue'
import SongRow from '../components/songs/SongRow.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { checkboxClass } from '../components/ui/field'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { ask, reasonOf, type PageAnswer } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useGoneRefusal } from '../composables/useGoneRefusal'
import { useMakeSong } from '../composables/useMakeSong'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useToasts } from '../composables/useToasts'
import { useUnsorted } from '../composables/useUnsorted'
import { vUnavailable } from '../directives/unavailable'

defineOptions({ name: 'LibraryEntryPage' })

// The entry whose id is in the address (router.ts). The router keeps the page when it goes from one entry to another.
const props = defineProps<{ id: string }>()

const api = useApi()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()
const unsorted = useUnsorted()

const entry = shallowRef<components['schemas']['LibraryEntry'] | null>(null)
const notFound = ref(false)
const loadError = ref('')

const heading = ref<HTMLElement | null>(null)
const libraryLink = ref<ComponentPublicInstance | null>(null)
const deleteButton = ref<HTMLElement | null>(null)

const address = () => ({ params: { path: { id: props.id } } })

// load fetches the entry of the address. A load that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { data, response } = await ask(() => api.GET('/api/v1/library/entries/{id}', address()))
  if (response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    // An address with something that is no id is refused with 400: there is no entry at it either.
    notFound.value = response?.status === 404 || response?.status === 400
    loadError.value = data || notFound.value ? '' : 'The entry could not be loaded.'
    if (data || notFound.value) {
      entry.value = data ?? null
    }
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(
  load,
  () => heading.value,
  () => libraryLink.value?.$el,
)

const isBook = computed(() => entry.value?.kind === 'book')
const folders = computed(() => entry.value?.folders ?? [])
const severalLibraries = computed(() => new Set(folders.value.map((one) => one.library)).size > 1)

// reading are the files that the book can be read with, each with where it is.
const reading = computed(() =>
  folders.value.flatMap(({ library, path, path_in_library: folder, files }) =>
    files
      .filter((file) => file.reads_book)
      .map((file) => {
        // A missing file says its whole path.
        const parts = [severalLibraries.value && `Library ${library}`, !file.missing && path]

        return { file, folder, place: parts.filter(Boolean).join(' · ') }
      }),
  ),
)
// covered names the files that can have the cover of the book, so that it is loaded anew with others; empty for none.
const covered = computed(() =>
  isBook.value
    ? reading.value
        .filter(({ file }) => !file.missing)
        .map(({ file }) => file.id)
        .join()
    : '',
)
// rest are the other files, by folder.
const rest = computed(() =>
  folders.value
    .map((folder) => ({ ...folder, files: folder.files.filter((file) => !file.reads_book) }))
    .filter(({ files }) => files.length > 0),
)
const restTitle = computed(() => {
  if (isBook.value) {
    return 'What came with it'
  }

  return entry.value?.kind === 'course' ? 'Files' : 'File'
})

const { playing, play, close } = provideFilePlayer(() => heading.value)

// next is the file to go on with after the one in the player: the next one of its folder that plays and is there.
const next = computed(() => {
  for (const { files } of folders.value) {
    const index = files.findIndex((file) => file.id === playing.value?.id)
    if (index >= 0) {
      return files
        .slice(index + 1)
        .find((file) => !file.missing && (file.opens_as === 'audio' || file.opens_as === 'video'))
    }
  }

  return undefined
})

// isMissing says that the entry has files and none of them is there. A book that its user has on paper is there.
const isMissing = computed(() => {
  const files = folders.value.flatMap((folder) => folder.files)
  const isOnPaper = entry.value?.by_hand || (isBook.value && entry.value?.own_paper)

  return !isOnPaper && files.length > 0 && files.every((file) => file.missing)
})

// changes names what was corrected in the entry, for the question before it goes; empty when nothing.
const changes = computed(() => {
  if (!entry.value) {
    return ''
  }
  const { corrected, kind } = entry.value

  return new Intl.ListFormat('en-GB').format(
    corrected.map((field) => `the ${field === 'person' ? persons[kind].toLowerCase() : field}`),
  )
})

// isDecided says that a decision joined something to the entry or made it a book or course, and so goes with it. The one
// that keeps files as single entries makes entries of other kinds. It is about their folder, and stays. Nobody decided
// what was joined by itself.
const isDecided = computed(() => {
  const isMadeAsOne = ['book', 'course'].includes(entry.value?.read.kind ?? '')

  return folders.value.some(({ places }) =>
    places.some(
      ({ decision, makes_entry }) =>
        decision && !decision.automatic && (!makes_entry || isMadeAsOne),
    ),
  )
})

const mayChange = computed(
  () => entry.value && (!entry.value.shared || session.user.value?.is_admin === true),
)

const hasPlaces = computed(() => folders.value.some(({ places }) => places.length > 0))

// reload is for what is no more, such as the entry or a song.
async function reload() {
  await load()
  await focusAfterAction(
    () => heading.value,
    () => libraryLink.value?.$el,
  )
}

const { busy: making, failure: makeFailure, makeSong } = useMakeSong(() => props.id, reload)

// The dialog that adds the entry to a song.
const choosing = ref(false)

// added shows the song that the entry id has now, unless the user went to another entry meanwhile.
async function added(id: string) {
  if (id === props.id) {
    await load()
  }
}

const changing = ref(false)
const asking = ref(false)
const busy = ref(false)
// Why a change was refused, said at the control that asked for it.
const failure = ref<{ at: 'paper' | 'actions'; reason: string } | null>(null)

watch(
  () => props.id,
  () => {
    void close()
    entry.value = null
    notFound.value = false
    loadError.value = ''
    failure.value = null
    choosing.value = false
    changing.value = false
    asking.value = false

    return load()
  },
)

// perform sends one change and has done go on from there when it was accepted. failed is what a toast says did not work
// when the page shows something else by then.
async function perform<T>(
  at: 'paper' | 'actions',
  send: () => Promise<PageAnswer<T>>,
  failed: string,
  done: (data: T | undefined) => unknown,
) {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = null
  const { id } = props
  const answer = await ask(send)
  if (answer.response?.ok) {
    await done(answer.data)
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, failed, { closed: id !== props.id })) {
    if (answer.error?.code === 'not_found') {
      await load()
    } else {
      failure.value = { at, reason: reasonOf(answer) }
      if (answer.error?.code === 'entry_not_changeable') {
        // It is not any more what the page shows: its files came back, for one.
        await load()
      }
    }
  }
  busy.value = false
}

// The box shows what was pressed until the answer comes, and then what the server has.
async function ownPaper(event: Event) {
  const box = event.target as HTMLInputElement
  const { id } = props
  await perform(
    'paper',
    () =>
      api.PATCH('/api/v1/library/entries/{id}', {
        ...address(),
        body: { own_paper: box.checked },
      }),
    'Saving that you own a paper copy failed.',
    (changed) => {
      if (changed && id === props.id) {
        entry.value = changed
      }
    },
  )
  box.checked = entry.value?.own_paper ?? false
  await focusAfterAction(
    () => box,
    () => libraryLink.value?.$el,
  )
}

// isAt says that the user is still on the page of the entry id.
function isAt(id: string) {
  const { name, params } = router.currentRoute.value

  return name === 'library-entry' && params.id === id
}

// leave goes to the Library when the entry id is no more, unless the user went elsewhere meanwhile. Back does not lead
// to a page that is no more.
async function leave(id: string) {
  if (isAt(id)) {
    await router.replace({ name: 'library' })
  }
}

// afterSorting shows what a decision about a folder of the entry id made of it. The entry can be gone with it.
async function afterSorting(id: string) {
  void unsorted.refresh(api)
  const title = entry.value?.title
  if (!isAt(id)) {
    return
  }
  await load()
  if (!notFound.value || !isAt(id)) {
    return
  }

  toasts.info(`${title} is no longer in the Library.`)
  await leave(id)
  await focusAfterAction(() => document.getElementById('library-heading'))
}

async function remove() {
  const { id } = props
  const title = entry.value?.title
  const [doing, done] = isMissing.value ? ['Removing', 'removed'] : ['Deleting', 'deleted']
  await perform(
    'actions',
    () => api.DELETE('/api/v1/library/entries/{id}', address()),
    `${doing} ${title} failed.`,
    async () => {
      toasts.success(`${title} is ${done}.`)
      // Files that were joined to the book can wait to be sorted now.
      void unsorted.refresh(api)
      await leave(id)
    },
  )
  await focusAfterAction(
    () => deleteButton.value,
    () => libraryLink.value?.$el,
    () => heading.value,
    // On the page of the Library, after the deletion.
    () => document.getElementById('library-heading'),
  )
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <EmptyState
      v-if="notFound"
      title="Entry not found"
      description="There is nothing in your Library at this address. It may have been removed."
    >
      <template #action
        ><RouterLink ref="libraryLink" :to="{ name: 'library' }" :class="buttonVariants()"
          >Go to the Library</RouterLink
        ></template
      >
    </EmptyState>
    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!entry && !notFound" text="Loading the entry…" />

    <section
      v-if="entry"
      :key="entry.id"
      aria-labelledby="entry-heading"
      class="flex flex-col gap-6"
    >
      <div class="flex items-start gap-4">
        <div class="flex min-w-0 flex-1 flex-col items-start gap-2">
          <div class="flex flex-wrap items-center gap-1">
            <KindLabel :kind="entry.kind" />
            <SharedBadge v-if="entry.shared" />
          </div>
          <h2 id="entry-heading" ref="heading" tabindex="-1" class="title-page">
            {{ entry.title }}
          </h2>
          <p v-if="entry.person" class="wrap-anywhere">{{ entry.person }}</p>
          <p v-if="entry.guessed" class="text-sm text-muted-foreground">Guessed from the name</p>
        </div>
        <BookCover v-if="covered" :id="entry.id" :key="covered" />
      </div>
      <MissingFiles v-if="isMissing" :folders="folders" :libraries="severalLibraries">
        <template v-if="mayChange">
          <p
            v-if="failure?.at === 'actions'"
            role="alert"
            :class="alertVariants({ variant: 'destructive' })"
          >
            {{ failure.reason }}
          </p>
          <button
            ref="deleteButton"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="asking = true"
          >
            Remove from the Library
          </button>
        </template>
      </MissingFiles>
      <p v-if="entry.description" data-description class="whitespace-pre-line wrap-anywhere">
        {{ entry.description }}
      </p>

      <!-- Two libraries can have one name, so a library has no key but its place. -->
      <UnreachableLibrary
        v-for="(library, index) in entry.unreachable_libraries"
        :key="index"
        :library="library"
      />

      <section v-if="isBook" aria-labelledby="reading-heading" class="flex flex-col gap-3">
        <h3 id="reading-heading" class="title-section">How to read it</h3>
        <ul role="list" aria-labelledby="reading-heading" class="rounded-lg border border-border">
          <li v-if="entry.paper" class="border-b border-border px-4 py-2 last:border-b-0">
            On paper
          </li>
          <FileRow
            v-for="{ file, folder, place } in reading"
            :key="file.id"
            :file="file"
            :folder="folder"
            :place="place"
          />
        </ul>
        <!-- A book without a file to read is one on paper, whatever its user says. -->
        <template v-if="mayChange && reading.length">
          <p
            v-if="failure?.at === 'paper'"
            role="alert"
            :class="alertVariants({ variant: 'destructive' })"
          >
            {{ failure.reason }}
          </p>
          <div class="flex flex-col items-start">
            <label class="flex min-h-11 cursor-pointer items-center gap-2">
              <input
                v-unavailable="busy"
                type="checkbox"
                :class="checkboxClass"
                :checked="entry.own_paper"
                :aria-describedby="entry.shared ? 'own-paper-hint' : undefined"
                @change="ownPaper"
              />
              I own a paper copy
            </label>
            <p
              v-if="entry.shared"
              id="own-paper-hint"
              data-hint
              class="ps-7 text-sm text-muted-foreground"
            >
              Everyone sees this change.
            </p>
          </div>
        </template>
      </section>

      <section v-if="rest.length" aria-labelledby="files-heading" class="flex flex-col gap-3">
        <h3 id="files-heading" class="title-section">{{ restTitle }}</h3>
        <EntryFiles :folders="rest" :libraries="severalLibraries" labelledby="files-heading" />
      </section>

      <section aria-labelledby="songs-of-entry" class="flex flex-col gap-3">
        <h3 id="songs-of-entry" class="title-section">Songs</h3>
        <ul
          v-if="entry.songs.length"
          role="list"
          aria-labelledby="songs-of-entry"
          class="rounded-lg border border-border"
        >
          <SongRow v-for="song in entry.songs" :key="song.id" :song="song" />
        </ul>
        <p v-else>It is in none of your songs yet.</p>
        <p
          v-if="makeFailure.reason && !entry.songs.length"
          role="alert"
          :class="alertVariants({ variant: 'destructive' })"
        >
          {{ makeFailure.reason }}
        </p>
        <div class="flex flex-wrap gap-2">
          <button
            v-if="!entry.songs.length && canBeSong(entry.kind)"
            v-unavailable="making"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="makeSong(entry, $event.currentTarget as HTMLElement)"
          >
            Make it a song
          </button>
          <button
            v-unavailable="making"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="choosing = true"
          >
            Add to a song
          </button>
        </div>
      </section>

      <EntryPlaces
        v-if="mayChange && hasPlaces"
        :entry="entry"
        :libraries="severalLibraries"
        :reload="afterSorting"
      />

      <template v-if="mayChange">
        <p
          v-if="failure?.at === 'actions' && !isMissing"
          role="alert"
          :class="alertVariants({ variant: 'destructive' })"
        >
          {{ failure.reason }}
        </p>
        <div class="flex flex-wrap gap-2">
          <button
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="changing = true"
          >
            Change
          </button>
          <button
            v-if="entry.by_hand"
            ref="deleteButton"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="asking = true"
          >
            Delete
          </button>
        </div>
      </template>

      <MediaPlayer v-if="playing" :file="playing" :next="next" @play="play" @close="close" />
    </section>

    <!-- Outside the section: the form still says that its entry is gone when the section goes with it. -->
    <EntryForm
      v-model:open="changing"
      :entry="entry ?? undefined"
      :reload="load"
      @gone="focusAfterAction(() => libraryLink?.$el)"
    />
    <AddToSong
      v-if="entry"
      v-model:open="choosing"
      :entry="entry"
      :has="entry.songs.map((song) => song.id)"
      @saved="added"
      @gone="reload"
    />
    <ConfirmDialog
      v-model:open="asking"
      :title="`${isMissing ? 'Remove' : 'Delete'} ${entry?.title ?? ''}?`"
      :confirm="isMissing ? 'Remove from the Library' : 'Delete this book'"
      @confirm="remove"
    >
      <div class="flex flex-col gap-2">
        <p v-if="entry?.by_hand">
          The book goes from the Library, with its title, author and description. This cannot be
          undone. No files are deleted: those in your folders stay as they are.
        </p>
        <p v-else>
          {{
            entry?.shared
              ? 'The entry goes from the Library for every user, and nothing changes in the folders on the server.'
              : 'The entry goes from the Library, and nothing changes in your folders.'
          }}
          If its files come back, they are read as new ones.
        </p>
        <p v-if="changes">
          {{ entry?.shared ? 'What was changed in it' : 'What you changed' }} goes with it, and
          cannot be brought back: {{ changes }}.
        </p>
        <p v-if="isDecided">
          {{ entry?.shared ? 'What was decided' : 'What you decided' }} about its folders or files
          goes with it{{
            entry?.by_hand ? ', and what was joined to it is separated from it' : ''
          }}.
        </p>
      </div>
    </ConfirmDialog>
  </div>
</template>
