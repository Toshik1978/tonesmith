<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import { createPasskey, maxPasskeyName, passkeysSupported } from '../../api/passkeys'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import ConfirmDialog from '../ConfirmDialog.vue'
import RecentSignInHint from '../RecentSignInHint.vue'
import SignInAgain from '../SignInAgain.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'

type Passkey = components['schemas']['Passkey']

// PasskeysSection lists the user's passkeys and adds, renames and removes them. The device makes a passkey; the server
// checks it and keeps it under the name the user gave.
const { passkeys, available, reload } = defineProps<{
  passkeys: Passkey[]
  // available is whether the instance can have passkeys.
  available: boolean
  // reload has the page ask the server again how the account is protected.
  reload: () => Promise<void>
}>()

// The changes, in the words of SignInAgain.vue and of a refusal that arrives after the page was left.
const changes = {
  add: { action: 'Adding a passkey', next: 'add it', failed: 'Adding the passkey failed.' },
  rename: {
    action: 'Renaming a passkey',
    next: 'rename it',
    failed: 'Renaming the passkey failed.',
  },
  remove: {
    action: 'Removing a passkey',
    next: 'remove it',
    failed: 'Removing the passkey failed.',
  },
}
type Change = keyof typeof changes

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const supported = passkeysSupported()

const name = ref('')
const nameError = ref('')
const renaming = ref<string | null>(null)
const newName = ref('')
const newNameError = ref('')
const removing = ref<Passkey | null>(null)
const asking = ref(false)
const busy = ref(false)
// Set while the dialog of the browser is open, which the page says, as it takes as long as the user does.
const waiting = ref(false)
const failure = ref('')
const tooOld = ref<(typeof changes)[Change] | null>(null)

const heading = ref<HTMLElement | null>(null)
const addForm = ref<HTMLFormElement | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
// Inside the list, where a ref is an array.
const list = ref<HTMLElement | null>(null)
const ids = {
  heading: useId(),
  name: useId(),
  nameError: useId(),
  newName: useId(),
  newNameError: useId(),
  row: useId(),
}

const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

// Leaving the page closes the dialog of the browser, which would otherwise stay over the next one.
const left = new AbortController()
onBeforeUnmount(() => left.abort())

// What is wrong with a name before anything is asked for: the device makes a passkey before the server sees its name,
// and one that the server then refuses would stay on the device for nothing.
function refusedName(given: string): string {
  if (given === '') {
    return 'Give the passkey a name.'
  }

  return [...given].length > maxPasskeyName
    ? `Use a name of at most ${maxPasskeyName} characters.`
    : ''
}

const newNameInput = () => list.value?.querySelector<HTMLInputElement>('input') ?? null
const renameButton = (id: string) =>
  list.value?.querySelector<HTMLButtonElement>(`[data-rename="${id}"]`)

// refuse says why a change did not work.
async function refuse(change: Change, answer: PageAnswer<unknown>) {
  if (answer.response?.status === 401) {
    await sessionEnded()

    return
  }
  if (toldElsewhere(answer, changes[change].failed)) {
    return
  }

  const ofName = fieldErrors(answer.error).name
  if (answer.error?.code === 'reconfirmation_required') {
    tooOld.value = changes[change]
  } else if (ofName && change === 'add') {
    nameError.value = ofName
    await focusRefused(
      () => addForm.value,
      () => nameInput.value,
    )
  } else if (ofName) {
    newNameError.value = ofName
    await focusRefused(() => list.value, newNameInput)
  } else {
    failure.value = reasonOf(answer)
    // The list shows what is there no more.
    if (answer.error?.code === 'not_found') {
      renaming.value = null
      await reload()
    }
  }
}

// changed brings the page up to date after a change: whether the account has a passkey decides what the user is told
// about signing out, and the list is the server's.
async function changed() {
  await session.checkSignInAgain()
  await reload()
}

// begin starts one change at a time, without what the last one left.
function begin(): boolean {
  if (busy.value) {
    return false
  }

  busy.value = true
  failure.value = nameError.value = newNameError.value = ''
  tooOld.value = null

  return true
}

async function add() {
  const given = name.value.trim()
  if (!begin()) {
    return
  }

  nameError.value = refusedName(given)
  if (nameError.value) {
    await focusRefused(
      () => addForm.value,
      () => nameInput.value,
    )
  } else {
    await make(given)
  }
  busy.value = false
  await focusAfterAction(() => heading.value)
}

// make has the device make a passkey and adds it under the name given.
async function make(given: string) {
  waiting.value = true
  const made = await createPasskey(api, left.signal)
  waiting.value = false

  if (made === 'cancelled') {
    return
  }
  if (typeof made === 'string') {
    failure.value =
      made === 'exists'
        ? 'This device has a passkey of your account already.'
        : 'The passkey could not be made. Try again.'

    return
  }

  const credential = made.data
  if (!credential) {
    await refuse('add', made)

    return
  }

  const answer = await ask(() =>
    api.POST('/api/v1/me/passkeys', { body: { ...credential, name: given } }),
  )
  if (!answer.response?.ok) {
    await refuse('add', answer)

    return
  }

  name.value = ''
  toasts.success(`The passkey ${given} is added.`)
  await changed()
}

async function startRename(passkey: Passkey) {
  if (busy.value) {
    return
  }

  renaming.value = passkey.id
  newName.value = passkey.name
  newNameError.value = ''
  await nextTick()
  newNameInput()?.focus()
}

async function cancelRename(id: string) {
  renaming.value = null
  await nextTick()
  renameButton(id)?.focus()
}

