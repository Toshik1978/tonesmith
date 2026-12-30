<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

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
import { inputClass, textareaClass } from '../ui/field'

type Entry = components['schemas']['LibraryEntry']

// PaperBookForm is the dialog where a user adds a book that they have on paper, or changes one that they added.
const { book = undefined, reload } = defineProps<{
  // book is the one to change; without one the dialog adds a book.
  book?: Pick<Entry, 'id' | 'title' | 'person' | 'description'>
  // reload has the page load again what it shows.
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })
// gone says that the book of the dialog is no more, and with it the control that opened the dialog.
const emit = defineEmits<{ gone: [] }>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const title = ref('')
const person = ref('')
const description = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)

const form = ref<HTMLFormElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)
const personInput = ref<HTMLInputElement | null>(null)
const descriptionInput = ref<HTMLTextAreaElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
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
  title.value = book?.title ?? ''
  person.value = book?.person ?? ''
  description.value = book?.description ?? ''
  clearRefusal()
  // The dialog opens with the next update, and only then the field can take the focus.
  await nextTick()
  titleInput.value?.focus()
})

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
  const refused = errors.value.title
    ? titleInput.value
    : errors.value.person
      ? personInput.value
      : errors.value.description
        ? descriptionInput.value
        : null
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

  busy.value = true
  clearRefusal()
  const mine = showing
  const changed = book
  const body = { title: title.value, person: person.value, description: description.value }
  const answer: PageAnswer<unknown> = await ask<unknown>(() =>
    changed
      ? api.PATCH('/api/v1/library/entries/{id}', { params: { path: { id: changed.id } }, body })
      : api.POST('/api/v1/library/entries', { body }),
  )

  if (answer.response?.ok) {
    toasts.success(changed ? 'The book is changed.' : 'The book is added.')
    if (mine === showing) {
      open.value = false
    }
    await reload()
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, changed ? 'Changing the book failed.' : 'Adding the book failed.', {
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
  <DetailDialog v-model:open="open" :title="book ? `Change ${book.title}` : 'Add a paper book'">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>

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
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.person" class="font-semibold">Author</label>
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
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.description" class="font-semibold">Description</label>
        <p :id="ids.descriptionHint" data-hint class="text-sm text-muted-foreground">
          What the book is about. The search finds it by these words, too.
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
      </div>

      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          {{ book ? 'Save book' : 'Add book' }}
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
