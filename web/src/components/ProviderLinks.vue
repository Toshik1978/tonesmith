<script setup lang="ts">
import { computed } from 'vue'

import { useSession } from '../composables/useSession'
import type { PublicProvider } from '../composables/useSignInProviders'
import { buttonVariants } from './ui/button'

// ProviderLinks lists the identity providers as links that start a sign-in at the server: to sign in, to link an
// identity to the signed-in user's account, or to join with an invite (startOidc in api/openapi.yaml).
//
// Starting is a navigation of the browser, never a form post or a request of the page: the server answers with a
// redirect to the provider's own site, which the content security policy lets no form follow. The server starts the
// linking of an identity only when the browser says that a page of this site asked for it, so such a link works here
// and nowhere else. A link also names the user the page was loaded for, as every request that changes something does in
// a header (api/expectedUser.ts), which a navigation cannot carry. An invite is named by nothing: the address reaches
// the logs of proxies and the history of the browser, and the server takes the invite from the cookie that it set when
// the page inspected the link, which the page does again on the way out.
const props = defineProps<{
  providers: PublicProvider[]
  intent: 'signin' | 'link' | 'invite'
  // action starts the text of each link, ahead of the provider's name, such as "Sign in with".
  action: string
}>()
const emit = defineEmits<{
  // the browser is about to leave for the provider with this slug, by the click event.
  follow: [slug: string, event: MouseEvent]
}>()

const session = useSession()

const links = computed(() =>
  props.providers.map((provider) => {
    const query = new URLSearchParams({ intent: props.intent })
    const expected = session.user.value?.id
    if (props.intent === 'link' && expected) {
      query.set('expected_user', expected)
    }

    return {
      slug: provider.slug,
      label: `${props.action} ${provider.display_name}`,
      href: `/auth/oidc/${encodeURIComponent(provider.slug)}/start?${query.toString()}`,
    }
  }),
)
</script>

<template>
  <ul v-if="links.length > 0" role="list" class="flex flex-col gap-2">
    <li v-for="link in links" :key="link.slug">
      <a
        :href="link.href"
        :class="[buttonVariants({ variant: 'outline' }), 'w-full wrap-anywhere']"
        @click="emit('follow', link.slug, $event)"
        >{{ link.label }}</a
      >
    </li>
  </ul>
</template>
