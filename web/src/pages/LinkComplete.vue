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
import ProviderLinks from '../components/ProviderLinks.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { inputClass } from '../components/ui/field'
import { linkClass } from '../components/ui/link'
import { focusAfterAction } from '../composables/focusAfterAction'
import { ask, reasonOf } from '../composables/pageRequest'
import { rememberJoining } from '../composables/providerTrip'
import { keepReturnPath } from '../composables/returnPath'
import { useEnterApp } from '../composables/useEnterApp'
import { useRetryLoad } from '../composables/useRetryLoad'
import { useSession } from '../composables/useSession'
import { useSessionEnded } from '../composables/useSessionEnded'
import { useSignInProviders } from '../composables/useSignInProviders'
import { vUnavailable } from '../directives/unavailable'

type LinkInfo = components['schemas']['LinkInfo']

// The page is in one of these states: checking the token, the token's link is open, the link is gone (expired, used,
// unknown or missing), the server could not check it (unchecked), or a user is signed in in this browser (occupied).
// After a reset, an account with an authenticator app is asked for a code (code); when that sign-in is over (lapsed), the
// link is used up, so the user signs in from the sign-in page. A reset leaves the passkeys and the linked identities of
// the account, which are shown before the application is (remaining).
type State =
  'checking' | 'open' | 'gone' | 'unchecked' | 'occupied' | 'code' | 'lapsed' | 'remaining'

// leaveFor sends the browser to another address; a test sets its own.
const { leaveFor = (address: string) => window.location.assign(address) } = defineProps<{
  leaveFor?: (address: string) => void
}>()

const api = useApi()
const route = useRoute()
const router = useRouter()
const session = useSession()
const sessionEnded = useSessionEnded()
const { status: optionsStatus, providers, passwordSignIn, load: loadOptions } = useSignInProviders()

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

// The passkeys and identities that a reset has left, null until they are loaded.
const remaining = ref<{
  passkeys: components['schemas']['Passkey'][]
  identities: components['schemas']['LinkedIdentity'][]
} | null>(null)
const remainingFailed = ref(false)
const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

// A reset is what a user asks for who fears that somebody else got into the account, and whoever did may have added a
// passkey or linked an identity, which still signs in. So the user is shown those there are.
async function showRemaining(): Promise<boolean> {
  if (!isReset.value) {
    return false
  }

  // Whether there is a passkey is known already; whether there is an identity, only once asked.
  if (session.user.value?.has_passkey) {
    state.value = 'remaining'
  }
  await loadRemaining()
  const none = remaining.value?.passkeys.length === 0 && remaining.value.identities.length === 0
  if (state.value !== 'remaining' && none) {
    return false
  }

  state.value = 'remaining'
  await focusAfterAction(() => headingElement.value)

  return true
}

async function loadRemaining() {
  remainingFailed.value = false
  const [identities, security] = await Promise.all([
    ask(() => api.GET('/api/v1/me/identities')),
    session.user.value?.has_passkey ? ask(() => api.GET('/api/v1/me/security')) : null,
  ])
  if (identities.response?.status === 401 || security?.response?.status === 401) {
    await sessionEnded()

    return
  }
  const passkeys = security ? security.data?.passkeys : []
  remaining.value = identities.data && passkeys ? { passkeys, identities: identities.data } : null
  remainingFailed.value = !remaining.value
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
    // An invite and a reset depend on what the instance offers, so it is read before a form is shown that might not be.
    if (data.purpose !== 'setup') {
      await loadOptions()
      // Another link may have been opened while that was on its way.
      if (checked !== token) {
        return
      }
    }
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
  // Whoever follows a link starts anew: joining through a provider leads to the start page.
  keepReturnPath(undefined)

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

// Setting up the first account takes a password even while password sign-in is off, as the first administrator has no
// other way in. An invite and a reset need password sign-in to be on; where that could not be read, the form is shown
// and the server refuses what is off.
const asksPassword = computed(
  () =>
    link.value?.purpose === 'setup' ||
    optionsStatus.value === 'failed' ||
    passwordSignIn.value === true,
)

// An invitee may join with an identity of a provider instead.
const offersProviders = computed(
  () => link.value?.purpose === 'invite' && providers.value.length > 0,
)

// join leaves for a provider. The server joins with the invite that this browser inspected last, and remembers it only
// for some minutes, so the link of this page is inspected again first. A click that opens another tab is let through.
async function join(_: string, event: MouseEvent) {
  const start = (event.currentTarget as HTMLAnchorElement).href
  rememberJoining()
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
    return
  }

  event.preventDefault()
  await check()
  if (state.value === 'open') {
    leaveFor(start)
  } else {
    await focusAfterAction(() => headingElement.value)
  }
}

