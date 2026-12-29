<script setup lang="ts">
import { useId } from 'vue'

import { useTheme, type ThemePreference } from '../composables/useTheme'
import { radioClass } from './ui/field'

const theme = useTheme()
const group = useId()

const choices: { value: ThemePreference; label: string }[] = [
  { value: 'system', label: 'System' },
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
]
</script>

<template>
  <fieldset class="min-w-0">
    <legend class="font-semibold">Theme</legend>
    <label
      v-for="choice in choices"
      :key="choice.value"
      class="flex min-h-11 cursor-pointer items-center gap-2"
    >
      <input
        type="radio"
        :class="radioClass"
        :name="group"
        :value="choice.value"
        :checked="theme.preference.value === choice.value"
        @change="theme.choose(choice.value)"
      />
      <span>{{ choice.label }}</span>
    </label>
  </fieldset>
</template>
