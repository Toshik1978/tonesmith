<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import DetailDialog from '../DetailDialog.vue'
import SignInAgain from '../SignInAgain.vue'
import RedirectAddress from './RedirectAddress.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { checkboxClass, inputClass } from '../ui/field'

type Provider = components['schemas']['Provider']

// ProviderDialog is where an administrator adds an identity provider or changes one. The issuer is the provider itself,
// so it is set once: a change does not send it. Whether a provider is enabled is chosen when it is added, and changed
// afterwards on the page, which asks before it takes a way to sign in away. The client secret is write-only: the dialog
// says whether one is set, sends a new one that was typed, and forgets it as soon as it is on its way.
const { provider, knownAddress, reload } = defineProps<{
  // provider is the one to change; without one the dialog adds a provider.
  provider: Provider | undefined
  // knownAddress is a redirect address that the server has named for some provider, if there is one.
  knownAddress: string | undefined
  // reload has the page list the providers again.
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })
// gone says that the provider of the dialog is no more, and with it the control that opened the dialog.
const emit = defineEmits<{ gone: [] }>()

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

// The fields of the form, in the order the page shows them, which is the order in which a refused one is focused.
const names = ['display_name', 'slug', 'issuer', 'client_id', 'client_secret', 'scopes'] as const
type Name = (typeof names)[number]

// The scopes that the server takes when none are given.
const defaultScopes = 'openid email profile'
// The form that a slug has, as the contract states it: an address is shown only for one that the server would take.
const slugForm = /^[a-z0-9-]{1,40}$/

const values = reactive<Record<Name, string>>({
  display_name: '',
  slug: '',
  issuer: '',
  client_id: '',
  client_secret: '',
  scopes: '',
})
const enabled = ref(true)
const errors = ref<Partial<Record<string, string>>>({})
const failure = ref('')
// Set when the server refused the change because the sign-in is too old.
const tooOld = ref(false)
const busy = ref(false)
// Set when a refusal cost the client secret that was typed, which has to be typed again.
const secretDropped = ref(false)

const form = ref<HTMLFormElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const inputs: Partial<Record<Name, HTMLInputElement>> = {}

const id = useId()
const ids = {
  input: (name: Name) => `${id}-${name}`,
  hint: (name: Name) => `${id}-${name}-hint`,
  error: (name: Name) => `${id}-${name}-error`,
}

const fields = computed(() => [
  {
    name: 'display_name' as const,
    label: 'Name',
    required: true,
    type: 'text',
    hint: 'Shown on the button that signs in.',
  },
  {
    name: 'slug' as const,
    label: 'Slug',
    required: true,
    type: 'text',
    hint: 'Up to 40 lower-case letters, digits and hyphens. It is part of the redirect address.',
  },
  {
    name: 'issuer' as const,
    label: 'Issuer URL',
    required: true,
    type: 'url',
    hint: provider
      ? 'It cannot be changed. For another issuer, add a new provider.'
      : 'The HTTPS issuer URL of the provider. It cannot be changed afterwards.',
  },
  { name: 'client_id' as const, label: 'Client ID', required: true, type: 'text', hint: '' },
  {
    name: 'client_secret' as const,
    label: provider ? 'New client secret' : 'Client secret',
    required: false,
    type: 'password',
    hint: secretHint.value,
  },
  {
    name: 'scopes' as const,
    label: 'Scopes',
    required: false,
    type: 'text',
    hint: 'Separated by spaces, openid among them.',
  },
])

const secretHint = computed(() => {
  if (secretDropped.value) {
    return 'Type the client secret again: it was not kept.'
  }
  if (!provider) {
    return 'It is stored encrypted and never shown. Nobody can sign in with a provider that has none.'
  }

  return provider.client_secret_set
    ? 'A client secret is set. Leave this empty to keep it; it is never shown.'
    : 'No client secret is set, so nobody can sign in with this provider. Give one.'
})

const address = computed(() => {
  if (!slugForm.test(values.slug)) {
    return ''
  }

  // The address is the public one of the instance with the slug in its path. The server names it whole for a stored
  // provider; before there is one, this page is at the public address, the only one that the service answers.
  return knownAddress
    ? `${knownAddress.split('/').slice(0, -2).join('/')}/${values.slug}/callback`
    : `${window.location.origin}/auth/oidc/${values.slug}/callback`
})

const slugChanged = computed(() => provider !== undefined && values.slug !== provider.slug)

// Each opening of the dialog is a showing of its own, which starts from the provider shown or from an empty form. A
// refusal that arrives in a later one is not shown in it.
let showing = 0

watch(
  open,
  (isOpen) => {
    showing++
    values.client_secret = ''
    if (!isOpen) {
      return
    }
    values.display_name = provider?.display_name ?? ''
    values.slug = provider?.slug ?? ''
    values.issuer = provider?.issuer ?? ''
    values.client_id = provider?.client_id ?? ''
    values.scopes = provider ? provider.scopes.join(' ') : defaultScopes
    enabled.value = true
    errors.value = {}
    failure.value = ''
    tooOld.value = false
    secretDropped.value = false
  },
  { immediate: true },
)

