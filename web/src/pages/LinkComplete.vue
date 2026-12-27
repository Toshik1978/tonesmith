<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'

import { useApi } from '../api/client'
import { passwordHint } from '../api/passwordRules'
import { fieldErrors } from '../api/problems'
import type { components } from '../api/schema'
import CodeStep from '../components/CodeStep.vue'
import LoadFailure from '../components/LoadFailure.vue'
import LoadingMessage from '../components/LoadingMessage.vue'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf } from '../composables/pageRequest'
import { useEnterApp } from '../composables/useEnterApp'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { vUnavailable } from '../directives/unavailable'

type LinkInfo = components['schemas']['LinkInfo']

// The page is in one of these states: checking the token, the token's link is open, the link is gone (expired, used,
// unknown or missing), the server could not check it (unchecked), or a user is signed in in this browser (occupied).
// After a reset, an account with an authenticator app is asked for a code (code); when that sign-in is over (lapsed), the
// link is used up, so the user signs in from the sign-in page. A reset leaves the passkeys of the account, which are
// shown before the application is (remaining).
type State =
  'checking' | 'open' | 'gone' | 'unchecked' | 'occupied' | 'code' | 'lapsed' | 'remaining'

const api = useApi()
const route = useRoute()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()

const state = ref<State>('checking')
const link = ref<LinkInfo | null>(null)
const displayName = ref('')
const password = ref('')
const submitting = ref(false)
const nameError = ref('')
const passwordError = ref('')
const formError = ref('')

const headingElement = ref<HTMLElement | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)

const ids = {
  email: useId(),
  name: useId(),
  nameError: useId(),
  password: useId(),
  passwordError: useId(),
  passwordHint: useId(),
}

// The token stays in memory only: it goes to the server in a request body, and never into the address, the history,
// storage or a log.
let token = ''

const {
  failed: accountNotLoaded,
  enter,
  retrying: entering,
  retry: enterAgain,
} = useEnterApp(
  () => '/',
  () => headingElement.value,
  showRemaining,
)

// The passkeys that a reset has left, null until they are loaded.
const remaining = ref<components['schemas']['Passkey'][] | null>(null)
const remainingFailed = ref(false)
const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

// A reset is what a user asks for who fears that somebody else got into the account, and whoever did may have added a
// passkey, which still signs in. So the user is shown those there are.
async function showRemaining(): Promise<boolean> {
  if (!isReset.value || !session.user.value?.has_passkey) {
    return false
  }

  state.value = 'remaining'
  await loadRemaining()
  await focusAfterAction(() => headingElement.value)

  return true
}

async function loadRemaining() {
  remainingFailed.value = false
  const { data, response } = await ask(() => api.GET('/api/v1/me/security'))
  if (response?.status === 401) {
    await sessionEnded()

    return
  }
  remaining.value = data?.passkeys ?? null
  remainingFailed.value = !data
}

const { retrying: reloading, retry: loadAgain } = useRetryLoad(
  loadRemaining,
  () => headingElement.value,
)

async function check() {
  const checked = token
  const { data, error } = await ask(() =>
    api.POST('/api/v1/links/inspect', { body: { token: checked } }),
  )
  // Another link was opened meanwhile.
  if (checked !== token) {
    return
  }

  if (data) {
    link.value = data
    state.value = 'open'
  } else {
    // A token that the server rejects as malformed names no open link either.
    state.value =
      error?.code === 'link_gone' || error?.code === 'invalid_request' ? 'gone' : 'unchecked'
  }
}

const { retrying: rechecking, retry: checkAgain } = useRetryLoad(check, () => headingElement.value)

// open reads the token from the fragment of the address, takes the fragment out of the address bar and out of the
// history entry, and looks the link up.
async function open() {
  token = route.hash.slice(1)
  state.value = 'checking'
  link.value = null
  displayName.value = password.value = ''
  nameError.value = passwordError.value = formError.value = ''
  accountNotLoaded.value = false
  remaining.value = null
  remainingFailed.value = false
  await router.replace({ name: 'link-complete' })

  if (token === '') {
    state.value = 'gone'

    return
  }

  // Completing a link signs its holder in, which would replace the session of whoever is signed in in this browser.
  // That session is left alone: the link is neither checked nor used.
  await session.ensureLoaded()
  if (session.isSignedIn.value) {
    state.value = 'occupied'

    return
  }

  await check()
}

