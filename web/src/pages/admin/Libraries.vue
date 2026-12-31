<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import LibraryDialog from '../../components/admin/LibraryDialog.vue'
import ShareDialog from '../../components/admin/ShareDialog.vue'
import TagSelect from '../../components/admin/TagSelect.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { selectClass } from '../../components/ui/field'

defineOptions({ name: 'AdminLibraries' })

type Library = components['schemas']['AdminLibrary']
type User = components['schemas']['AdminUser']

const api = useApi()
const session = useSession()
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
  new: 'Waiting to be read',
  reading: 'Being read',
  ready: 'Ready',
  unreachable: 'Not reachable',
  no_tagged_books: 'No book has the tag',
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

const labelOf = (user: User) => `${user.display_name} (${user.email})`

function audienceOf(library: Library) {
  if (!library.owner_id) {
    return 'Everyone on this instance'
  }
  const owner = users.value.find((user) => user.id === library.owner_id)

  return owner ? labelOf(owner) : 'Unknown'
}

function sharerOf(library: Library) {
  const sharer = users.value.find((user) => user.id === library.shared_by)

  return sharer ? labelOf(sharer) : 'Deleted user'
}

// Who sees the library of another user is theirs to say, not the administrator's: the server refuses it.
const isOfAnother = (library: Library) =>
  library.owner_id !== null && library.owner_id !== session.user.value?.id

// Only a plain folder of one user can accept files: the server refuses any other.
const canAccept = (library: Library) => library.owner_id !== null && library.tag === null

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

// The question before a library is disconnected, shared or no longer shared, before the tag of its books changes or
// before files may be added, and the button that put it.
type Question = 'disconnect' | 'share' | 'unshare' | 'retag' | 'allow'
const question = ref<Question | null>(null)
const asked = ref<Library | null>(null)
let trigger: HTMLElement | null = null

// isAsking is whether that question is open, for its dialog.
const isAsking = (which: Question) =>
  computed({
    get: () => question.value === which,
    set: (isOpen) => {
      question.value = isOpen ? which : null
    },
  })
const disconnecting = isAsking('disconnect')
const sharing = isAsking('share')
const unsharing = isAsking('unshare')
const retagging = isAsking('retag')
const allowing = isAsking('allow')

function put(which: Question, library: Library, event: Event) {
  trigger = buttonOf(event)
  asked.value = library
  question.value = which
}

// The user whose library a shared one becomes.
const heir = ref('')

function askWhoSeesIt(library: Library, event: Event) {
  heir.value = session.user.value?.id ?? ''
  put(library.owner_id ? 'share' : 'unshare', library, event)
}

// The tag that the books of a Calibre library are to have.
const newTag = ref('')

