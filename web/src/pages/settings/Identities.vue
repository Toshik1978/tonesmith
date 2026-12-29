<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { useApi } from '../../api/client'
import { oidcFailureMessage } from '../../api/oidcFailures'
import type { components } from '../../api/schema'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import ProviderLinks from '../../components/ProviderLinks.vue'
import RecentSignInHint from '../../components/RecentSignInHint.vue'
import SignInAgain from '../../components/SignInAgain.vue'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { alternatives } from '../../composables/alternatives'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { rememberLinking, takeLinking } from '../../composables/providerTrip'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { usePageLoad } from '../../composables/usePageLoad'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useSignInProviders } from '../../composables/useSignInProviders'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'

// Identities is where a signed-in user sees the identities of identity providers that are linked to their account, one
// for each provider, links one and unlinks one. Linking leaves the application for the provider and ends on this page.
defineOptions({ name: 'SettingsIdentities' })

type LinkedIdentity = components['schemas']['LinkedIdentity']

const api = useApi()
const route = useRoute()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()
const {
  status: optionsStatus,
  providers,
  passwordSignIn,
  passkeys,
  load: loadProviders,
} = useSignInProviders()

const heading = ref<HTMLElement | null>(null)
const linkHeading = ref<HTMLElement | null>(null)

const {
  data: identities,
  loadError,
  load,
  retrying,
  retry,
} = usePageLoad(
  async () => {
    const answer = await api.GET('/api/v1/me/identities')
    if (answer.response.status === 401) {
      await sessionEnded()
    }

    return answer
  },
  'Your linked identities could not be loaded.',
  () => heading.value,
)

const providersRetry = useRetryLoad(
  loadProviders,
  () => linkHeading.value,
  () => heading.value,
)

// A link that did not work comes back with the code of what went wrong. That it needs a recent sign-in is answered with
// the way to sign in again, anything else in words.
const code = typeof route.query.error === 'string' ? route.query.error : ''
const failedLink = ref('')
const tooOld = ref<{ action: string; next: string } | null>(null)
const returnedFrom = ref('')

onMounted(async () => {
  const left = takeLinking(session.user.value?.id ?? '')
  if (code) {
    if (code === 'reconfirmation_required') {
      tooOld.value = { action: 'Linking', next: 'link the identity' }
    } else {
      failedLink.value = oidcFailureMessage(code)
    }
    await router.replace({ query: {} })
  } else {
    returnedFrom.value = left
  }
  await loadProviders()
})

// What was linked, once the list says so: whoever left and came back without linking is told nothing.
const linked = computed(() => {
  const identity = identities.value?.find((item) => item.provider_slug === returnedFrom.value)

  return identity ? `${identity.provider_name} is linked.` : ''
})

function leave(slug: string) {
  rememberLinking(slug, session.user.value?.id ?? '')
}

const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

function formatted(value: string) {
  return date.format(new Date(value))
}

// The providers that have no identity of this account yet.
const offered = computed(() => {
  const taken = new Set(identities.value?.map((identity) => identity.provider_slug))

  return providers.value.filter((provider) => !taken.has(provider.slug))
})

// Unlinking.
const asking = ref(false)
const chosen = ref<LinkedIdentity | null>(null)
const busy = ref(false)
const failure = ref('')

function question(identity: LinkedIdentity) {
  if (!busy.value) {
    chosen.value = identity
    asking.value = true
  }
}

// What the question says remains: the ways in that the page knows of. The server decides whether one does.
const remains = computed(() => {
  const user = session.user.value
  const enabled = new Set(providers.value.map((provider) => provider.slug))
  const ways = [
    ...(user?.has_password && passwordSignIn.value ? ['your password'] : []),
    ...(user?.has_passkey && passkeys.value ? ['a passkey'] : []),
    ...(identities.value ?? [])
      .filter((item) => item.id !== chosen.value?.id && enabled.has(item.provider_slug))
      .map((item) => item.provider_name),
  ]

  return alternatives(ways)
})

// What the question says of the other ways in.
const afterwards = computed(() => {
  if (optionsStatus.value === 'loading') {
    return 'It is still being checked what else signs you in.'
  }
  if (optionsStatus.value === 'failed') {
    return 'It could not be checked what else would sign you in.'
  }

  return remains.value
    ? `After this you can sign in with ${remains.value}.`
    : 'Nothing else would sign you in, so the identity is likely to be kept.'
})

