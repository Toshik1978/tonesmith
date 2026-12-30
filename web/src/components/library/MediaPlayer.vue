<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { focusAfterAction } from '../../composables/focusAfterAction'
import {
  contentPath,
  controlOf,
  type OpenableFile,
  playerTitleId,
} from '../../composables/useFilePlayer'
import { useMissingFile } from '../../composables/useMissingFile'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { linkClass } from '../ui/link'

// MediaPlayer plays one audio or video file with the controls of the browser, in a panel at the bottom of the window.
// A new file starts at once, and so does the same one given again, as a new object. At the end nothing starts. It says
// nothing by itself to a screen reader but a failure, as that would be heard over the music.
const { file, next = undefined } = defineProps<{
  file: OpenableFile
  // next is the file that one press goes on with.
  next?: OpenableFile
}>()
const emit = defineEmits<{ play: [file: OpenableFile]; close: [] }>()

const missingFile = useMissingFile()

const panel = ref<HTMLElement | null>(null)
const title = ref<HTMLElement | null>(null)
const nextButton = ref<HTMLElement | null>(null)
const media = ref<HTMLMediaElement | null>(null)
const failure = ref('')

function start() {
  const element = media.value!
  if (failure.value) {
    failure.value = ''
    element.load()
  }
  element.currentTime = 0
  // When it cannot start, the element reports an error, or its own controls wait for a press.
  element.play().catch(() => {})
}

// leave ends the loading of an element that goes. Out of the page it would otherwise go on, and may still fail.
function leave(element: HTMLMediaElement | null | undefined) {
  element?.removeAttribute('src')
  element?.load()
}

// fail says what the browser knows: a file that is not there and one of an unknown format are the same error. The
// failure of an element that audio or video has replaced meanwhile is of no interest.
async function fail(event: Event) {
  const element = media.value
  if (!element || event.target !== element) {
    return
  }

  const hadFocus = document.activeElement === element
  const known: Record<number, string> = {
    2: 'The file could not be loaded. Its folder may be out of reach.',
    3: 'The browser cannot play this file.',
  }
  failure.value =
    known[element.error?.code ?? 0] ??
    'The browser cannot play this file, or it could not be loaded: it may be gone, or its folder out of reach.'
  if (hadFocus) {
    await nextTick()
    title.value?.focus()
  }
}

async function goOn() {
  emit('play', next!)
  // The button goes with the last file of the folder.
  await focusAfterAction(
    () => nextButton.value,
    () => title.value,
  )
}

// makeRoom gives the height of the panel to style.css, so that the end of the page can be scrolled above it, and brings
// the file that was pressed back into sight when the panel has come over it.
function makeRoom() {
  document.documentElement.style.setProperty('--player', `${panel.value!.offsetHeight}px`)
  const control = controlOf(file)
  const place = control?.getBoundingClientRect()
  if (
    place &&
    place.top < window.innerHeight &&
    place.bottom > panel.value!.getBoundingClientRect().top
  ) {
    control!.scrollIntoView({ block: 'nearest' })
  }
}

let observer: ResizeObserver | undefined

onMounted(() => {
  start()
  makeRoom()
  observer = new ResizeObserver(makeRoom)
  observer.observe(panel.value!)
})
onBeforeUnmount(() => {
  observer?.disconnect()
  leave(media.value)
  document.documentElement.style.removeProperty('--player')
})
watch(() => file, start, { flush: 'post' })
watch(media, (_, before) => leave(before), { flush: 'sync' })

const isVideo = computed(() => file.opens_as === 'video')
</script>

<template>
  <section
    ref="panel"
    aria-label="Player"
    class="fixed inset-x-0 bottom-(--bottom-bar) z-10 max-h-[max(3.5rem,calc(100svh-var(--bottom-bar)-6rem))] overflow-y-auto border-t border-border bg-background"
  >
    <div class="mx-auto flex max-w-[96rem] flex-col gap-2 px-4 py-2">
      <div class="flex items-center gap-2">
        <p
          :id="playerTitleId"
          ref="title"
          tabindex="-1"
          :title="file.name"
          class="line-clamp-2 max-w-none min-w-0 flex-1 font-semibold wrap-anywhere"
        >
          {{ file.name }}
        </p>
        <button
          type="button"
          :class="buttonVariants({ variant: 'ghost', size: 'icon' })"
          aria-label="Close the player"
          @click="emit('close')"
        >
          <span aria-hidden="true">&times;</span>
        </button>
      </div>
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }} Download it to open it in another program.
      </p>
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:gap-4">
        <!-- The place of a video has its size before the video is there. -->
        <component
          :is="file.opens_as"
          ref="media"
          controls
          preload="metadata"
          :playsinline="isVideo ? '' : undefined"
          :src="contentPath(file)"
          :aria-label="file.name"
          :class="[
            failure ? 'hidden' : 'block',
            isVideo
              ? 'aspect-video max-h-[50svh] w-full min-w-0 sm:h-[40svh] sm:w-auto'
              : 'w-full min-w-0 sm:flex-1',
          ]"
          @error="fail"
        />
        <div class="flex shrink-0 flex-wrap items-center gap-x-2 sm:gap-x-4">
          <button
            v-if="next"
            ref="nextButton"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            :aria-label="`Next: ${next.name}`"
            @click="goOn"
          >
            Next
          </button>
          <a
            :href="contentPath(file, { download: true })"
            download
            :class="[linkClass, 'text-sm']"
            :aria-label="`Download ${file.name}`"
            v-bind="missingFile(file)"
            >Download</a
          >
        </div>
      </div>
    </div>
  </section>
</template>
