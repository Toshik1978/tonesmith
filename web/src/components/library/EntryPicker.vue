<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useTyping } from '../../composables/useTyping'
import { vUnavailable } from '../../directives/unavailable'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'
import KindLabel from './KindLabel.vue'

type Result = components['schemas']['LibraryResult']

// EntryPicker finds an entry of the Library: in the form of SortDialog a book or a course that a folder or a file can be
// joined to, and for a song (AddFromLibrary) anything that the user sees. It is the search of the Library, which starts by
// itself, also before anything is typed. The slot fields stands between the search and what it found, and the slot refusal
// below a result, for why it was not taken.
const {
  shared = undefined,
  except = undefined,
  has = [],
  error = '',
  busy = false,
} = defineProps<{
  // shared asks for books and courses: true for a folder in a shared library, which goes with shared entries only, and
  // false for any other, which goes with those of its user. Without it every entry is found.
  shared?: boolean
  // except is the entry that the folder is in already.
  except?: string
  // has are the entries that the song has already. They are marked.
  has?: string[]
  // error says that nothing was chosen.
  error?: string
  // busy says that a choice is on its way.
  busy?: boolean
}>()

const emit = defineEmits<{ choose: [entry: { id: string; title: string }] }>()

const api = useApi()
const sessionEnded = useSessionEnded()

const texts = computed(() =>
  shared === undefined
    ? {
        label: 'Search the Library',
        loading: 'Loading the Library…',
        empty: 'There is nothing in the Library yet.',
        nothing: 'Nothing found in the Library',
        more: 'Only the first results are listed. Search for the title to find another.',
        found: 'found',
        choose: 'Add',
      }
    : {
        label: 'Search for the book or course',
        loading: 'Loading the books and courses…',
        empty: shared
          ? 'There is no shared book or course yet to join it to.'
          : 'You have no book or course yet to join it to.',
        nothing: 'No book or course found',
        more: 'Only the first books and courses are listed. Search for the title to find another.',
        found: 'to choose from',
        choose: 'Choose',
      },
)

const id = useId()
const field = ref<HTMLInputElement | null>(null)
const words = ref('')

// Found is what the server found, with the words it was asked for; failure is why it did not answer them.
const found = shallowRef<{ q: string; results: Result[]; more: boolean } | null>(null)
const failure = ref('')

const load = latestLoad(async () => {
  const q = words.value.trim()
  const kinds = shared === undefined ? [undefined] : (['book', 'course'] as const)
  const answers = await Promise.all(
    kinds.map((kind) =>
      ask(() =>
        api.GET('/api/v1/library/entries', {
          params: { query: { q: q || undefined, kind, shared } },
        }),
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
          results: answers
            .flatMap(({ data }) => data!.results)
            // A file without an entry can be neither joined to nor attached.
            .filter(({ entry_id }) => entry_id && entry_id !== except),
          more: answers.some(({ data }) => data!.next_cursor),
        }
  }
})

onMounted(load)

const { typed, searchNow } = useTyping(load)

const status = computed(() => {
  if (!found.value) {
    return failure.value ? '' : texts.value.loading
  }

  const { q, results, more } = found.value
  if (more) {
    return texts.value.more
  }
  if (results.length === 0) {
    return q ? `${texts.value.nothing} for “${q}”.` : texts.value.empty
  }

  const query = q ? ` for “${q}”` : ''

  return `${results.length} ${texts.value.found}${query}`
})

defineExpose({ focus: () => field.value?.focus() })
</script>

<template>
  <div class="flex flex-col gap-2">
    <div class="flex flex-col gap-1">
      <label :for="`${id}-words`" class="font-semibold">{{ texts.label }}</label>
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
    <slot name="fields" />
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
          <!-- Several files of a song have one title. -->
          <p
            v-if="result.single_file"
            :id="`${id}-${index}-file`"
            class="text-sm wrap-anywhere text-muted-foreground"
          >
            {{ result.single_file.name }}
          </p>
        </div>
        <p v-if="has.includes(result.entry_id!)" class="text-sm text-muted-foreground">
          Already in this song
        </p>
        <button
          v-else
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-describedby="`${id}-${index}${result.single_file ? ` ${id}-${index}-file` : ''}`"
          @click="emit('choose', { id: result.entry_id!, title: result.title })"
        >
          {{ texts.choose }}
        </button>
        <slot name="refusal" :entry="result.entry_id!" />
      </li>
    </ul>
  </div>
</template>
