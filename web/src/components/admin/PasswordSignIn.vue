<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import ConfirmDialog from '../ConfirmDialog.vue'
import LoadFailure from '../LoadFailure.vue'
import LoadingMessage from '../LoadingMessage.vue'
import SignInAgain from '../SignInAgain.vue'

// PasswordSignIn is the administrators' switch for password sign-in. The server says whether it is on, why it would
// refuse to turn it off for this administrator, and how many users could not sign in while it is off; the question
// before turning it off names that number as it is then. Turning it on loses nothing and needs no question.
type Status = components['schemas']['PasswordSignInStatus']

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const status = ref<Status | null>(null)
const loadError = ref('')
// Another try cannot help against a refusal.
const forbidden = ref(false)
const failure = ref('')
// Set when the server refused the change because the sign-in is too old.
const tooOld = ref(false)
const busy = ref(false)
const asking = ref(false)

const heading = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const headingId = useId()

// load reads the state; a load that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { data, response, error } = await ask(() => api.GET('/api/v1/admin/password-sign-in'))
  if (data) {
    return () => {
      status.value = data
      loadError.value = ''
    }
  }
  if (response?.status === 401) {
    await sessionEnded()
  }

  return () => {
    forbidden.value = response?.status === 403
    loadError.value = forbidden.value
      ? reasonOf({ response, error })
      : 'The state of password sign-in could not be loaded.'
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

const affected = computed(() => {
  const count = status.value?.users_without_identity ?? 0
  if (count === 0) {
    return 'Every active user has a passkey or a linked identity at an enabled provider.'
  }

  const who = count === 1 ? '1 active user has' : `${count} active users have`

  return `${who} neither a passkey nor a linked identity at an enabled provider, and could not sign in until password sign-in is on again.`
})

// question reads the state anew, so that it names what is true when it is asked.
async function question() {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = ''
  await load()
  busy.value = false
  if (!loadError.value && status.value?.enabled && !status.value.refusal) {
    asking.value = true
  } else {
    await focusAfterAction(
      () => button.value,
      () => heading.value,
    )
  }
}

async function set(value: boolean) {
  if (busy.value) {
    return
  }

  busy.value = true
  failure.value = ''
  tooOld.value = false
  const answer = await ask(() =>
    api.PUT('/api/v1/admin/settings/{key}', {
      params: { path: { key: 'auth.password_sign_in' } },
      body: { value },
    }),
  )
  if (answer.response?.status === 401) {
    busy.value = false
    await sessionEnded()

    return
  }

  if (answer.response?.ok) {
    toasts.success(`Password sign-in is turned ${value ? 'on' : 'off'}.`)
    // Whether this user could sign in again may have changed with it.
    await session.checkSignInAgain()
  } else if (toldElsewhere(answer, `Turning password sign-in ${value ? 'on' : 'off'} failed.`)) {
    busy.value = false

    return
  } else if (answer.error?.code === 'reconfirmation_required') {
    tooOld.value = true
  } else {
    failure.value = reasonOf(answer)
  }
  await load()
  busy.value = false
  await focusAfterAction(() => heading.value)
}
</script>

<template>
  <section :aria-labelledby="headingId" class="flex flex-col gap-3">
    <h4 :id="headingId" ref="heading" tabindex="-1" class="font-semibold">Password sign-in</h4>

    <LoadFailure
      v-if="loadError"
      :message="loadError"
      :retry="!forbidden"
      :busy="retrying"
      @retry="retry"
    />
    <LoadingMessage v-else-if="!status" text="Loading how password sign-in is set…" />
    <SignInAgain v-if="tooOld" action="Changing password sign-in" next="change it again" />
    <p v-if="failure" role="alert" class="alert alert-error">{{ failure }}</p>

    <template v-if="status">
      <p data-state>
        Password sign-in is <strong>{{ status.enabled ? 'on' : 'off' }}</strong>.
      </p>

      <template v-if="status.enabled">
        <p>
          While it is off, nobody can sign in with a password, set or change one, or get a reset
          link. People sign in with a passkey or an identity provider. Stored passwords are kept.
        </p>
        <p data-affected>{{ affected }}</p>
        <p>
          If nobody can sign in while it is off, whoever runs the server turns it on again with
          <code class="wrap-anywhere">tonesmith admin enable-password-sign-in</code>.
        </p>
        <div v-if="status.refusal === 'no_enabled_provider'" data-refusal>
          <p>It cannot be turned off while no identity provider is enabled. Add or enable one.</p>
          <RouterLink
            :to="{ name: 'admin-providers' }"
            class="link inline-flex min-h-11 items-center"
            >Go to Identity providers</RouterLink
          >
        </div>
        <div v-else-if="status.refusal === 'admin_identity_required'" data-refusal>
          <p>
            You cannot turn it off, as you could not sign in yourself afterwards. Link an identity
            or add a passkey first.
          </p>
          <div class="flex flex-wrap gap-x-4">
            <RouterLink :to="{ name: 'identities' }" class="link inline-flex min-h-11 items-center"
              >Go to Linked identities</RouterLink
            >
            <RouterLink :to="{ name: 'security' }" class="link inline-flex min-h-11 items-center"
              >Go to Security</RouterLink
            >
          </div>
        </div>
        <div v-else>
          <button
            ref="button"
            v-unavailable="busy"
            type="button"
            class="btn min-h-11"
            @click="question"
          >
            Turn off password sign-in
          </button>
        </div>
      </template>

      <template v-else>
        <p>
          Passwords are kept and work again when it is turned on. If nobody can sign in, whoever
          runs the server turns it on with
          <code class="wrap-anywhere">tonesmith admin enable-password-sign-in</code>.
        </p>
        <div>
          <button
            v-unavailable="busy"
            type="button"
            class="btn btn-primary min-h-11"
            @click="set(true)"
          >
            Turn on password sign-in
          </button>
        </div>
      </template>
    </template>

    <ConfirmDialog
      v-model:open="asking"
      title="Turn off password sign-in?"
      confirm="Turn it off"
      @confirm="set(false)"
    >
      <p>{{ affected }}</p>
      <p>
        Nobody signs in with a password until it is turned on again, here or with
        <code class="wrap-anywhere">tonesmith admin enable-password-sign-in</code> on the server.
        Sessions that exist stay.
      </p>
    </ConfirmDialog>
  </section>
</template>
