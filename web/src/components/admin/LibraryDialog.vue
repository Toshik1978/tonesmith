<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import FolderPicker from './FolderPicker.vue'
import ShareDialog from './ShareDialog.vue'
import TagSelect from './TagSelect.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass, selectClass } from '../ui/field'

type Library = components['schemas']['AdminLibrary']
type Folder = components['schemas']['LibraryFolder']

// LibraryDialog is where an administrator connects a folder of the server, or renames a library. To connect one, they
// first choose the folder and then say how the library is called and who sees it, and for a Calibre library which tag its
// books have. Everyone sees it only once ShareDialog was answered.
const { library, users, reload } = defineProps<{
  // library is the one to rename; without one the dialog connects a folder.
  library: Library | undefined
  // users are those whose library a folder can become.
  users: components['schemas']['AdminUser'][]
  // reload has the page list the libraries again.
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })
// gone says that the library of the dialog is no more, and with it the control that opened the dialog.
const emit = defineEmits<{ gone: [] }>()

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

// everyone is what the select has for a library that is shared; any other value is the id of a user.
const everyone = 'everyone'

const folder = ref<Folder | null>(null)
const name = ref('')
const tag = ref('')
const owner = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)
const asking = ref(false)

const form = ref<HTMLFormElement | null>(null)
const picker = ref<InstanceType<typeof FolderPicker> | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
const tagSelect = ref<InstanceType<typeof TagSelect> | null>(null)
const ownerSelect = ref<HTMLSelectElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
  name: `${id}-name`,
  nameError: `${id}-name-error`,
  owner: `${id}-owner`,
  ownerHint: `${id}-owner-hint`,
  ownerError: `${id}-owner-error`,
}

// Each opening of the dialog is a showing of its own. A refusal that arrives in a later one is not shown in it.
let showing = 0

function clearRefusal() {
  errors.value = {}
  failure.value = ''
}

watch(open, (isOpen) => {
  showing++
  if (!isOpen) {
    return
  }
  folder.value = null
  name.value = library?.name ?? ''
  owner.value = session.user.value?.id ?? ''
  clearRefusal()
})

async function choose(chosen: Folder) {
  folder.value = chosen
  name.value = chosen.path.split('/').at(-1) ?? ''
  tag.value = ''
  clearRefusal()
  await nextTick()
  nameInput.value?.focus()
}

async function chooseAnother() {
  folder.value = null
  await nextTick()
  picker.value?.resume()
}

// refusedField is the first field that was refused and that the page shows.
function refusedField() {
  if (errors.value.name) {
    return nameInput.value
  }
  if (errors.value.tag && folder.value?.calibre) {
    return tagSelect.value
  }

  return errors.value.owner_id ? ownerSelect.value : null
}

async function refuse(answer: PageAnswer<unknown>) {
  // There is nothing left to rename: the list, read anew, is where the administrator carries on.
  if (answer.error?.code === 'not_found') {
    toasts.error(reasonOf(answer))
    open.value = false
    await reload()
    emit('gone')

    return
  }

  errors.value = fieldErrors(answer.error)
  const refused = refusedField()
  if (!refused) {
    failure.value = errors.value.path ?? errors.value.tag ?? reasonOf(answer)

    return
  }
  await focusRefused(
    () => form.value,
    () => refused,
  )
}

// isReady says whether the form can be sent. If not, it says what is missing or asks for the right to share.
function isReady(needsConfirmation: boolean) {
  if (folder.value?.calibre && !tag.value) {
    clearRefusal()
    errors.value = { tag: 'Choose a tag of the books to take.' }
    tagSelect.value?.focus()

    return false
  }

  if (needsConfirmation) {
    clearRefusal()
    // The question names the library.
    if (name.value.trim()) {
      asking.value = true
    } else {
      errors.value = { name: 'Enter a name.' }
      nameInput.value?.focus()
    }

    return false
  }

  return true
}