async function rename(id: string) {
  const given = newName.value.trim()
  if (!begin()) {
    return
  }

  newNameError.value = refusedName(given)
  if (newNameError.value) {
    await focusRefused(() => list.value, newNameInput)
  } else {
    const answer = await ask(() =>
      api.PATCH('/api/v1/me/passkeys/{id}', { params: { path: { id } }, body: { name: given } }),
    )
    if (answer.response?.ok) {
      await reload()
      renaming.value = null
    } else {
      await refuse('rename', answer)
    }
  }
  busy.value = false
  await focusAfterAction(
    () => renameButton(id),
    () => heading.value,
  )
}

function askRemoval(passkey: Passkey) {
  if (busy.value) {
    return
  }

  removing.value = passkey
  asking.value = true
}

async function remove() {
  const passkey = removing.value
  if (!passkey || !begin()) {
    return
  }

  const answer = await ask(() =>
    api.DELETE('/api/v1/me/passkeys/{id}', { params: { path: { id: passkey.id } } }),
  )
  if (answer.response?.ok) {
    toasts.success(`The passkey ${passkey.name} is removed.`)
    await changed()
  } else {
    await refuse('remove', answer)
  }
  busy.value = false
  await focusAfterAction(() => heading.value)
}
</script>

<template>
  <section :aria-labelledby="ids.heading" class="flex flex-col gap-3">
    <h4 :id="ids.heading" ref="heading" tabindex="-1" class="title-sub">Passkeys</h4>

    <SignInAgain v-if="tooOld" :action="tooOld.action" :next="tooOld.next" />
    <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failure }}
    </p>

    <p>
      A passkey signs you in with your fingerprint, face or PIN, without an email address, a
      password or a code.
    </p>

    <p v-if="passkeys.length === 0">You have no passkey yet.</p>
    <div v-else ref="list">
      <ul role="list" class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2">
        <li
          v-for="passkey in passkeys"
          :key="passkey.id"
          class="flex flex-col gap-2 rounded-lg border border-border p-4"
        >
          <p :id="`${ids.row}-${passkey.id}`" data-name class="font-semibold break-words">
            {{ passkey.name }}
          </p>
          <p class="text-sm text-muted-foreground">
            Added
            <time :datetime="passkey.created_at">{{
              date.format(new Date(passkey.created_at))
            }}</time>.
            <template v-if="passkey.last_used_at">
              Last used
              <time :datetime="passkey.last_used_at">{{
                date.format(new Date(passkey.last_used_at))
              }}</time>.
            </template>
            <template v-else>Never used.</template>
          </p>

          <form
            v-if="renaming === passkey.id"
            class="flex flex-col gap-2"
            novalidate
            @submit.prevent="rename(passkey.id)"
          >
            <div class="flex flex-col gap-1">
              <label :for="ids.newName" class="font-semibold"
                >New name<span aria-hidden="true" class="font-normal"> (required)</span></label
              >
              <input
                :id="ids.newName"
                v-model="newName"
                name="new_passkey_name"
                type="text"
                autocomplete="off"
                required
                :class="inputClass"
                :readonly="busy"
                :aria-invalid="newNameError ? 'true' : undefined"
                :aria-describedby="newNameError ? ids.newNameError : undefined"
              />
              <p v-if="newNameError" :id="ids.newNameError" class="text-destructive">
                {{ newNameError }}
              </p>
            </div>
            <div class="flex flex-wrap gap-2">
              <button v-unavailable="busy" type="submit" :class="buttonVariants()">
                Save name
              </button>
              <button
                type="button"
                :class="buttonVariants({ variant: 'ghost' })"
                @click="cancelRename(passkey.id)"
              >
                Cancel
              </button>
            </div>
          </form>
          <div v-else class="flex flex-wrap gap-2">
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :data-rename="passkey.id"
              :aria-describedby="`${ids.row}-${passkey.id}`"
              @click="startRename(passkey)"
            >
              Rename
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="`${ids.row}-${passkey.id}`"
              @click="askRemoval(passkey)"
            >
              Remove
            </button>
          </div>
        </li>
      </ul>
    </div>

    <RecentSignInHint
      v-if="(available && supported) || passkeys.length > 0"
      action="Adding or removing a passkey"
    />

    <form
      v-if="available && supported"
      ref="addForm"
      class="flex flex-col gap-3"
      novalidate
      @submit.prevent="add"
    >
      <div class="flex flex-col gap-1">
        <label :for="ids.name" class="font-semibold"
          >Name of the new passkey<span aria-hidden="true" class="font-normal">
            (required)</span
          ></label
        >
        <input
          :id="ids.name"
          ref="nameInput"
          v-model="name"
          name="passkey_name"
          type="text"
          autocomplete="off"
          required
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="nameError ? 'true' : undefined"
          :aria-describedby="nameError ? ids.nameError : undefined"
        />
        <p v-if="nameError" :id="ids.nameError" class="text-destructive">{{ nameError }}</p>
      </div>
      <div>
        <button v-unavailable="busy" type="submit" :class="buttonVariants()">Add a passkey</button>
      </div>
    </form>
    <p v-else-if="!available">This instance cannot use passkeys: it needs a domain name.</p>
    <p v-else>This browser cannot use passkeys.</p>
    <p role="status" class="text-sm text-muted-foreground">
      {{ waiting ? 'Waiting for your device…' : '' }}
    </p>

    <ConfirmDialog
      v-model:open="asking"
      :title="`Remove the passkey ${removing?.name}?`"
      confirm="Remove"
      @confirm="remove"
    >
      It no longer signs you in, and your other sessions end. Your device may still offer it until
      you delete it there.
    </ConfirmDialog>
  </section>
</template>
