<script setup lang="ts">
import { useId } from 'vue'

// A sample with made-up data of the rig settings of a song, which tries the visual rules that later features will follow:
// the filled block of a rig, and dials for knobs. Its end-to-end tests are in web/e2e/components.spec.ts. It exists only
// under the Vite development server (see the dev routes in router.ts) and is not part of the built application. It goes
// when real pages cover it, with Rigs and generated settings.

const id = useId()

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
</script>

<template>
  <section :aria-labelledby="`${id}-title`" class="flex flex-col gap-8">
    <div class="flex flex-col gap-1">
      <h2 :id="`${id}-title`" class="title-page">Copper Lantern Road</h2>
      <p class="text-muted-foreground">The Paper Finches</p>
    </div>

    <section :aria-labelledby="`${id}-rig`" class="flex flex-col gap-3">
      <h3 :id="`${id}-rig`" class="title-section">Rig settings</h3>
      <div
        data-kind="rig"
        class="flex flex-col gap-1 rounded-lg bg-kind-rig p-4 text-kind-rig-foreground"
      >
        <p class="text-sm font-semibold">Rig</p>
        <p class="title-sub">Porch amplifier, warm crunch</p>
      </div>
      <p>From the left as on the panel.</p>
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
  </section>
</template>
