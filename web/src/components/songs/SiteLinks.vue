<script setup lang="ts">
import { ExternalLink } from '@lucide/vue'
import { computed } from 'vue'

import type { components } from '../../api/schema'
import { buttonVariants } from '../ui/button'
import { searchedFor, siteAddress, type Missing } from './addresses'

// SiteLinks are the search sites of the user, each a link with the words of the search in its address. It opens in a new
// tab, and the site does not learn from where. ToneSmith itself asks the sites nothing. missing is the kind that the
// song lacks.
const {
  sites,
  words,
  missing = undefined,
} = defineProps<{
  sites: components['schemas']['SearchSite'][]
  words: string
  missing?: Missing
}>()

const links = computed(() =>
  sites.flatMap(({ name, url }) => {
    const href = siteAddress(url, words, missing)

    return href ? [{ name, href }] : []
  }),
)

const what = computed(() => (missing ? `a ${searchedFor[missing]}` : `“${words}”`))
</script>

<template>
  <ul v-if="links.length" role="list" aria-label="Search sites" class="flex flex-wrap gap-2">
    <!-- Two sites can have one name, so a site has no key but its place. -->
    <li v-for="(link, index) in links" :key="index" class="flex min-w-0">
      <a
        :href="link.href"
        target="_blank"
        rel="noopener noreferrer"
        :aria-label="`Search ${link.name} for ${what} in a new tab`"
        :class="[buttonVariants({ variant: 'outline' }), 'min-w-0']"
      >
        <ExternalLink />
        <span class="min-w-0 wrap-anywhere">{{ link.name }}</span>
      </a>
    </li>
  </ul>
</template>
