<script setup lang="ts">
import { ExternalLink } from '@lucide/vue'
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { blockLinkClass } from '../ui/link'
import SongBlock from './SongBlock.vue'

// SongLink is a link that the user keeps with a song. It opens in a new tab, and the other site does not learn from
// where. The host stands with the name, as the name can say anything. An address that is not one of the web is only text,
// whatever the server let through, as a script in it would run here.
const { link } = defineProps<{ link: components['schemas']['SongLink'] }>()

const address = computed(() => {
  const url = URL.canParse(link.url) ? new URL(link.url) : null

  return url && ['http:', 'https:'].includes(url.protocol) ? url : null
})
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
        <span class="min-w-0 wrap-anywhere">{{ link.name || address.host }}</span>
      </a>
      <p v-else>{{ link.name || link.url }}</p>
    </div>
    <p v-if="address && link.name" class="text-sm wrap-anywhere">{{ address.host }}</p>
  </SongBlock>
</template>
