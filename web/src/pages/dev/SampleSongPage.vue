<script setup lang="ts">
import { useId } from 'vue'

import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'

// A sample of a song's page with made-up data, which tries the visual rules that later features will follow: a filled
// block for what exists, a dashed outline for what is missing, dials for knobs, and the statuses beside kinds. Its
// end-to-end tests are in web/e2e/components.spec.ts. It exists only under the Vite development server (see the dev
// routes in router.ts) and is not part of the built application. Each part goes when a real page covers it: the blocks
// and the outline with Songs, the dials with Rigs and generated settings, the list to sort with Import and library, and
// each status with the feature where it belongs.

const id = useId()

// The classes are written out whole, as Tailwind finds only whole names in the source.
const material = [
  {
    kind: 'tab',
    name: 'Tab',
    title: 'Copper Lantern Road, lead and rhythm',
    fill: 'bg-kind-tab text-kind-tab-foreground',
  },
  {
    kind: 'lesson',
    name: 'Lesson',
    title: 'The picking pattern of the verse',
    fill: 'bg-kind-lesson text-kind-lesson-foreground',
  },
  {
    kind: 'rig',
    name: 'Rig',
    title: 'Porch amplifier, warm crunch',
    fill: 'bg-kind-rig text-kind-rig-foreground',
  },
  {
    kind: 'track',
    name: 'Track',
    title: 'copper_lantern_road_backing_track_without_rhythm_guitar_take_seven_final.flac',
    fill: 'bg-kind-track text-kind-track-foreground',
    status: 'destructive',
    message: 'This file could not be read. Upload it again.',
  },
  {
    kind: 'book',
    name: 'Book',
    title: 'Forty Roads for Six Strings, page 112',
    fill: 'bg-kind-book text-kind-book-foreground',
    status: 'warning',
    message: 'The pages are scanned pictures, so their text cannot be searched.',
  },
  {
    kind: 'note',
    name: 'Note',
    title: 'Capo on the second fret, slow down before the bridge',
    fill: 'bg-kind-note text-kind-note-foreground',
  },
] as const

// The pointer of a dial turns clockwise from 12 o'clock. A numbered knob goes from 0, at 7 o'clock, to 10, at
// 5 o'clock; a knob without numbers is read as the hour it points at.
const numbered = (name: string, value: number) => ({
  name,
  value: `${value} of 10`,
  angle: value * 30 - 150,
})
const clock = (name: string, hour: number) => ({
  name,
  value: `${hour} o'clock`,
  angle: hour * 30,
})
const dials = [
  numbered('Gain', 6),
  numbered('Bass', 4),
  numbered('Middle', 7),
  numbered('Treble', 5),
  clock('Tone', 2),
]

const unsorted = [
  {
    file: 'copper-lantern-road-live-at-the-old-mill-second-evening-remastered.gp5',
    unclear: 'The file names no artist. Is it The Paper Finches?',
    action: 'Set the artist',
  },
  {
    file: 'track_07_no_tags_exported_from_somewhere_2025_11_02_final_final.mp3',
    unclear: 'The file has no tags, so its song is not known.',
    action: 'Choose the song',
  },
  {
    file: 'Scan_of_a_songbook_pages_001_to_180.pdf',
    unclear: 'The pages are pictures, so the title of the book is not known.',
    action: 'Enter the title',
  },
]
</script>

<template>
  <section :aria-labelledby="`${id}-title`" class="flex flex-col gap-8">
    <div class="flex flex-col gap-1">
      <h2 :id="`${id}-title`" class="title-page">Copper Lantern Road</h2>
      <p class="text-muted-foreground">The Paper Finches</p>
    </div>

    <section :aria-labelledby="`${id}-have`" class="flex flex-col gap-3">
      <h3 :id="`${id}-have`" class="title-section">What you have</h3>
      <ul role="list" class="grid grid-cols-1 items-start gap-3 md:grid-cols-2 xl:grid-cols-3">
        <li v-for="item in material" :key="item.kind" class="flex min-w-0 flex-col gap-2">
          <div :data-kind="item.kind" :class="['flex flex-col gap-1 rounded-lg p-4', item.fill]">
            <p class="text-sm font-semibold">{{ item.name }}</p>
            <p data-name class="title-sub">{{ item.title }}</p>
          </div>
          <p v-if="'status' in item" :class="alertVariants({ variant: item.status })">
            {{ item.message }}
          </p>
        </li>
      </ul>
    </section>

    <section :aria-labelledby="`${id}-missing`" class="flex flex-col gap-3">
      <h3 :id="`${id}-missing`" class="title-section">What is missing</h3>
      <div
        data-missing
        class="flex flex-col items-start gap-2 rounded-lg border-2 border-dashed border-kind-lesson-line p-4 text-foreground"
      >
        <p class="text-sm font-semibold">Lesson</p>
        <p>No lesson covers the solo yet.</p>
        <button type="button" :class="buttonVariants({ variant: 'outline' })">Add a lesson</button>
      </div>
    </section>

    <section :aria-labelledby="`${id}-rig`" class="flex flex-col gap-3">
      <h3 :id="`${id}-rig`" class="title-section">Rig settings</h3>
      <p>Porch amplifier, from the left as on its panel.</p>
      <dl class="flex flex-wrap gap-4">
        <div
          v-for="dial in dials"
          :key="dial.name"
          data-dial
          class="flex w-20 flex-col items-center text-center"
        >
          <dt class="flex flex-col items-center font-semibold">
            <svg aria-hidden="true" viewBox="0 0 48 48" class="size-16 fill-none">
              <circle cx="24" cy="24" r="21" stroke-width="2" class="stroke-input" />
              <line
                x1="24"
                y1="24"
                x2="24"
                y2="7"
                stroke-width="4"
                stroke-linecap="round"
                class="stroke-foreground"
                :transform="`rotate(${dial.angle} 24 24)`"
              />
            </svg>
            <span>{{ dial.name }}</span>
          </dt>
          <dd>{{ dial.value }}</dd>
        </div>
      </dl>
    </section>

    <section :aria-labelledby="`${id}-sort`" class="flex flex-col gap-3">
      <h3 :id="`${id}-sort`" class="title-section">To sort</h3>
      <ul role="list" class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2">
        <li
          v-for="(entry, index) in unsorted"
          :key="entry.file"
          class="flex min-w-0 flex-col items-start gap-2 rounded-lg border border-border p-4"
        >
          <p :id="`${id}-file-${index}`" data-name class="max-w-full font-semibold wrap-anywhere">
            {{ entry.file }}
          </p>
          <p>{{ entry.unclear }}</p>
          <button
            type="button"
            :aria-describedby="`${id}-file-${index}`"
            :class="buttonVariants({ variant: 'outline' })"
          >
            {{ entry.action }}
          </button>
        </li>
      </ul>
    </section>
  </section>
</template>
