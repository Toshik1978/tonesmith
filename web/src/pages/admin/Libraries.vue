<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import LibraryDialog from '../../components/admin/LibraryDialog.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'

defineOptions({ name: 'AdminLibraries' })

type Library = components['schemas']['AdminLibrary']
type User = components['schemas']['AdminUser']

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

// null until the first answer, which is not the same as none.
const libraries = ref<Library[] | null>(null)
const users = ref<User[]>([])
const loadError = ref('')
// Another try cannot help against a refusal.
const refused = ref(false)

const heading = ref<HTMLElement | null>(null)
const id = useId()
const titleId = (library: Library) => `${id}-${library.id}`

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const count = new Intl.NumberFormat()

const states: Record<Library['state'], string> = {
  new: 'Waiting for its first reading',
  reading: 'Being read',
  ready: 'Ready',
  unreachable: 'Not reachable',
  failed: 'The last reading failed',
}

// load fetches the libraries, and the users, who say whose they are. A load that a newer one overtook changes nothing
// (latestLoad).
const load = latestLoad(async () => {
  const [listed, accounts] = await Promise.all([
    ask(() => api.GET('/api/v1/admin/libraries')),
    ask(() => api.GET('/api/v1/admin/users')),
  ])
  if (listed.data && accounts.data) {
    return () => {
      libraries.value = listed.data!
      users.value = accounts.data!.users
      loadError.value = ''
    }
  }

  const failed = listed.data ? accounts : listed
  if (failed.response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    refused.value = failed.response?.status === 403
    loadError.value = refused.value ? reasonOf(failed) : 'The libraries could not be loaded.'
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

function ownerOf(library: Library) {
  const owner = users.value.find((user) => user.id === library.owner_id)

  return owner ? `${owner.display_name} (${owner.email})` : 'Unknown'
}

function buttonOf(event: Event) {
  return event.currentTarget as HTMLElement
}

// The dialog connects a folder when selectedId names no library.
const selectedId = ref('')
const dialogOpen = ref(false)
const selected = computed(() => libraries.value?.find((item) => item.id === selectedId.value))

function edit(library?: Library) {
  selectedId.value = library?.id ?? ''
  dialogOpen.value = true
}

const busy = ref(false)
// What the server refused to do with a library, said at that library.
const failure = ref<{ id: string; reason: string } | null>(null)

// The question before a library is disconnected, and the button that put it.
const asking = ref(false)
const leaving = ref<Library | null>(null)
let trigger: HTMLElement | null = null

function askToDisconnect(library: Library, event: Event) {
  trigger = buttonOf(event)
  leaving.value = library
  asking.value = true
}

// perform sends one change of a library and says how it went. The focus goes back to button, or to the heading when
// that is gone.
async function perform(
  library: Library,
  send: () => Promise<PageAnswer<unknown>>,
  done: string,
  button: HTMLElement | null,
) {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = null
  const answer = await ask(send)
  if (answer.response?.status === 401) {
    busy.value = false
    await sessionEnded()

    return
  }

  const accepted = answer.response?.ok === true
  if (accepted) {
    toasts.success(done)
  } else if (toldElsewhere(answer, `Changing ${library.name} failed.`)) {
    busy.value = false

    return
  }
  await load()
  if (!accepted) {
    if (libraries.value?.some((item) => item.id === library.id)) {
      failure.value = { id: library.id, reason: reasonOf(answer) }
    } else {
      toasts.error(reasonOf(answer))
    }
  }
  busy.value = false
  await focusAfterAction(
    () => button,
    () => heading.value,
  )
}

const path = (library: Library) => ({ params: { path: { id: library.id } } })

function read(library: Library, event: Event) {
  return perform(
    library,
    () => api.POST('/api/v1/admin/libraries/{id}/read', path(library)),
    `A reading of ${library.name} is asked for. Refresh the list to see how it goes.`,
    buttonOf(event),
  )
}

function disconnect(library: Library) {
  return perform(
    library,
    () => api.DELETE('/api/v1/admin/libraries/{id}', path(library)),
    `${library.name} is disconnected.`,
    trigger,
  )
}
</script>

<template>
  <section aria-labelledby="libraries-heading" class="flex flex-col gap-4">
    <h3 id="libraries-heading" ref="heading" tabindex="-1" class="title-section">Libraries</h3>
    <p>
      Folders of the server that ToneSmith reads for a user, at least once an hour. It never changes
      what is in them.
    </p>

    <LoadFailure
      v-if="loadError"
      :message="loadError"
      :retry="!refused"
      :busy="retrying"
      @retry="retry"
    />
    <LoadingMessage v-if="!libraries && !loadError" text="Loading the libraries…" />

    <template v-if="libraries">
      <div class="flex flex-wrap gap-2">
        <button type="button" :class="buttonVariants()" @click="edit()">Connect a folder</button>
        <button
          v-unavailable="retrying"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="retry(buttonOf($event))"
        >
          Refresh
        </button>
      </div>

      <EmptyState
        v-if="libraries.length === 0"
        :level="4"
        title="No library yet"
        description="Connect a folder, and ToneSmith reads what is in it."
      />
      <ul
        v-else
        role="list"
        aria-labelledby="libraries-heading"
        class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
      >
        <li
          v-for="library in libraries"
          :key="library.id"
          class="flex flex-col gap-2 rounded-lg border border-border p-4"
        >
          <h4 :id="titleId(library)" class="title-sub">{{ library.name }}</h4>
          <p
            v-if="failure?.id === library.id"
            role="alert"
            :class="alertVariants({ variant: 'destructive' })"
          >
            {{ failure.reason }}
          </p>
          <dl
            class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
          >
            <dt class="font-semibold">User</dt>
            <dd class="wrap-anywhere">{{ ownerOf(library) }}</dd>
            <dt class="font-semibold">Folder</dt>
            <dd class="break-all">{{ library.path }}</dd>
            <dt class="font-semibold">State</dt>
            <dd>{{ states[library.state] }}</dd>
            <dt class="font-semibold">Last good reading</dt>
            <dd>
              <time v-if="library.last_read_at" :datetime="library.last_read_at">{{
                dateTime.format(new Date(library.last_read_at))
              }}</time>
              <template v-else>None yet</template>
            </dd>
            <dt class="font-semibold">Files</dt>
            <dd>{{ count.format(library.files) }}</dd>
            <dt class="font-semibold">Could not be read</dt>
            <dd>{{ count.format(library.unreadable_files) }}</dd>
          </dl>
          <p v-if="library.unreadable_files > 0">
            Some files or folders could not be read. ToneSmith may have no right to read them.
          </p>
          <p v-if="library.state === 'unreachable'" :class="alertVariants({ variant: 'warning' })">
            The folder cannot be reached, for example because its disk is not mounted. What was
            found in it is kept.
          </p>
          <div class="flex flex-wrap gap-2">
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="read(library, $event)"
            >
              Read now
            </button>
            <button
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="edit(library)"
            >
              Rename
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="askToDisconnect(library, $event)"
            >
              Disconnect
            </button>
          </div>
        </li>
      </ul>
    </template>

    <ConfirmDialog
      v-model:open="asking"
      :title="`Disconnect ${leaving?.name ?? ''}?`"
      confirm="Disconnect"
      @confirm="leaving && disconnect(leaving)"
    >
      <p>
        Its entries are removed, with every correction made to them. This cannot be undone. The
        files in the folder stay as they are.
      </p>
    </ConfirmDialog>
    <LibraryDialog
      v-model:open="dialogOpen"
      :library="selected"
      :users="users"
      :reload="load"
      @gone="focusAfterAction(() => heading)"
    />
  </section>
</template>