onMounted(open)

// A link that is opened in the tab that shows this page changes only the fragment, which loads nothing.
watch(
  () => route.hash,
  (hash) => {
    if (hash && route.name === 'link-complete') {
      void open()
    }
  },
)

// A reset link is for an account that exists: it sets a new password and asks for no name.
const isReset = computed(() => link.value?.purpose === 'reset')

const heading = computed(() => {
  if (accountNotLoaded.value) {
    return isReset.value ? 'Your password is set' : 'Your account is ready'
  }

  return {
    checking: 'Your link',
    open: isReset.value ? 'Choose a new password' : 'Set up your account',
    gone: 'This link cannot be used',
    unchecked: 'This link could not be checked',
    occupied: 'Someone is already signed in',
    code: 'Enter your code',
    lapsed: 'Your password is set',
    remaining: 'Your password is set',
  }[state.value]
})

async function submit() {
  if (submitting.value) {
    return
  }

  submitting.value = true
  nameError.value = passwordError.value = formError.value = ''

  const answer = await ask(() =>
    api.POST('/api/v1/links/complete', {
      body: {
        token,
        password: password.value,
        ...(isReset.value ? {} : { display_name: displayName.value }),
      },
    }),
  )
  if (answer.response?.ok) {
    token = password.value = ''
    if (answer.data?.next === 'code') {
      state.value = 'code'
    } else {
      await enter()
    }
  } else {
    await showRefusal(answer)
  }
  submitting.value = false
  // The form goes away with its button when the link cannot be used.
  await focusAfterAction(
    () => button.value,
    () => headingElement.value,
  )
}

async function codeExpired() {
  state.value = 'lapsed'
  await focusAfterAction(() => headingElement.value)
}

// showRefusal shows what the server refused, next to the field it is about when there is one.
async function showRefusal(answer: Parameters<typeof reasonOf>[0]) {
  switch (answer.error?.code) {
    case 'link_gone':
      state.value = 'gone'

      return
    case 'signed_in':
      // Somebody signed in in this browser since the page opened, in another tab.
      await session.refresh()
      state.value = 'occupied'

      return
    case 'weak_password':
      passwordError.value = reasonOf(answer)
      break
    case 'invalid_display_name':
      nameError.value = reasonOf(answer)
      break
    default: {
      const fields = fieldErrors(answer.error)
      nameError.value = fields.display_name ?? ''
      passwordError.value = fields.password ?? ''
    }
  }

  if (!nameError.value && !passwordError.value) {
    formError.value = reasonOf(answer)

    return
  }

  await nextTick()
  ;(nameError.value ? nameInput : passwordInput).value?.focus()
}
</script>