async function unlink() {
  const identity = chosen.value
  if (busy.value || !identity) {
    return
  }

  busy.value = true
  failure.value = failedLink.value = returnedFrom.value = ''
  tooOld.value = null
  const answer = await ask(() =>
    api.DELETE('/api/v1/me/identities/{id}', { params: { path: { id: identity.id } } }),
  )
  if (answer.response?.ok) {
    toasts.success(`${identity.provider_name} is unlinked.`)
    // Whether the user could sign in again may have changed with it.
    await session.checkSignInAgain()
    await load()
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, `Unlinking ${identity.provider_name} failed.`)) {
    if (answer.error?.code === 'reconfirmation_required') {
      tooOld.value = { action: 'Unlinking', next: 'unlink the identity' }
    } else {
      failure.value = reasonOf(answer)
      // The page may be out of date: the identity is gone, or a way in that it counted on is.
      await Promise.all([load(), loadProviders()])
    }
  }
  busy.value = false
  await focusAfterAction(() => heading.value)
}
</script>

<template>
  <section aria-labelledby="identities-heading" class="flex flex-col gap-4">
    <h3 id="identities-heading" ref="heading" tabindex="-1" class="title-section">
      Linked identities
    </h3>
    <p>Sign in with an account that you have at an identity provider, one for each provider.</p>

    <!-- Always in the page, so that what appears in it is announced. -->
    <p role="status" :class="linked ? alertVariants({ variant: 'success' }) : 'sr-only'">
      {{ linked }}
    </p>
    <p v-if="failedLink" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failedLink }}
    </p>
    <SignInAgain v-if="tooOld" :action="tooOld.action" :next="tooOld.next" />
    <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failure }}
    </p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!identities" text="Loading your linked identities…" />
    <div v-if="identities" class="flex flex-col gap-8">
      <div data-identities>
        <p v-if="identities.length === 0">No identity is linked yet.</p>
        <ul
          v-else
          role="list"
          aria-labelledby="identities-heading"
          class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
        >
          <li
            v-for="identity in identities"
            :key="identity.id"
            class="flex flex-col gap-2 rounded-lg border border-border p-4"
          >
            <h4 class="title-sub">{{ identity.provider_name }}</h4>
            <dl
              class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
            >
              <template v-if="identity.email_hint">
                <dt class="font-semibold">Email</dt>
                <dd class="break-all">{{ identity.email_hint }}</dd>
              </template>
              <dt class="font-semibold">Linked</dt>
              <dd>
                <time :datetime="identity.linked_at">{{ formatted(identity.linked_at) }}</time>
              </dd>
              <dt class="font-semibold">Last used</dt>
              <dd>
                <time v-if="identity.last_used_at" :datetime="identity.last_used_at">{{
                  formatted(identity.last_used_at)
                }}</time>
                <template v-else>Never</template>
              </dd>
            </dl>
            <div>
              <button
                v-unavailable="busy"
                type="button"
                :class="buttonVariants({ variant: 'outline' })"
                :aria-label="`Unlink ${identity.provider_name}`"
                @click="question(identity)"
              >
                Unlink
              </button>
            </div>
          </li>
        </ul>
      </div>

      <section aria-labelledby="link-heading" class="flex flex-col gap-3">
        <h4 id="link-heading" ref="linkHeading" tabindex="-1" class="title-sub">
          Link an identity
        </h4>
        <LoadingMessage v-if="optionsStatus === 'loading'" text="Loading the identity providers…" />
        <LoadFailure
          v-else-if="optionsStatus === 'failed'"
          message="The identity providers could not be loaded."
          :busy="providersRetry.retrying.value"
          @retry="providersRetry.retry"
        />
        <p v-else-if="providers.length === 0">
          No identity provider is set up. Ask an administrator to add one.
        </p>
        <p v-else-if="offered.length === 0">
          You have linked an identity of every provider that is set up.
        </p>
        <template v-else>
          <p>You sign in at the provider and come back here with the identity linked.</p>
          <RecentSignInHint action="Linking" />
          <ProviderLinks :providers="offered" intent="link" action="Link" @follow="leave" />
        </template>
      </section>
    </div>

    <ConfirmDialog
      v-model:open="asking"
      :title="`Unlink ${chosen?.provider_name}?`"
      confirm="Unlink"
      @confirm="unlink"
    >
      <p>
        {{ chosen?.provider_name }} no longer signs you in until you link it again, and your other
        sessions end.
      </p>
      <p>{{ afterwards }}</p>
    </ConfirmDialog>
  </section>
</template>
