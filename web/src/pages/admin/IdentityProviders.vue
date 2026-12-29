<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import ProviderDialog from '../../components/admin/ProviderDialog.vue'
import RedirectAddress from '../../components/admin/RedirectAddress.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import SignInAgain from '../../components/SignInAgain.vue'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { linkClass } from '../../components/ui/link'

defineOptions({ name: 'AdminIdentityProviders' })

type Provider = components['schemas']['Provider']

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

// null until the first answer, which is not the same as none.
const providers = ref<Provider[] | null>(null)
const loadError = ref('')
// Another try cannot help against a refusal.
const refused = ref(false)

const heading = ref<HTMLElement | null>(null)
const id = useId()
const titleId = (provider: Provider) => `${id}-${provider.id}`

// load fetches the providers. A load that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { data, response, error } = await ask(() => api.GET('/api/v1/admin/identity-providers'))
  if (data) {
    return () => {
      providers.value = data
      loadError.value = ''
    }
  }
  if (response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    refused.value = response?.status === 403
    loadError.value = refused.value
      ? reasonOf({ response, error })
      : 'The identity providers could not be loaded.'
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

// The dialog adds a provider when selectedId names none.
const selectedId = ref('')
const dialogOpen = ref(false)
const selected = computed(() => providers.value?.find((item) => item.id === selectedId.value))
const knownAddress = computed(
  () => providers.value?.find((item) => item.redirect_uri)?.redirect_uri,
)

function edit(provider?: Provider) {
  selectedId.value = provider?.id ?? ''
  dialogOpen.value = true
}

const busy = ref(false)
// What the server refused to do with a provider, said at that provider.
const failure = ref<{ id: string; reason: string; code?: string } | null>(null)

// The question before a provider stops signing people in.
const asking = ref(false)
const question = ref<{ action: 'disable' | 'delete'; provider: Provider } | null>(null)
// The button that started the change, which has the focus again once it is answered.
let trigger: HTMLElement | null = null

function buttonOf(event: Event) {
  return event.currentTarget instanceof HTMLElement ? event.currentTarget : null
}

function confirmFirst(action: 'disable' | 'delete', provider: Provider, event: Event) {
  if (busy.value) {
    return
  }
  trigger = buttonOf(event)
  question.value = { action, provider }
  asking.value = true
}

// perform sends one change of a provider and says how it went.
async function perform(provider: Provider, send: () => Promise<PageAnswer<unknown>>, done: string) {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = null
  const answer = await ask(send)
  if (answer.response?.status === 401) {
    busy.value = false
    await sessionEnded()

    return
  }

  const accepted = answer.response?.ok === true
  if (accepted) {
    toasts.success(done)
  } else if (toldElsewhere(answer, `Changing ${provider.display_name} failed.`)) {
    busy.value = false

    return
  }
  await load()
  if (!accepted) {
    if (providers.value?.some((item) => item.id === provider.id)) {
      failure.value = {
        id: provider.id,
        reason: reasonOf(answer),
        code: answer.error?.code,
      }
    } else {
      toasts.error(reasonOf(answer))
    }
  }
  busy.value = false
  await focusAfterAction(
    () => trigger,
    () => heading.value,
  )
}

function setEnabled(provider: Provider, enabled: boolean) {
  const { slug, display_name, client_id, scopes } = provider

  return perform(
    provider,
    () =>
      api.PUT('/api/v1/admin/identity-providers/{id}', {
        params: { path: { id: provider.id } },
        // Without a client secret, the stored one stays.
        body: { slug, display_name, client_id, scopes, enabled },
      }),
    `${display_name} is ${enabled ? 'enabled' : 'disabled'}.`,
  )
}

// toggle is the one button that disables an enabled provider, after asking, and enables a disabled one. It stays the
// same element when the provider changes, so that the focus it holds stays with it.
function toggle(provider: Provider, event: Event) {
  if (provider.enabled) {
    return confirmFirst('disable', provider, event)
  }
  trigger = buttonOf(event)

  return setEnabled(provider, true)
}

function confirmed() {
  if (!question.value) {
    return
  }
  const { action, provider } = question.value
  if (action === 'disable') {
    return setEnabled(provider, false)
  }

  return perform(
    provider,
    () =>
      api.DELETE('/api/v1/admin/identity-providers/{id}', {
        params: { path: { id: provider.id } },
      }),
    `${provider.display_name} is deleted.`,
  )
}
</script>

<template>
  <section aria-labelledby="providers-heading" class="flex flex-col gap-4">
    <h3 id="providers-heading" ref="heading" tabindex="-1" class="title-section">
      Identity providers
    </h3>
    <p>
      OpenID Connect providers that people can sign in with once they have linked their identity.
    </p>

    <LoadFailure
      v-if="loadError"
      :message="loadError"
      :retry="!refused"
      :busy="retrying"
      @retry="retry"
    />
    <LoadingMessage v-if="!providers && !loadError" text="Loading the identity providers…" />

    <template v-if="providers">
      <div>
        <button type="button" :class="buttonVariants()" @click="edit()">
          Add identity provider
        </button>
      </div>

      <EmptyState
        v-if="providers.length === 0"
        :level="4"
        title="No identity provider yet"
        description="Add one, and people can link their identity and sign in with it."
      />
      <ul
        v-else
        role="list"
        aria-labelledby="providers-heading"
        class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
      >
        <li
          v-for="provider in providers"
          :key="provider.id"
          class="flex flex-col gap-2 rounded-lg border border-border p-4"
        >
          <h4 :id="titleId(provider)" class="title-sub">
            {{ provider.display_name }}
          </h4>
          <template v-if="failure?.id === provider.id">
            <SignInAgain
              v-if="failure.code === 'reconfirmation_required'"
              action="Changing an identity provider"
              next="change it again"
            />
            <p v-else role="alert" :class="alertVariants({ variant: 'destructive' })">
              {{ failure.reason }}
            </p>
            <RouterLink
              v-if="failure.code === 'password_sign_in_off'"
              :to="{ name: 'admin-instance' }"
              :class="linkClass"
              >Go to Instance settings</RouterLink
            >
          </template>
          <dl
            class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
          >
            <dt class="font-semibold">Status</dt>
            <dd>{{ provider.enabled ? 'Enabled' : 'Disabled' }}</dd>
            <dt class="font-semibold">Issuer</dt>
            <dd class="break-all">{{ provider.issuer }}</dd>
            <dt class="font-semibold">Slug</dt>
            <dd class="break-all">{{ provider.slug }}</dd>
            <dt class="font-semibold">Client ID</dt>
            <dd class="break-all">{{ provider.client_id }}</dd>
            <dt class="font-semibold">Client secret</dt>
            <dd data-secret>{{ provider.client_secret_set ? 'Set' : 'Not set' }}</dd>
            <dt class="font-semibold">Scopes</dt>
            <dd class="wrap-anywhere">{{ provider.scopes.join(' ') }}</dd>
          </dl>
          <p v-if="!provider.client_secret_set" :class="alertVariants({ variant: 'warning' })">
            Nobody can sign in with this provider until it has a client secret.
          </p>
          <RedirectAddress
            v-if="provider.redirect_uri"
            :url="provider.redirect_uri"
            :described-by="titleId(provider)"
          />
          <div class="flex flex-wrap gap-2">
            <button
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(provider)"
              @click="edit(provider)"
            >
              Edit
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(provider)"
              @click="toggle(provider, $event)"
            >
              {{ provider.enabled ? 'Disable' : 'Enable' }}
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-describedby="titleId(provider)"
              @click="confirmFirst('delete', provider, $event)"
            >
              Delete
            </button>
          </div>
        </li>
      </ul>
    </template>

    <ConfirmDialog
      v-model:open="asking"
      :title="`${question?.action === 'delete' ? 'Delete' : 'Disable'} ${question?.provider.display_name ?? ''}?`"
      :confirm="question?.action === 'delete' ? 'Delete provider' : 'Disable'"
      @confirm="confirmed"
    >
      <p v-if="question?.action === 'delete'">
        The identities that people linked through it and its client secret are removed, and nobody
        can sign in with it any more. Everybody who linked one is signed out, except you. This
        cannot be undone.
      </p>
      <p v-else>
        Nobody can sign in, link or join with it until it is enabled again. Linked identities are
        kept, but everybody who has one is signed out, except you.
      </p>
    </ConfirmDialog>
    <ProviderDialog
      v-model:open="dialogOpen"
      :provider="selected"
      :known-address="knownAddress"
      :reload="load"
      @gone="focusAfterAction(() => heading)"
    />
  </section>
</template>