<template>
  <section aria-labelledby="link-heading" class="mx-auto flex max-w-md flex-col gap-4">
    <h2 id="link-heading" ref="headingElement" tabindex="-1" class="text-lg font-semibold">
      {{ heading }}
    </h2>

    <!-- Hidden and not removed while the account cannot be loaded: the code was accepted and is not asked again. -->
    <CodeStep
      v-if="state === 'code'"
      v-show="!accountNotLoaded"
      note="Your new password is set."
      @done="enter"
      @expired="codeExpired"
    />

    <LoadFailure
      v-if="accountNotLoaded"
      message="You are signed in, but your account could not be loaded."
      :busy="entering"
      @retry="enterAgain"
    />

    <LoadingMessage v-else-if="state === 'checking'" text="Checking the link…" />

    <form
      v-else-if="state === 'open'"
      class="flex flex-col gap-4"
      novalidate
      @submit.prevent="submit"
    >
      <p v-if="formError" role="alert" class="alert alert-error">{{ formError }}</p>

      <!-- Shown as a field, so that a password manager saves the address with the password. -->
      <div class="flex flex-col gap-1">
        <label :for="ids.email" class="font-medium">Email</label>
        <input
          :id="ids.email"
          :value="link?.email"
          name="email"
          type="email"
          autocomplete="username"
          readonly
          class="input min-h-11 w-full"
        />
      </div>

      <div v-if="!isReset" class="flex flex-col gap-1">
        <label :for="ids.name" class="font-medium"
          >Display name<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.name"
          ref="nameInput"
          v-model="displayName"
          name="display_name"
          type="text"
          autocomplete="name"
          required
          class="input min-h-11 w-full"
          :readonly="submitting"
          :aria-invalid="nameError ? 'true' : undefined"
          :aria-describedby="nameError ? ids.nameError : undefined"
        />
        <p v-if="nameError" :id="ids.nameError" class="text-error">{{ nameError }}</p>
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.password" class="font-medium"
          >{{ isReset ? 'New password' : 'Password'
          }}<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <p :id="ids.passwordHint" data-hint class="text-sm">{{ passwordHint }}</p>
        <input
          :id="ids.password"
          ref="passwordInput"
          v-model="password"
          name="password"
          type="password"
          autocomplete="new-password"
          required
          class="input min-h-11 w-full"
          :readonly="submitting"
          :aria-invalid="passwordError ? 'true' : undefined"
          :aria-describedby="
            passwordError ? `${ids.passwordError} ${ids.passwordHint}` : ids.passwordHint
          "
        />
        <p v-if="passwordError" :id="ids.passwordError" class="text-error">{{ passwordError }}</p>
      </div>

      <button
        ref="button"
        v-unavailable="submitting"
        type="submit"
        class="btn btn-primary min-h-11"
      >
        {{ isReset ? 'Set password' : 'Create account' }}
      </button>
    </form>

    <template v-else-if="state === 'gone'">
      <p role="alert" class="alert alert-error">
        This link is incomplete, has expired or has already been used. Ask for a new one.
      </p>
      <RouterLink :to="{ name: 'sign-in' }" class="link inline-flex min-h-11 items-center"
        >Go to sign in</RouterLink
      >
    </template>

    <LoadFailure
      v-else-if="state === 'unchecked'"
      message="The server could not check the link."
      :busy="rechecking"
      @retry="checkAgain"
    />

    <template v-else-if="state === 'lapsed'">
      <p role="alert" class="alert alert-warning">
        The sign-in took too long or was ended. Sign in with the new password.
      </p>
      <RouterLink :to="{ name: 'sign-in' }" class="link inline-flex min-h-11 items-center"
        >Go to sign in</RouterLink
      >
    </template>

    <template v-else-if="state === 'remaining'">
      <LoadFailure
        v-if="remainingFailed"
        message="Your passkeys could not be loaded."
        :busy="reloading"
        @retry="loadAgain"
      />
      <LoadingMessage v-else-if="!remaining" text="Loading your passkeys…" />
      <template v-else>
        <p>
          These passkeys can still sign in to your account. Remove any that you do not know under
          Security.
        </p>
        <ul role="list" class="flex flex-col gap-2">
          <li
            v-for="passkey in remaining"
            :key="passkey.id"
            class="rounded-box border border-base-300 p-4"
          >
            <p class="font-medium break-words">{{ passkey.name }}</p>
            <p class="text-sm">
              Added
              <time :datetime="passkey.created_at">{{
                date.format(new Date(passkey.created_at))
              }}</time>
            </p>
          </li>
        </ul>
      </template>
      <RouterLink to="/settings/security" class="link inline-flex min-h-11 items-center"
        >Go to Security</RouterLink
      >
      <button type="button" class="btn btn-primary min-h-11" @click="router.replace('/')">
        Continue
      </button>
    </template>

    <template v-else-if="state === 'occupied'">
      <p role="alert" class="alert alert-warning">
        This browser is signed in{{ session.user.value ? ` as ${session.user.value.email}` : '' }}.
        Sign out first, then open the link again.
      </p>
      <RouterLink :to="{ name: 'home' }" class="link inline-flex min-h-11 items-center"
        >Go to ToneSmith</RouterLink
      >
    </template>
  </section>
</template>
