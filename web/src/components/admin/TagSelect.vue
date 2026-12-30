<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import LoadFailure from '../LoadFailure.vue'
import LoadingMessage from '../LoadingMessage.vue'
import { selectClass } from '../ui/field'

// TagSelect offers the tags of the Calibre library in a folder, each with the number of its books. Without a tag there is
// nothing to choose, and it says so. A tag that no book has any more is not chosen.
const { path, error = '' } = defineProps<{
  path: string
  // error says why the chosen tag was refused.
  error?: string
}>()

const tag = defineModel<string>({ required: true })

const api = useApi()
const sessionEnded = useSessionEnded()

// null until the first answer, which is not the same as none.
const tags = ref<components['schemas']['LibraryTag'][] | null>(null)
const failure = ref('')
const busy = ref(false)

const root = ref<HTMLElement | null>(null)
const select = ref<HTMLSelectElement | null>(null)
const id = useId()

const message = computed(
  () =>
    failure.value ||
    (tags.value?.length === 0
      ? 'No book in this Calibre library has a tag, so there is nothing to choose. Give the books to take a tag in Calibre, and try again.'
      : ''),
)

const count = new Intl.NumberFormat()
const booksOf = (books: number) => `${count.format(books)} ${books === 1 ? 'book' : 'books'}`

async function load(button?: HTMLElement) {
  if (busy.value) {
    return
  }

  busy.value = true
  const answer = await ask(() =>
    api.GET('/api/v1/admin/library-tags', { params: { query: { path } } }),
  )
  busy.value = false
  if (answer.response?.status === 401) {
    await sessionEnded()

    return
  }

  failure.value = answer.data ? '' : reasonOf(answer)
  if (answer.data) {
    tags.value = answer.data
    if (!answer.data.some(({ name }) => name === tag.value)) {
      tag.value = ''
    }
  }
  if (button) {
    await focusAfterAction(
      () => button,
      () => select.value,
    )
  }
}

onMounted(() => load())

// focus gives the focus to the select, or to the button that looks for the tags again.
function focus() {
  root.value?.querySelector<HTMLElement>('select, button')?.focus()
}

defineExpose({ focus })
</script>

<template>
  <div ref="root" class="flex flex-col gap-1">
    <LoadFailure v-if="message" :message="message" :busy="busy" @retry="load" />
    <template v-else-if="!tags">
      <LoadingMessage text="Loading the tags…" />
      <!-- There is no field yet that could have the focus and describe itself with it. -->
      <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
    </template>
    <template v-else>
      <label :for="id" class="font-semibold"
        >Tag of the books<span aria-hidden="true" class="font-normal"> (required)</span></label
      >
      <p :id="`${id}-hint`" data-hint class="text-sm text-muted-foreground">
        ToneSmith takes the books that have this tag in Calibre, and no others.
      </p>
      <select
        :id="id"
        ref="select"
        v-model="tag"
        name="tag"
        required
        :class="selectClass"
        :aria-invalid="error ? 'true' : undefined"
        :aria-describedby="error ? `${id}-error ${id}-hint` : `${id}-hint`"
      >
        <option value="" disabled>Choose a tag</option>
        <option v-for="{ name, books } in tags" :key="name" :value="name">
          {{ name }} ({{ booksOf(books) }})
        </option>
      </select>
      <p v-if="error" :id="`${id}-error`" class="text-destructive">{{ error }}</p>
    </template>
  </div>
</template>
