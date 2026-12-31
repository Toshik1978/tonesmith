<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useLossQuestion } from '../../composables/useLossQuestion'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { radioClass } from '../ui/field'
import EntryPicker from './EntryPicker.vue'
import LossDialog from './LossDialog.vue'
import PathName from './PathName.vue'
import SongPreview from './SongPreview.vue'
import { choicesFor, nameOf, type Choice, type Place } from './sorting'

// SortDialog is where a user says what a folder or a file is: one that waits to be sorted, or one of an entry that was
// filed differently from what they want. It only opens with a place.
const { place, reload } = defineProps<{
  place: Place | null
  // reload has the page load again what it shows, and gives the focus a place when the button that opened the dialog is
  // gone.
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()
const { asking, goOn, send } = useLossQuestion()

const id = useId()
const group = ref<HTMLElement | null>(null)
// There is one of each at most, but they stand in a v-for, which makes a list of them.
const picker = ref<InstanceType<typeof EntryPicker>[]>([])
const anotherButton = ref<HTMLElement[]>([])
const button = ref<HTMLElement | null>(null)

const choice = ref<Choice | null>(null)
const entry = ref<{ id: string; title: string } | null>(null)
// What is not chosen yet.
const missing = ref<'choice' | 'entry' | null>(null)
const failure = ref('')
const busy = ref(false)

const name = computed(() => nameOf(place?.path ?? ''))
const isFolder = computed(() => place?.file_kind === null)

const labels = computed((): Record<Choice, { label: string; hint: string }> => ({
  songs: {
    label: 'Songs by artist',
    hint: 'Its folders are artists, with their songs in them.',
  },
  song: { label: 'One song', hint: 'Everything in it is one song, named after the folder.' },
  book: {
    label: 'A new book',
    hint: isFolder.value ? 'With everything in it, and named after it.' : 'Named after the file.',
  },
  course: { label: 'A new course', hint: 'With everything in it, and named after it.' },
  entry: { label: 'Belongs to a book or course', hint: 'One that is in the Library already.' },
  single: isFolder.value
    ? {
        label: 'Keep the files as single entries',
        hint: 'Each tab, track, video and document is found by itself.',
      }
    : { label: 'Keep the file as a single entry', hint: 'It is found by itself.' },
  left_out: { label: 'Leave it out', hint: 'Neither the Library nor the search shows it.' },
}))
const offered = computed(() =>
  place
    ? choicesFor(place).map((one) => ({
        choice: one,
        ...labels.value[one],
      }))
    : [],
)

const songChoice = computed(() =>
  choice.value === 'songs' || choice.value === 'song' ? choice.value : null,
)

// Each opening of the dialog is a showing of its own. A refusal that arrives in a later one is not shown in it.
let showing = 0

const firstChoice = () => group.value?.querySelector<HTMLElement>('input[type="radio"]')

watch(open, async (isOpen) => {
  showing++
  if (!isOpen) {
    return
  }
  choice.value = null
  entry.value = null
  missing.value = null
  failure.value = ''
  // The dialog opens with the next update, and only then its content can take the focus.
  await nextTick()
  firstChoice()?.focus()
})

watch(choice, () => {
  missing.value = null
})

async function choose(chosen: { id: string; title: string }) {
  entry.value = chosen
  missing.value = null
  await nextTick()
  anotherButton.value[0]?.focus()
}

async function chooseAnother() {
  entry.value = null
  await nextTick()
  picker.value[0]?.focus()
}

// tell says what became of the place, with a way to the entry where there is one.
function tell(at: Place, placed: components['schemas']['LibraryPlacement']) {
  const what = nameOf(at.path)
  const said = {
    songs: `${what} is sorted as songs by artist.`,
    song: `${what} is one song.`,
    book: `${what} is a new book.`,
    course: `${what} is a new course.`,
    entry: `${what} now belongs to ${placed.entry?.title}.`,
    single:
      at.file_kind === null
        ? `${what} is kept as single entries.`
        : `${what} is kept as a single entry.`,
    left_out: `${what} is left out.`,
  }[placed.choice]
  toasts.success(said, {
    link: placed.entry
      ? {
          label: `Go to the ${placed.entry.kind}`,
          to: { name: 'library-entry', params: { id: placed.entry.id } },
        }
      : undefined,
  })
}

async function save() {
  if (busy.value || !place) {
    return
  }
  if (!choice.value) {
    missing.value = 'choice'
    firstChoice()?.focus()

    return
  }
  if (choice.value === 'entry' && !entry.value) {
    missing.value = 'entry'
    picker.value[0]?.focus()

    return
  }

  busy.value = true
  failure.value = ''
  const mine = showing
  const at = place
  const body = {
    library_id: at.library_id,
    path: at.path,
    choice: choice.value,
    ...(choice.value === 'entry' && { entry_id: entry.value!.id }),
  }
  const answer = await send(
    (wanted) => api.PUT('/api/v1/library/placements', { body: { ...body, ...wanted } }),
    () => mine !== showing,
  )
  const close = () => {
    if (mine === showing) {
      open.value = false
    }
  }

  if (!answer) {
    // The user did not want it: the dialog is as it was.
  } else if (answer.data) {
    tell(at, answer.data)
    close()
    await reload()
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, `Sorting ${nameOf(at.path)} failed.`, { closed: mine !== showing })
  ) {
    if (answer.error?.code === 'not_found') {
      // The folder or the entry is no more: what the page shows, loaded anew, is where the user carries on.
      toasts.error(reasonOf(answer))
      close()
      await reload()
    } else {
      failure.value = reasonOf(answer)
    }
  }
  busy.value = false
  if (mine === showing) {
    await focusAfterAction(() => button.value)
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" :title="`Sort ${name}`">
    <form
      v-if="place"
      class="flex max-w-2xl flex-col items-start gap-4"
      novalidate
      @submit.prevent="save"
    >
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <div class="flex flex-col gap-1">
        <PathName v-if="place.path !== name" :path="place.path" />
        <p class="text-sm text-muted-foreground">
          This changes only what ToneSmith shows. Nothing is moved, renamed or changed on the
          server, and you can undo it.
        </p>
      </div>
      <p v-if="place.shared">Everyone sees this change.</p>

      <!-- One box, so that the preview takes no room while it is empty. -->
      <div class="flex w-full min-w-0 flex-col">
        <fieldset
          ref="group"
          class="flex w-full min-w-0 flex-col"
          :aria-describedby="missing === 'choice' ? `${id}-missing` : undefined"
        >
          <legend class="pb-1 font-semibold">What is it?</legend>
          <p v-if="missing === 'choice'" :id="`${id}-missing`" class="text-destructive">
            Choose what it is.
          </p>
          <template v-for="one in offered" :key="one.choice">
            <label class="flex min-h-11 cursor-pointer items-start gap-2 py-2">
              <input
                v-model="choice"
                type="radio"
                :name="`${id}-choice`"
                :value="one.choice"
                :class="[radioClass, 'mt-0.5']"
                :aria-labelledby="`${id}-${one.choice}`"
                :aria-describedby="`${id}-${one.choice}-hint`"
              />
              <span class="flex min-w-0 flex-col">
                <span :id="`${id}-${one.choice}`">{{ one.label }}</span>
                <span :id="`${id}-${one.choice}-hint`" class="text-sm text-muted-foreground">{{
                  one.hint
                }}</span>
              </span>
            </label>
            <div v-if="one.choice === 'entry' && choice === 'entry'" class="pb-2 sm:ps-7">
              <div v-if="entry" data-chosen class="flex flex-col items-start gap-2">
                <p :id="`${id}-entry`" class="font-semibold wrap-anywhere">{{ entry.title }}</p>
                <button
                  ref="anotherButton"
                  v-unavailable="busy"
                  type="button"
                  :class="buttonVariants({ variant: 'outline' })"
                  :aria-describedby="`${id}-entry`"
                  @click="chooseAnother"
                >
                  Choose another
                </button>
              </div>
              <EntryPicker
                v-else
                ref="picker"
                :shared="place.shared"
                :except="place.entry?.id"
                :error="missing === 'entry' ? 'Choose a book or a course.' : ''"
                @choose="choose"
              />
            </div>
          </template>
        </fieldset>
        <SongPreview v-if="isFolder" :place="place" :choice="songChoice" @leave="open = false" />
      </div>

      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          Save
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
  <!-- Beside the dialog and not in it, so that no key or click of the question reaches the dialog behind it. -->
  <LossDialog v-model:open="asking" @confirm="goOn" />
</template>
