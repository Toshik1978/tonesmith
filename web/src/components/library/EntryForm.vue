<script setup lang="ts">
import { computed, nextTick, ref, useId, watch, type Ref } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass, selectClass, textareaClass } from '../ui/field'
import { entryKinds, kindLabels, persons, type EntryKind } from './kinds'
import WhatFilesSay from './WhatFilesSay.vue'

type Entry = components['schemas']['LibraryEntry']

// EntryForm is the dialog where a user adds a book that they have on paper, changes one that they added, or corrects what
// was read of any other entry. A correction is kept apart from what was read, which it shows, with a way back to it.
const { entry = undefined, reload } = defineProps<{
  // entry is the one to change; without one the dialog adds a book.
  entry?: Entry
  // reload has the page load again what it shows.
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })
// gone says that the entry of the dialog is no more, and with it the control that opened the dialog.
const emit = defineEmits<{ gone: [] }>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const kind = ref<EntryKind>('book')
const title = ref('')
const person = ref('')
const description = ref('')
const fields = { kind, title, person, description }
type Field = keyof typeof fields

// What was read of the entry; none of a book that was added by hand, as its user wrote it.
const read = computed(() => (entry && !entry.by_hand ? entry.read : null))

// An entry with several files is a book or a course, unless it is something else already.
const kinds = computed(() => {
  const files = entry?.folders.reduce((count, folder) => count + folder.files.length, 0) ?? 0

  return files > 1
    ? entryKinds.filter((one) => one === 'book' || one === 'course' || one === entry?.kind)
    : entryKinds
})

// isOffered says that a field is corrected and does not show what was read.
const isOffered = (field: Field) =>
  read.value !== null &&
  entry!.corrected.includes(field) &&
  fields[field].value !== read.value[field] &&
  (field !== 'kind' || kinds.value.includes(read.value.kind))
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)

const form = ref<HTMLFormElement | null>(null)
const kindSelect = ref<HTMLSelectElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)
const personInput = ref<HTMLInputElement | null>(null)
const descriptionInput = ref<HTMLTextAreaElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
  kind: `${id}-kind`,
  title: `${id}-title`,
  titleError: `${id}-title-error`,
  person: `${id}-person`,
  personError: `${id}-person-error`,
  description: `${id}-description`,
  descriptionHint: `${id}-description-hint`,
  descriptionError: `${id}-description-error`,
}

// Each opening of the dialog is a showing of its own. A refusal that arrives in a later one is not shown in it.
let showing = 0

function clearRefusal() {
  errors.value = {}
  failure.value = ''
}

watch(open, async (isOpen) => {
  showing++
  if (!isOpen) {
    return
  }
  kind.value = entry?.kind ?? 'book'
  title.value = entry?.title ?? ''
  person.value = entry?.person ?? ''
  description.value = entry?.description ?? ''
  clearRefusal()
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  const first = kindSelect.value ?? titleInput.value
  first?.focus()
})

// takeRead puts what was read into a field. Saving the form then takes the correction back.
function takeRead(field: Field) {
  if (!read.value) {
    return
  }
  const inputs = {
    kind: kindSelect,
    title: titleInput,
    person: personInput,
    description: descriptionInput,
  }
  ;(fields[field] as Ref<string>).value = read.value[field]
  inputs[field].value?.focus()
}

// changesOf are the fields that differ from what the entry shows; null takes a correction back.
function changesOf(shown: Entry): components['schemas']['LibraryEntryUpdate'] {
  const changed = (Object.keys(fields) as Field[]).filter(
    (field) => fields[field].value !== shown[field],
  )

  return Object.fromEntries(
    changed.map((field) => [
      field,
      shown.corrected.includes(field) && fields[field].value === shown.read[field]
        ? null
        : fields[field].value,
    ]),
  )
}

// refusedField is the first field that was refused.
function refusedField() {
  if (errors.value.title) {
    return titleInput.value
  }
  if (errors.value.person) {
    return personInput.value
  }

  return errors.value.description ? descriptionInput.value : null
}

async function refuse(answer: PageAnswer<unknown>) {
  // There is nothing left to change: what the page shows, loaded anew, is where the user carries on.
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
    failure.value = reasonOf(answer)

    return
  }
  await focusRefused(
    () => form.value,
    () => refused,
  )
}

