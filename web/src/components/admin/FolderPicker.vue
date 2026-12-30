<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { vUnavailable } from '../../directives/unavailable'
import LoadFailure from '../LoadFailure.vue'
import LoadingMessage from '../LoadingMessage.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'

type Folder = components['schemas']['LibraryFolder']

// FolderPicker goes through the folders of the server, one level at a time, from those that the operator has opened. The
// server says which folders there are to choose from. A folder that cannot be opened leaves the level as it is and says
// why above it.
const emit = defineEmits<{ choose: [folder: Folder] }>()

const api = useApi()
const sessionEnded = useSessionEnded()

// The folders that were opened on the way to the level shown; none at the top.
const trail = ref<Folder[]>([])
// null until the first answer, which is not the same as none.
const folders = ref<Folder[] | null>(null)
const failure = ref('')
const busy = ref(false)

const heading = ref<HTMLElement | null>(null)
const id = useId()
const rowId = (index: number) => `${id}-${index}`

const current = computed(() => trail.value.at(-1))

// show asks for the folders at the end of way and shows them.
async function show(way: Folder[], button?: HTMLElement) {
  if (busy.value) {
    return
  }

  busy.value = true
  const parent = way.at(-1)?.path
  const answer = await ask(() =>
    api.GET('/api/v1/admin/library-folders', { params: { query: { parent } } }),
  )
  busy.value = false
  if (answer.response?.status === 401) {
    await sessionEnded()

    return
  }

  failure.value = answer.data ? '' : reasonOf(answer)
  if (answer.data) {
    folders.value = answer.data
    trail.value = way
  }
  if (button) {
    await focusAfterAction(
      () => button,
      () => heading.value,
    )
  }
}

const buttonOf = (event: Event) => event.currentTarget as HTMLElement

onMounted(() => show([]))

// resume goes on at the level shown, with its folders listed anew: one may have been connected meanwhile.
function resume() {
  heading.value?.focus()

  return show(trail.value)
}

defineExpose({ resume })
</script>

<template>
  <section :aria-labelledby="`${id}-heading`" class="flex flex-col gap-3">
    <h3 :id="`${id}-heading`" ref="heading" tabindex="-1" class="title-sub wrap-anywhere">
      {{ current ? `Folders in ${current.path}` : 'Folders open to ToneSmith' }}
    </h3>

    <LoadFailure
      v-if="!folders && failure"
      :message="failure"
      :busy="busy"
      @retry="(button) => show([], button)"
    />
    <LoadingMessage v-else-if="!folders" text="Loading the folders…" />

    <template v-else>
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <div v-if="current">
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="show(trail.slice(0, -1), buttonOf($event))"
        >
          Up one level
        </button>
      </div>

      <p v-if="folders.length === 0 && current">
        There is no folder in here that can be connected.
      </p>
      <p v-else-if="folders.length === 0" data-no-roots>
        There is no folder to connect. Whoever runs this instance opens folders to ToneSmith with
        the setting <code class="break-all">TONESMITH_LIBRARY_ROOTS</code>. A folder that is
        connected already, or that is not there, is not listed.
      </p>
      <ul v-else role="list" :aria-labelledby="`${id}-heading`">
        <li
          v-for="(folder, index) in folders"
          :key="folder.path"
          class="flex flex-wrap items-center gap-2 border-b border-border py-2"
        >
          <span class="min-w-0 flex-1 basis-32">
            <span :id="rowId(index)" class="font-semibold wrap-anywhere">{{ folder.name }}</span>
            <span v-if="folder.calibre" data-calibre class="block text-sm text-muted-foreground"
              >Calibre library</span
            >
          </span>
          <div class="flex gap-2">
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="rowId(index)"
              @click="show([...trail, folder], buttonOf($event))"
            >
              Open
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="rowId(index)"
              @click="emit('choose', folder)"
            >
              Choose
            </button>
          </div>
        </li>
      </ul>
    </template>
  </section>
</template>
