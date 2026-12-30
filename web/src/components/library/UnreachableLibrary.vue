<script setup lang="ts">
import type { components } from '../../api/schema'
import { alertVariants } from '../ui/alert'

// UnreachableLibrary says that the folder of a library cannot be reached, as when its disk is not mounted, and when it
// was read last. Nothing becomes missing by that.
defineProps<{ library: components['schemas']['LibraryUnreachable'] }>()

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
</script>

<template>
  <p data-unreachable :class="alertVariants({ variant: 'warning' })">
    <!-- One item of the box, so that the time stands in the line. -->
    <span class="min-w-0"
      >The library {{ library.name }} cannot be reached at the moment.
      <template v-if="library.last_read_at"
        >Its last good reading was on
        <time :datetime="library.last_read_at">{{
          dateTime.format(new Date(library.last_read_at))
        }}</time>.</template
      ><template v-else>It has not been read yet.</template></span
    >
  </p>
</template>
