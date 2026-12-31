<script setup lang="ts">
import { ExternalLink } from '@lucide/vue'
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { blockLinkClass } from '../ui/link'
import { webAddress } from './addresses'
import SongBlock from './SongBlock.vue'

// SongLink is a link that the user keeps with a song. It opens in a new tab, and the other site does not learn from
// where. The host stands with the name, as the name can say anything. An address that is not one of the web is only text,
// whatever the server let through. The page changes or deletes the link when its buttons ask for it.
const { link } = defineProps<{
  link: components['schemas']['SongLink']
  // busy says that something of the song is being changed, and failure why this link was not deleted.
  busy: boolean
  failure: string
}>()

const emit = defineEmits<{ change: []; remove: [button: HTMLElement] }>()

const address = computed(() => webAddress(link.url))
const title = computed(() => link.name || address.value?.host || link.url)
</script>

<template>
  <SongBlock :kind="link.kind === 'page' ? 'link' : link.kind">
    <div data-name class="title-sub">
      <a
        v-if="address"
        :href="address.href"
        target="_blank"
        rel="noopener noreferrer"
        :aria-label="`Open ${link.name ? `${link.name} at ` : ''}${address.host} in a new tab`"
        :class="[blockLinkClass, 'gap-2']"
      >
        <ExternalLink class="size-4 shrink-0" />
        <span class="min-w-0 wrap-anywhere">{{ title }}</span>
      </a>
      <p v-else>{{ title }}</p>
    </div>
    <p v-if="address && link.name" class="text-sm wrap-anywhere">{{ address.host }}</p>
    <template #status>
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>
      <div class="flex flex-wrap gap-2">
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-label="`Change ${title}`"
          @click="emit('change')"
        >
          Change
        </button>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          :aria-label="`Delete ${title}`"
          @click="emit('remove', $event.currentTarget as HTMLElement)"
        >
          Delete
        </button>
      </div>
    </template>
  </SongBlock>
</template>