const providersRetry = useRetryLoad(loadOptions, () => headingElement.value)

function openHeading() {
  if (!isReset.value) {
    return 'Set up your account'
  }

  return asksPassword.value ? 'Choose a new password' : 'Password sign-in is off'
}

const heading = computed(() => {
  if (accountNotLoaded.value) {
    return isReset.value ? 'Your password is set' : 'Your account is ready'
  }

  return {
    checking: 'Your link',
    open: openHeading(),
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

// The refusal that said that password sign-in is off is no longer true once another try finds it on.
let refusedAsOff = ''
watch(passwordSignIn, (on) => {
  if (on && formError.value === refusedAsOff) {
    formError.value = ''
  }
})

// Set when the step of the code ended because password sign-in was turned off.
const lapsedOff = ref(false)

async function codeExpired(_: string, passwordOff?: boolean) {
  lapsedOff.value = passwordOff === true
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
    case 'password_sign_in_off':
      // It was turned off since the page asked. The link stays open, so an invitee can still join with a provider.
      // The words stand outside the form, which goes.
      formError.value = refusedAsOff = reasonOf(answer)
      password.value = ''
      await loadOptions()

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
    <h2 id="link-heading" ref="headingElement" tabindex="-1" class="title-page">
      {{ heading }}
    </h2>

    <p
      v-if="state === 'open' && formError"
      role="alert"
      :class="alertVariants({ variant: 'destructive' })"
    >
      {{ formError }}
    </p>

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
      v-else-if="state === 'open' && asksPassword"
      class="flex flex-col gap-4"
      novalidate
      @submit.prevent="submit"
    >
      <!-- Shown as a field, so that a password manager saves the address with the password. -->
      <div class="flex flex-col gap-1">
        <label :for="ids.email" class="font-semibold">Email</label>
        <input
          :id="ids.email"
          :value="link?.email"
          name="email"
          type="email"
          autocomplete="username"
          readonly
          :class="inputClass"
        />
      </div>

      <div v-if="!isReset" class="flex flex-col gap-1">
        <label :for="ids.name" class="font-semibold"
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
          :class="inputClass"
          :readonly="submitting"
          :aria-invalid="nameError ? 'true' : undefined"
          :aria-describedby="nameError ? ids.nameError : undefined"
        />
        <p v-if="nameError" :id="ids.nameError" class="text-destructive">{{ nameError }}</p>
      </div>

      <div class="flex flex-col gap-1">
        <label :for="ids.password" class="font-semibold"
          >{{ isReset ? 'New password' : 'Password'
          }}<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <p :id="ids.passwordHint" data-hint class="text-sm text-muted-foreground">
          {{ passwordHint }}
        </p>
        <input
          :id="ids.password"
          ref="passwordInput"
          v-model="password"
          name="password"
          type="password"
          autocomplete="new-password"
          required
          :class="inputClass"
          :readonly="submitting"
          :aria-invalid="passwordError ? 'true' : undefined"
          :aria-describedby="
            passwordError ? `${ids.passwordError} ${ids.passwordHint}` : ids.passwordHint
          "
        />
        <p v-if="passwordError" :id="ids.passwordError" class="text-destructive">
          {{ passwordError }}
        </p>
      </div>

      <button ref="button" v-unavailable="submitting" type="submit" :class="buttonVariants()">
        {{ isReset ? 'Set password' : 'Create account' }}
      </button>
    </form>

    <template v-else-if="state === 'open' && isReset">
      <p v-if="!formError" role="alert" :class="alertVariants({ variant: 'warning' })">
        Password sign-in is turned off on this instance, so a password cannot be set now. Sign in
        another way, or ask an administrator for help.
      </p>
      <RouterLink :to="{ name: 'sign-in' }" :class="linkClass">Go to sign in</RouterLink>
    </template>

    <p v-else-if="state === 'open' && offersProviders">
      Password sign-in is turned off on this instance. Join with one of these providers.
    </p>
    <p v-else-if="state === 'open'">
      Password sign-in is turned off on this instance, and no identity provider is available. Ask an
      administrator for help.
    </p>

    <template v-else-if="state === 'gone'">
      <p role="alert" :class="alertVariants({ variant: 'destructive' })">
        This link is incomplete, has expired or has already been used. Ask for a new one.
      </p>
      <RouterLink :to="{ name: 'sign-in' }" :class="linkClass">Go to sign in</RouterLink>
    </template>

    <LoadFailure
      v-else-if="state === 'unchecked'"
      message="The server could not check the link."
      :busy="rechecking"
      @retry="checkAgain"
    />

    <template v-else-if="state === 'lapsed'">
      <p v-if="lapsedOff" role="alert" :class="alertVariants({ variant: 'warning' })">
        Password sign-in is turned off on this instance now. Your new password is kept; sign in
        another way.
      </p>
      <p v-else role="alert" :class="alertVariants({ variant: 'warning' })">
        The sign-in took too long or was ended. Sign in with the new password.
      </p>
      <RouterLink :to="{ name: 'sign-in' }" :class="linkClass">Go to sign in</RouterLink>
    </template>

    <template v-else-if="state === 'remaining'">
      <LoadFailure
        v-if="remainingFailed"
        message="Your other ways to sign in could not be loaded."
        :busy="reloading"
        @retry="loadAgain"
      />
      <LoadingMessage v-else-if="!remaining" text="Loading your other ways to sign in…" />
      <template v-else>
        <p v-if="remaining.passkeys.length + remaining.identities.length === 0">
          No passkey or linked identity can sign in to your account.
        </p>
        <p v-else>
          These can still sign in to your account. Remove any passkey that you do not know under
          Security, and unlink any identity that you do not know under Linked identities.
        </p>
        <ul role="list" class="flex flex-col gap-2">
          <li
            v-for="passkey in remaining.passkeys"
            :key="passkey.id"
            class="rounded-lg border border-border p-4"
          >
            <p class="font-semibold break-words">{{ passkey.name }}</p>
            <p class="text-sm text-muted-foreground">
              Passkey, added
              <time :datetime="passkey.created_at">{{
                date.format(new Date(passkey.created_at))
              }}</time>
            </p>
          </li>
          <li
            v-for="identity in remaining.identities"
            :key="identity.id"
            class="rounded-lg border border-border p-4"
          >
            <p class="font-semibold break-words">{{ identity.provider_name }}</p>
            <p v-if="identity.email_hint" class="text-sm break-all text-muted-foreground">
              {{ identity.email_hint }}
            </p>
            <p class="text-sm text-muted-foreground">
              Identity, linked
              <time :datetime="identity.linked_at">{{
                date.format(new Date(identity.linked_at))
              }}</time>
            </p>
          </li>
        </ul>
      </template>
      <RouterLink to="/settings/security" :class="linkClass">Go to Security</RouterLink>
      <RouterLink to="/settings/identities" :class="linkClass">Go to Linked identities</RouterLink>
      <button type="button" :class="buttonVariants()" @click="router.replace('/')">Continue</button>
    </template>

    <template v-else-if="state === 'occupied'">
      <p role="alert" :class="alertVariants({ variant: 'warning' })">
        This browser is signed in{{ session.user.value ? ` as ${session.user.value.email}` : '' }}.
        Sign out first, then open the link again.
      </p>
      <RouterLink :to="{ name: 'home' }" :class="linkClass">Go to ToneSmith</RouterLink>
    </template>

    <template v-if="state === 'open' && !accountNotLoaded && link?.purpose === 'invite'">
      <ProviderLinks :providers="providers" intent="invite" action="Join with" @follow="join" />
      <LoadFailure
        v-if="optionsStatus === 'failed'"
        message="The identity providers could not be loaded."
        :busy="providersRetry.retrying.value"
        @retry="providersRetry.retry"
      />
    </template>
  </section>
</template>
