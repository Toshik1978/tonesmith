<script setup lang="ts">
import { Download, ExternalLink, Play } from '@lucide/vue'
import { computed } from 'vue'

import {
  contentPath,
  controlId,
  type OpenableFile,
  playerTitleId,
  useFilePlayer,
} from '../../composables/useFilePlayer'
import { useMissingFile } from '../../composables/useMissingFile'
import { blockLinkClass, linkClass } from '../ui/link'

// FileControls is what can be done with a file: one that plays starts in the player of the page, a PDF opens in a new
// tab, and any other file is downloaded. What plays or opens has a download beside it. The server says which it is.
// When a link is pressed and its file is missing, a toast says so.
const {
  file,
  verb = false,
  onBlock = false,
} = defineProps<{
  file: OpenableFile
  // verb shows what the control does, such as "Play", in place of the name of the file.
  verb?: boolean
  // onBlock says that the controls stand on the filled block of a kind of material.
  onBlock?: boolean
}>()

const link = computed(() => (onBlock ? blockLinkClass : linkClass))

const { playing, play } = useFilePlayer()
const missingFile = useMissingFile()
const current = computed(() => playing.value?.id === file.id)
const download = computed(() => ({
  href: contentPath(file, { download: true }),
  download: '',
  'aria-label': `Download ${file.name}`,
  ...missingFile(file),
}))

// main is the control of the file itself. A screen reader hears what it does and with which file.
const main = computed(() => {
  switch (file.opens_as) {
    case 'pdf':
      return {
        tag: 'a',
        icon: ExternalLink,
        verb: 'Open',
        attributes: {
          href: contentPath(file),
          target: '_blank',
          rel: 'noopener',
          'aria-label': `Open ${file.name} in a new tab`,
          ...missingFile(file),
        },
      }
    case 'download':
      return { tag: 'a', icon: Download, verb: 'Download', attributes: download.value }
    default:
      return {
        tag: 'button',
        icon: Play,
        verb: 'Play',
        attributes: {
          type: 'button',
          id: controlId(file),
          'aria-label': `Play ${file.name}`,
          'aria-current': current.value ? 'true' : undefined,
          onClick: () => play(file),
        },
      }
  }
})

const goToPlayer = () => document.getElementById(playerTitleId)?.focus()
</script>

<template>
  <div data-file class="flex flex-wrap items-center gap-x-4">
    <!-- A name takes the row, so that the downloads stand below each other; where it has less than 10 rem, the download
      goes below it. -->
    <component
      :is="main.tag"
      v-bind="main.attributes"
      :data-file-name="verb ? undefined : ''"
      :class="[link, 'min-w-0 cursor-pointer gap-2 text-left', !verb && 'flex-1 basis-40']"
    >
      <component :is="main.icon" class="size-4 shrink-0" />
      <span class="min-w-0 wrap-anywhere">{{ verb ? main.verb : file.name }}</span>
    </component>
    <!-- For the keyboard: the player stands behind all files of the page, which can be hundreds. -->
    <button
      v-if="current"
      type="button"
      :class="[link, 'cursor-pointer text-sm not-focus-visible:sr-only']"
      @click="goToPlayer"
    >
      Go to the player
    </button>
    <a v-if="file.opens_as !== 'download'" v-bind="download" :class="[link, 'text-sm']">Download</a>
  </div>
</template>