onBeforeUnmount(() => (values.client_secret = ''))

function describedBy(name: Name, hint: string) {
  const described = [errors.value[name] && ids.error(name), hint && ids.hint(name)].filter(Boolean)

  return described.join(' ') || undefined
}

async function refuse(answer: PageAnswer<unknown>) {
  const code = answer.error?.code
  // There is nothing left to edit: the list, read anew, is where the administrator carries on.
  if (code === 'not_found') {
    toasts.error(reasonOf(answer))
    open.value = false
    await reload()
    emit('gone')

    return
  }
  if (code === 'reconfirmation_required') {
    tooOld.value = true

    return
  }
  // A message about one item of a list, such as scopes.1, belongs to the field of the list.
  const messages: Partial<Record<string, string>> = {}
  for (const [field, message] of Object.entries(fieldErrors(answer.error))) {
    messages[field.split('.')[0]!] ??= message
  }
  if (code === 'slug_taken') {
    messages.slug = reasonOf(answer)
  }
  errors.value = messages

  const first = names.find((name) => messages[name])
  if (!first) {
    failure.value = reasonOf(answer)
  }
  if (first) {
    await focusRefused(
      () => form.value,
      () => inputs[first] ?? null,
    )
  }
}

async function save() {
  if (busy.value) {
    return
  }

  busy.value = true
  errors.value = {}
  failure.value = ''
  tooOld.value = false
  secretDropped.value = false
  const mine = showing
  const secret = values.client_secret
  values.client_secret = ''

  const change = {
    slug: values.slug,
    display_name: values.display_name,
    client_id: values.client_id,
    scopes: values.scopes.split(/\s+/).filter(Boolean),
    ...(secret === '' ? {} : { client_secret: secret }),
  }
  const changed = provider
  const answer = await ask(() =>
    changed
      ? api.PUT('/api/v1/admin/identity-providers/{id}', {
          params: { path: { id: changed.id } },
          body: change,
        })
      : api.POST('/api/v1/admin/identity-providers', {
          body: { ...change, issuer: values.issuer, enabled: enabled.value },
        }),
  )

  if (answer.response?.ok) {
    toasts.success(
      changed
        ? `${change.display_name} is saved.`
        : `${change.display_name} is added. Register its redirect address at the provider.`,
    )
    if (mine === showing) {
      open.value = false
    }
    await reload()
  } else if (answer.response?.status === 401) {
    open.value = false
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, 'Saving the identity provider failed.', { closed: mine !== showing })
  ) {
    secretDropped.value = secret !== ''
    await refuse(answer)
  }
  busy.value = false
  if (mine === showing) {
    await focusAfterAction(() => button.value)
  }
}
</script>

<template>
  <DetailDialog
    v-model:open="open"
    :title="provider ? `Edit ${provider.display_name}` : 'Add identity provider'"
  >
    <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
      <SignInAgain v-if="tooOld" action="Saving an identity provider" next="save it again" />
      <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
        {{ failure }}
      </p>

      <div v-for="field in fields" :key="field.name" class="flex flex-col gap-1">
        <label :for="ids.input(field.name)" class="font-semibold"
          >{{ field.label
          }}<span v-if="field.required" aria-hidden="true" class="font-normal">
            (required)</span
          ></label
        >
        <p
          v-if="field.hint"
          :id="ids.hint(field.name)"
          data-hint
          class="text-sm text-muted-foreground"
        >
          {{ field.hint }}
        </p>
        <input
          :id="ids.input(field.name)"
          :ref="(element) => void (inputs[field.name] = element as HTMLInputElement)"
          v-model="values[field.name]"
          :name="field.name"
          :type="field.type"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          :required="field.required"
          :class="inputClass"
          :readonly="busy || (field.name === 'issuer' && provider !== undefined)"
          :aria-invalid="errors[field.name] ? 'true' : undefined"
          :aria-describedby="describedBy(field.name, field.hint)"
        />
        <p v-if="errors[field.name]" :id="ids.error(field.name)" class="text-destructive">
          {{ errors[field.name] }}
        </p>
      </div>

      <label v-if="!provider" class="flex min-h-11 items-center gap-2">
        <input v-model="enabled" name="enabled" type="checkbox" :class="checkboxClass" />
        Enabled, so that people can sign in with it
      </label>

      <p v-if="slugChanged" data-slug-changed :class="alertVariants({ variant: 'warning' })">
        A new slug changes the redirect address. Register the new address at the provider before you
        save, or signing in through it fails.
      </p>
      <RedirectAddress v-if="address" :url="address" />
      <p v-else class="text-sm text-muted-foreground">
        The redirect address to register at the provider is shown here once the slug is typed.
      </p>

      <div class="flex flex-wrap gap-2">
        <button ref="button" v-unavailable="busy" type="submit" :class="buttonVariants()">
          {{ provider ? 'Save provider' : 'Add provider' }}
        </button>
        <button type="button" :class="buttonVariants({ variant: 'ghost' })" @click="open = false">
          Cancel
        </button>
      </div>
    </form>
  </DetailDialog>
</template>