async function save() {
  if (busy.value) {
    return
  }

  const changed = entry
  const texts = { title: title.value, person: person.value, description: description.value }
  const changes = changed && read.value ? changesOf(changed) : texts
  if (Object.keys(changes).length === 0) {
    open.value = false

    return
  }

  busy.value = true
  clearRefusal()
  const mine = showing
  const what = !changed || changed.by_hand ? 'book' : 'entry'
  const answer: PageAnswer<unknown> = await ask<unknown>(() =>
    changed
      ? api.PATCH('/api/v1/library/entries/{id}', {
          params: { path: { id: changed.id } },
          body: changes,
        })
      : api.POST('/api/v1/library/entries', { body: texts }),
  )

  if (answer.response?.ok) {
    toasts.success(`The ${what} is ${changed ? 'changed' : 'added'}.`)
    if (mine === showing) {
      open.value = false
    }
    await reload()
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, `${changed ? 'Changing' : 'Adding'} the ${what} failed.`, {
      closed: mine !== showing,
    })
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
  <DetailDialog v-model:open="open" :title="entry ? `Change ${entry.title}` : 'Add a paper book'">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>

      <p v-if="read" class="text-sm text-muted-foreground">
        What you change here is kept in ToneSmith. The files on the server are never changed.
      </p>
      <p v-if="entry?.shared">Everyone sees this change.</p>
      <div v-if="read" class="flex flex-col gap-1">
        <label :for="ids.kind" class="font-semibold">Kind</label>
        <select
          :id="ids.kind"
          ref="kindSelect"
          v-model="kind"
          name="kind"
          :class="selectClass"
          :disabled="busy"
        >
          <option v-for="one in kinds" :key="one" :value="one">{{ kindLabels[one].name }}</option>
        </select>
        <WhatFilesSay
          v-if="isOffered('kind')"
          :said="kindLabels[read.kind].name"
          :busy="busy"
          @use="takeRead('kind')"
        />
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.title" class="font-semibold"
          >Title<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.title"
          ref="titleInput"
          v-model="title"
          name="title"
          type="text"
          autocomplete="off"
          required
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.title ? 'true' : undefined"
          :aria-describedby="errors.title ? ids.titleError : undefined"
        />
        <p v-if="errors.title" :id="ids.titleError" class="text-destructive">{{ errors.title }}</p>
        <WhatFilesSay
          v-if="isOffered('title')"
          :said="read!.title"
          :busy="busy"
          @use="takeRead('title')"
        />
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.person" class="font-semibold">{{ persons[kind] }}</label>
        <input
          :id="ids.person"
          ref="personInput"
          v-model="person"
          name="person"
          type="text"
          autocomplete="off"
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.person ? 'true' : undefined"
          :aria-describedby="errors.person ? ids.personError : undefined"
        />
        <p v-if="errors.person" :id="ids.personError" class="text-destructive">
          {{ errors.person }}
        </p>
        <WhatFilesSay
          v-if="isOffered('person')"
          :said="read!.person"
          :busy="busy"
          @use="takeRead('person')"
        />
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.description" class="font-semibold">Description</label>
        <p :id="ids.descriptionHint" data-hint class="text-sm text-muted-foreground">
          What {{ read ? 'it' : 'the book' }} is about. The search finds it by these words, too.
        </p>
        <textarea
          :id="ids.description"
          ref="descriptionInput"
          v-model="description"
          name="description"
          rows="6"
          autocomplete="off"
          :class="textareaClass"
          :readonly="busy"
          :aria-invalid="errors.description ? 'true' : undefined"
          :aria-describedby="
            errors.description
              ? `${ids.descriptionError} ${ids.descriptionHint}`
              : ids.descriptionHint
          "
        />
        <p v-if="errors.description" :id="ids.descriptionError" class="text-destructive">
          {{ errors.description }}
        </p>
        <WhatFilesSay
          v-if="isOffered('description')"
          :said="read!.description"
          :busy="busy"
          @use="takeRead('description')"
        />
      </div>

      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          {{ read ? 'Save' : entry ? 'Save book' : 'Add book' }}
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
