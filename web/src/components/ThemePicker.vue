<script setup lang="ts">
import { useId } from 'vue'

import { useTheme, type ThemePreference } from '../composables/useTheme'

const theme = useTheme()
const group = useId()

const choices: { value: ThemePreference; label: string }[] = [
  { value: 'system', label: 'System' },
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
]
</script>

<template>
  <fieldset class="fieldset">
    <legend class="fieldset-legend">Theme</legend>
    <label
      v-for="choice in choices"
      :key="choice.value"
      class="label min-h-11 cursor-pointer justify-start gap-2"
    >
      <input
        type="radio"
        class="radio radio-sm"
        :name="group"
        :value="choice.value"
        :checked="theme.preference.value === choice.value"
        @change="theme.choose(choice.value)"
      />
      <span class="text-base-content">{{ choice.label }}</span>
    </label>
  </fieldset>
</template>
