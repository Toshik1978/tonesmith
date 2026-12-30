<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useId } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'
import KindLabel from './KindLabel.vue'

type Result = components['schemas']['LibraryResult']

// EntryPicker finds a book or a course that a folder or a file can be joined to, in the form of SortDialog. It is the
// search of the Library, which starts by itself, also before anything is typed.
const { shared, except = undefined } = defineProps<{
  // shared says that the folder is in a shared library, which goes with shared entries only, and any other with none.
  shared: boolean
  // except is the entry that the folder is in already.
  except?: string
  // error says that nothing was chosen.
  error: string
}>()

const emit = defineEmits<{ choose: [entry: { id: string; title: string }] }>()

const api = useApi()
const sessionEnded = useSessionEnded()

const id = useId()
const field = ref<HTMLInputElement | null>(null)
const words = ref('')

// Found is what the server found, with the words it was asked for; failure is why it did not answer them.
const found = shallowRef<{ q: string; results: Result[]; more: boolean } | null>(null)
const failure = ref('')

const load = latestLoad(async () => {
  const q = words.value.trim()
  const answers = await Promise.all(
    (['book', 'course'] as const).map((kind) =>
      ask(() =>
        api.GET('/api/v1/library/entries', { params: { query: { q: q || undefined, kind } } }),
      ),
    ),
  )
  if (answers.some(({ response }) => response?.status === 401)) {
    await sessionEnded()
  }

  return () => {
    const failed = answers.find(({ data }) => !data)
    failure.value = failed ? (fieldErrors(failed.error).q ?? reasonOf(failed)) : ''
    found.value = failed
      ? null
      : {
          q,
          // An e-book that belongs to nothing yet is found as a book without an entry.
          results: answers
            .flatMap(({ data }) => data!.results)
            .filter(
              ({ entry_id, shared: isShared }) =>
                entry_id !== null && entry_id !== except && isShared === shared,
            ),
          more: answers.some(({ data }) => data!.next_cursor),
        }
  }
})

onMounted(load)

let timer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => clearTimeout(timer))

function typed() {
  clearTimeout(timer)
  timer = setTimeout(load, 300)
}

function searchNow() {
  clearTimeout(timer)

  return load()
}

const status = computed(() => {
  if (!found.value) {
    return failure.value ? '' : 'Loading your books and courses…'
  }

  const { q, results, more } = found.value
  if (results.length === 0) {
    return q
      ? `No book or course found for “${q}”.`
      : 'You have no book or course yet to join it to.'
  }

  return more
    ? 'Only the first books and courses are listed. Search for the title to find another.'
    : `${results.length} to choose from${q ? ` for “${q}”` : ''}`
})

defineExpose({ focus: () => field.value?.focus() })
</script>

<template>
  <div class="flex flex-col gap-2">
    <div class="flex flex-col gap-1">
      <label :for="`${id}-words`" class="font-semibold">Search for the book or course</label>
      <!-- Enter searches, and does not send the form around it. -->
      <input
        :id="`${id}-words`"
        ref="field"
        v-model="words"
        type="search"
        autocomplete="off"
        :class="inputClass"
        :aria-invalid="error || failure ? 'true' : undefined"
        :aria-describedby="error || failure ? `${id}-error` : undefined"
        @input="typed"
        @keydown.enter.prevent="searchNow"
      />
      <p v-if="error || failure" :id="`${id}-error`" class="text-destructive">
        {{ failure || error }}
      </p>
    </div>
    <p role="status" class="text-sm wrap-anywhere text-muted-foreground">{{ status }}</p>
    <ul v-if="found?.results.length" role="list" data-entries class="border-t border-border">
      <li
        v-for="(result, index) in found.results"
        :key="result.entry_id!"
        class="flex flex-wrap items-center gap-2 border-b border-border py-2"
      >
        <div class="flex min-w-0 flex-1 basis-40 flex-col items-start gap-1">
          <KindLabel :kind="result.kind" />
          <p :id="`${id}-${index}`" data-title class="font-semibold wrap-anywhere">
            {{ result.title }}
          </p>
          <p v-if="result.person" class="text-sm wrap-anywhere">{{ result.person }}</p>
        </div>
        <button
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-describedby="`${id}-${index}`"
          @click="emit('choose', { id: result.entry_id!, title: result.title })"
        >
          Choose
        </button>
      </li>
    </ul>
  </div>
</template>