async function save({ isConfirmed = false } = {}) {
  const isShared = !library && owner.value === everyone
  if (busy.value || !isReady(isShared && !isConfirmed)) {
    return
  }

  busy.value = true
  clearRefusal()
  const mine = showing
  const renamed = library
  const body = { name: name.value }
  const chosen = {
    path: folder.value?.path ?? '',
    ...(folder.value?.calibre && { tag: tag.value }),
  }
  const audience = isShared
    ? { owner_id: null, confirm_right_to_share: true }
    : { owner_id: owner.value }
  const answer: PageAnswer<unknown> = await ask<unknown>(() =>
    renamed
      ? api.PATCH('/api/v1/admin/libraries/{id}', { params: { path: { id: renamed.id } }, body })
      : api.POST('/api/v1/admin/libraries', { body: { ...body, ...audience, ...chosen } }),
  )

  if (answer.response?.ok) {
    toasts.success(
      renamed
        ? 'The library is renamed.'
        : 'The folder is connected. Its first reading starts in a moment; refresh the list to see how it goes.',
    )
    if (mine === showing) {
      open.value = false
    }
    await reload()
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(
      answer,
      renamed ? 'Renaming the library failed.' : 'Connecting the folder failed.',
      { closed: mine !== showing },
    )
  ) {
    await refuse(answer)
  }
  busy.value = false
  if (mine === showing) {
    await focusAfterAction(() => button.value)
  }
}
</script>

<template>
  <DetailDialog
    v-model:open="open"
    :title="library ? `Rename ${library.name}` : 'Connect a folder'"
  >
    <div class="flex max-w-2xl flex-col gap-4">
      <!-- Kept while the form is shown, so that choosing another folder goes on where it was. -->
      <FolderPicker v-if="!library" v-show="!folder" ref="picker" @choose="choose" />

      <form
        v-if="library || folder"
        ref="form"
        class="flex flex-col gap-4"
        novalidate
        @submit.prevent="save()"
      >
        <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ failure }}
        </p>

        <template v-if="folder">
          <p>
            <span class="font-semibold">Folder</span><br />
            <span data-folder class="break-all">{{ folder.path }}</span>
          </p>
          <div>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              @click="chooseAnother"
            >
              Choose another folder
            </button>
          </div>
        </template>

        <div class="flex flex-col gap-1">
          <label :for="ids.name" class="font-semibold"
            >Name<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <input
            :id="ids.name"
            ref="nameInput"
            v-model="name"
            name="name"
            type="text"
            autocomplete="off"
            required
            :class="inputClass"
            :readonly="busy"
            :aria-invalid="errors.name ? 'true' : undefined"
            :aria-describedby="errors.name ? ids.nameError : undefined"
          />
          <p v-if="errors.name" :id="ids.nameError" class="text-destructive">{{ errors.name }}</p>
        </div>

        <TagSelect
          v-if="folder?.calibre"
          :key="folder.path"
          ref="tagSelect"
          v-model="tag"
          :path="folder.path"
          :error="errors.tag"
        />

        <div v-if="!library" class="flex flex-col gap-1">
          <label :for="ids.owner" class="font-semibold"
            >Who sees it<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <p :id="ids.ownerHint" data-hint class="text-sm text-muted-foreground">
            One user, who alone gets to see what is in the folder, or everyone.
          </p>
          <select
            :id="ids.owner"
            ref="ownerSelect"
            v-model="owner"
            name="owner"
            required
            :class="selectClass"
            :aria-invalid="errors.owner_id ? 'true' : undefined"
            :aria-describedby="
              errors.owner_id ? `${ids.ownerError} ${ids.ownerHint}` : ids.ownerHint
            "
          >
            <option v-for="user in users" :key="user.id" :value="user.id">
              {{ user.display_name }} ({{ user.email }})
            </option>
            <option :value="everyone">Everyone on this instance</option>
          </select>
          <p v-if="errors.owner_id" :id="ids.ownerError" class="text-destructive">
            {{ errors.owner_id }}
          </p>
        </div>

        <div class="flex flex-wrap gap-2">
          <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
            {{ library ? 'Save name' : 'Connect folder' }}
          </button>
          <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
            Cancel
          </button>
        </div>
      </form>
    </div>
  </DetailDialog>
  <ShareDialog v-model:open="asking" :name="name" @confirm="save({ isConfirmed: true })" />
</template>
