<script setup lang="ts">
import { nextTick, reactive, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass, selectClass } from '../ui/field'

type Link = components['schemas']['SongLink']

// LinkForm is the dialog that adds a link to a song, or changes one.
const {
  song,
  link = undefined,
  kind,
} = defineProps<{
  // song is the ID of the song.
  song: string
  // link is the one to change; without one the dialog adds a link, whose kind starts with kind.
  link?: Link
  kind: Link['kind']
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{
  // saved brings the song as it is with the change.
  saved: [song: components['schemas']['Song']]
  // gone says that there is no such link or song any more.
  gone: []
}>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const kinds: Record<Link['kind'], string> = {
  tab: 'Tab',
  track: 'Track',
  lesson: 'Lesson',
  page: 'Page about the song',
}

const values = reactive({ url: '', kind: 'tab' as Link['kind'], name: '' })
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)

const form = ref<HTMLFormElement | null>(null)
const urlInput = ref<HTMLInputElement | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = {
  url: `${id}-url`,
  urlHint: `${id}-url-hint`,
  urlError: `${id}-url-error`,
  kind: `${id}-kind`,
  name: `${id}-name`,
  nameHint: `${id}-name-hint`,
  nameError: `${id}-name-error`,
}

watch(open, async (isOpen) => {
  if (!isOpen) {
    return
  }

  values.url = link?.url ?? ''
  values.kind = link?.kind ?? kind
  values.name = link?.name ?? ''
  errors.value = {}
  failure.value = ''
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  urlInput.value?.focus()
})

async function save() {
  if (busy.value) {
    return
  }

  busy.value = true
  errors.value = {}
  failure.value = ''
  const changed = link
  const body = { ...values }
  const answer = await ask(() =>
    changed
      ? api.PATCH('/api/v1/songs/{id}/links/{link_id}', {
          params: { path: { id: song, link_id: changed.id } },
          body,
        })
      : api.POST('/api/v1/songs/{id}/links', { params: { path: { id: song } }, body }),
  )
  busy.value = false

  if (answer.data) {
    toasts.success(`The link is ${changed ? 'changed' : 'added'}.`)
    open.value = false
    emit('saved', answer.data)
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, `${changed ? 'Changing' : 'Adding'} the link failed.`, {
      closed: !open.value,
    })
  ) {
    if (answer.error?.code === 'not_found') {
      toasts.error(reasonOf(answer))
      open.value = false
      emit('gone')

      return
    }

    errors.value = fieldErrors(answer.error)
    if (errors.value.url || errors.value.name) {
      await focusRefused(
        () => form.value,
        () => (errors.value.url ? urlInput.value : nameInput.value),
      )
    } else {
      failure.value = reasonOf(answer)
      await focusAfterAction(() => button.value)
    }
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" :title="link ? 'Change the link' : 'Add a link'">
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <div class="flex flex-col gap-1">
        <label :for="ids.url" class="font-semibold"
          >Address<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <p :id="ids.urlHint" data-hint class="text-sm text-muted-foreground">
          Copy it from your browser while the page is open there.
        </p>
        <input
          :id="ids.url"
          ref="urlInput"
          v-model="values.url"
          name="url"
          type="url"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.url ? 'true' : undefined"
          :aria-describedby="errors.url ? `${ids.urlError} ${ids.urlHint}` : ids.urlHint"
        />
        <p v-if="errors.url" :id="ids.urlError" class="text-destructive">{{ errors.url }}</p>
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.kind" class="font-semibold">Kind</label>
        <select
          :id="ids.kind"
          v-model="values.kind"
          name="kind"
          :class="selectClass"
          :disabled="busy"
        >
          <option v-for="(label, one) in kinds" :key="one" :value="one">{{ label }}</option>
        </select>
      </div>
      <div class="flex flex-col gap-1">
        <label :for="ids.name" class="font-semibold">Name</label>
        <p :id="ids.nameHint" data-hint class="text-sm text-muted-foreground">
          Without a name the link is shown by its site.
        </p>
        <input
          :id="ids.name"
          ref="nameInput"
          v-model="values.name"
          name="name"
          type="text"
          autocomplete="off"
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="errors.name ? 'true' : undefined"
          :aria-describedby="errors.name ? `${ids.nameError} ${ids.nameHint}` : ids.nameHint"
        />
        <p v-if="errors.name" :id="ids.nameError" class="text-destructive">{{ errors.name }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          {{ link ? 'Save link' : 'Add link' }}
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
