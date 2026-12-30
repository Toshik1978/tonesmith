<script setup lang="ts">
import { type ComponentPublicInstance, computed, onMounted, ref, shallowRef, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import type { components } from '../api/schema'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import EntryFiles from '../components/library/EntryFiles.vue'
import EntryForm from '../components/library/EntryForm.vue'
import EntryPlaces from '../components/library/EntryPlaces.vue'
import FileRow from '../components/library/FileRow.vue'
import KindLabel from '../components/library/KindLabel.vue'
import { notesOf } from '../components/library/kinds'
import MediaPlayer from '../components/library/MediaPlayer.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { checkboxClass } from '../components/ui/field'
import { focusAfterAction } from '../composables/focusAfterAction'
import { latestLoad } from '../composables/latestLoad'
import { ask, reasonOf, type PageAnswer } from '../composables/pageRequest'
import { provideFilePlayer } from '../composables/useFilePlayer'
import { useGoneRefusal } from '../composables/useGoneRefusal'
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
  folders.value.flatMap(({ library, path, files }) => {
    const place = [severalLibraries.value && `Library ${library}`, path].filter(Boolean).join(' · ')

    return files.filter((file) => file.reads_book).map((file) => ({ file, place }))
  }),
)
// rest are the other files, by folder.
const rest = computed(() =>
  folders.value
    .map((folder) => ({ ...folder, files: folder.files.filter((file) => !file.reads_book) }))
    .filter(({ files }) => files.length > 0),
)
const restTitle = computed(() =>
  isBook.value ? 'What came with it' : entry.value?.kind === 'course' ? 'Files' : 'File',
)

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

const mayChange = computed(
  () => entry.value && (!entry.value.shared || session.user.value?.is_admin === true),
)

const hasPlaces = computed(() => folders.value.some(({ places }) => places.length > 0))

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
  await perform(
    'actions',
    () => api.DELETE('/api/v1/library/entries/{id}', address()),
    `Deleting ${title} failed.`,
    async () => {
      toasts.success(`${title} is deleted.`)
      // Files that were joined to the book can wait to be sorted now.
      void unsorted.refresh(api)
      await leave(id)
    },
  )
  await focusAfterAction(
    () => deleteButton.value,
    () => libraryLink.value?.$el,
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
      <div class="flex flex-col items-start gap-2">
        <KindLabel :kind="entry.kind" />
        <h2 id="entry-heading" ref="heading" tabindex="-1" class="title-page">{{ entry.title }}</h2>
        <p v-if="entry.person" class="wrap-anywhere">{{ entry.person }}</p>
        <p v-if="notesOf(entry)" class="text-sm text-muted-foreground">{{ notesOf(entry) }}</p>
      </div>
      <p v-if="entry.description" data-description class="whitespace-pre-line wrap-anywhere">
        {{ entry.description }}
      </p>

      <section v-if="isBook" aria-labelledby="reading-heading" class="flex flex-col gap-3">
        <h3 id="reading-heading" class="title-section">How to read it</h3>
        <ul role="list" aria-labelledby="reading-heading" class="rounded-lg border border-border">
          <li v-if="entry.paper" class="border-b border-border px-4 py-2 last:border-b-0">
            On paper
          </li>
          <FileRow v-for="{ file, place } in reading" :key="file.id" :file="file" :place="place" />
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
          <label class="flex min-h-11 cursor-pointer items-center gap-2 self-start">
            <input
              v-unavailable="busy"
              type="checkbox"
              :class="checkboxClass"
              :checked="entry.own_paper"
              @change="ownPaper"
            />
            I own a paper copy
          </label>
        </template>
      </section>

      <section v-if="rest.length" aria-labelledby="files-heading" class="flex flex-col gap-3">
        <h3 id="files-heading" class="title-section">{{ restTitle }}</h3>
        <EntryFiles :folders="rest" :libraries="severalLibraries" labelledby="files-heading" />
      </section>

      <EntryPlaces
        v-if="mayChange && hasPlaces"
        :entry="entry"
        :libraries="severalLibraries"
        :reload="afterSorting"
      />

      <template v-if="mayChange">
        <p
          v-if="failure?.at === 'actions'"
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
    <ConfirmDialog
      v-model:open="asking"
      :title="`Delete ${entry?.title ?? ''}?`"
      confirm="Delete this book"
      @confirm="remove"
    >
      <p>
        The book goes from the Library, with its title, author and description. This cannot be
        undone. No files are deleted: those in your folders stay as they are.
      </p>
    </ConfirmDialog>
  </div>
</template>