function askForTheTag(library: Library, event: Event) {
  newTag.value = library.tag ?? ''
  put('retag', library, event)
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

function share(library: Library) {
  const body = { owner_id: null, confirm_right_to_share: true }

  return perform(
    library,
    () => api.PATCH('/api/v1/admin/libraries/{id}', { ...path(library), body }),
    `${library.name} is shared with everyone.`,
    trigger,
  )
}

function unshare(library: Library) {
  const body = { owner_id: heir.value }

  return perform(
    library,
    () => api.PATCH('/api/v1/admin/libraries/{id}', { ...path(library), body }),
    `${library.name} is no longer shared.`,
    trigger,
  )
}

function retag(library: Library) {
  const body = { tag: newTag.value }

  return perform(
    library,
    () => api.PATCH('/api/v1/admin/libraries/{id}', { ...path(library), body }),
    `The tag of ${library.name} is changed. A reading starts in a moment; refresh the list to see how it goes.`,
    trigger,
  )
}

function setAccepting(library: Library, accepts: boolean, button: HTMLElement | null) {
  const body = { accepts_files: accepts }

  return perform(
    library,
    () => api.PATCH('/api/v1/admin/libraries/{id}', { ...path(library), body }),
    accepts
      ? `Files can be added to ${library.name}.`
      : `Files can no longer be added to ${library.name}. Those that were added stay.`,
    button,
  )
}

// Nothing is lost when it ends, so only allowing it asks first.
function changeAccepting(library: Library, event: Event) {
  if (library.accepts_files) {
    return setAccepting(library, false, buttonOf(event))
  }
  put('allow', library, event)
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
      Folders of the server that ToneSmith reads for one user or for everyone, at least once an
      hour. It never changes what is in them, and adds files only where you allow it.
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
            <dt class="font-semibold">Who sees it</dt>
            <dd class="wrap-anywhere">{{ audienceOf(library) }}</dd>
            <template v-if="library.shared_at">
              <dt class="font-semibold">Shared by</dt>
              <dd class="wrap-anywhere">
                {{ sharerOf(library) }}, who confirmed the right to share it on
                <time :datetime="library.shared_at">{{
                  dateTime.format(new Date(library.shared_at))
                }}</time>
              </dd>
            </template>
            <dt class="font-semibold">Folder</dt>
            <dd class="break-all">{{ library.path }}</dd>
            <template v-if="library.tag !== null">
              <dt class="font-semibold">Tag</dt>
              <dd class="wrap-anywhere">{{ library.tag }}</dd>
            </template>
            <template v-if="canAccept(library)">
              <dt class="font-semibold">Adding files</dt>
              <dd>{{ library.accepts_files ? 'Allowed' : 'Not allowed' }}</dd>
            </template>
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
            Some files or folders could not be read. ToneSmith may have no right to read them, or
            they are damaged or locked.
          </p>
          <p v-if="library.state === 'unreachable'" :class="alertVariants({ variant: 'warning' })">
            <template v-if="library.tag !== null">
              The Calibre library cannot be reached: its disk is not mounted, for example, or
              Calibre is writing to it.
            </template>
            <template v-else>
              The folder cannot be reached, for example because its disk is not mounted.
            </template>
            What was found in it is kept.
          </p>
          <p
            v-if="library.state === 'failed' && library.tag !== null"
            :class="alertVariants({ variant: 'warning' })"
          >
            The database of Calibre could not be read. What was found is kept. If it does not work
            at the next reading either, open the library once in Calibre and close it.
          </p>
          <p
            v-if="library.state === 'no_tagged_books'"
            :class="alertVariants({ variant: 'warning' })"
          >
            No book in Calibre has the tag “{{ library.tag }}” any more. Everything that was found
            is kept, with its corrections. If the tag was renamed in Calibre, choose the new name
            with “Change tag”.
          </p>
          <p v-if="isOfAnother(library)" class="text-sm text-muted-foreground">
            It belongs to another user, so you cannot change who sees it. You can disconnect it.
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
              v-if="library.tag !== null"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="askForTheTag(library, $event)"
            >
              Change tag
            </button>
            <button
              v-if="canAccept(library)"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="changeAccepting(library, $event)"
            >
              {{ library.accepts_files ? 'Stop adding files' : 'Allow adding files' }}
            </button>
            <button
              v-if="!isOfAnother(library)"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="askWhoSeesIt(library, $event)"
            >
              {{ library.owner_id ? 'Share with everyone' : 'Stop sharing' }}
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(library)"
              @click="put('disconnect', library, $event)"
            >
              Disconnect
            </button>
          </div>
        </li>
      </ul>
    </template>

    <ConfirmDialog
      v-model:open="disconnecting"
      :title="`Disconnect ${asked?.name ?? ''}?`"
      confirm="Disconnect"
      @confirm="asked && disconnect(asked)"
    >
      <p>
        Its entries are removed, with every correction made to them. This cannot be undone. The
        files in the folder stay as they are.
      </p>
    </ConfirmDialog>
    <ShareDialog
      v-model:open="sharing"
      :name="asked?.name ?? ''"
      is-private
      @confirm="asked && share(asked)"
    />
    <ConfirmDialog
      v-model:open="unsharing"
      :title="`Stop sharing ${asked?.name ?? ''}?`"
      confirm="Stop sharing"
      @confirm="asked && unshare(asked)"
    >
      <div class="flex flex-col gap-4">
        <p>
          It becomes the library of one user, and nobody else finds or opens anything in it any
          more. Every correction made to its entries, and everything that was sorted by hand, is
          removed. This cannot be undone.
        </p>
        <div class="flex flex-col gap-1">
          <label :for="`${id}-heir`" class="font-semibold">Who sees it from now on</label>
          <select :id="`${id}-heir`" v-model="heir" name="heir" :class="selectClass">
            <option v-for="user in users" :key="user.id" :value="user.id">
              {{ labelOf(user) }}
            </option>
          </select>
        </div>
      </div>
    </ConfirmDialog>
    <ConfirmDialog
      v-model:open="retagging"
      :title="`Change the tag of ${asked?.name ?? ''}?`"
      confirm="Change tag"
      :ready="newTag !== '' && newTag !== asked?.tag"
      @confirm="asked && retag(asked)"
    >
      <div class="flex flex-col gap-4">
        <p>
          The library is read anew. Books without the new tag are removed, with every correction
          made to them. This cannot be undone. Nothing changes in Calibre.
        </p>
        <TagSelect v-if="asked" v-model="newTag" :path="asked.path" />
      </div>
    </ConfirmDialog>
    <ConfirmDialog
      v-model:open="allowing"
      :title="`Allow adding files to ${asked?.name ?? ''}?`"
      confirm="Allow adding files"
      consent
      @confirm="asked && setAccepting(asked, true, trigger)"
    >
      <div class="flex flex-col gap-2">
        <p>
          ToneSmith will make new files and folders in this folder. It never changes or deletes one
          that is there.
        </p>
        <p class="wrap-anywhere">
          Only {{ asked ? audienceOf(asked) : '' }} can add files. It ends when somebody else gets
          to see the library.
        </p>
      </div>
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
