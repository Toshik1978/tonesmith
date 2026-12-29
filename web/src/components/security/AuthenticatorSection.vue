<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import ConfirmDialog from '../ConfirmDialog.vue'
import RecentSignInHint from '../RecentSignInHint.vue'
import SignInAgain from '../SignInAgain.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { inputClass } from '../ui/field'
import RecoveryCodes from './RecoveryCodes.vue'

// AuthenticatorSection sets up the authenticator app that protects the user's password, makes new recovery codes and
// removes the app. The key and the codes come from the server once and are kept in memory only.
const { authenticator, passwordSignIn, reload } = defineProps<{
  authenticator: components['schemas']['AccountSecurity']['authenticator']
  // passwordSignIn is whether password sign-in is on, null while that is not known.
  passwordSignIn: boolean | null
  // reload has the page ask the server again how the account is protected.
  reload: () => Promise<void>
}>()

// The changes, in the words of SignInAgain.vue and of a refusal that arrives after the page was left.
const changes = {
  setUp: {
    action: 'Setting up an authenticator app',
    next: 'set it up',
    failed: 'Setting up the authenticator app failed.',
  },
  renew: {
    action: 'Making new recovery codes',
    next: 'make them',
    failed: 'Making new recovery codes failed.',
  },
  remove: {
    action: 'Removing the authenticator app',
    next: 'remove it',
    failed: 'Removing the authenticator app failed.',
  },
}

// The refusals that say that the page no longer shows what the server holds.
const stale: ReadonlySet<string> = new Set(['authenticator_exists', 'no_setup', 'not_found'])

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const setup = ref<components['schemas']['AuthenticatorSetup'] | null>(null)
const code = ref('')
const codes = ref<string[]>([])
const busy = ref(false)
const failure = ref('')
const codeError = ref('')
const tooOld = ref<(typeof changes)[keyof typeof changes] | null>(null)
const asking = ref<'renew' | 'remove' | null>(null)

const heading = ref<HTMLElement | null>(null)
const form = ref<HTMLFormElement | null>(null)
const codeInput = ref<HTMLInputElement | null>(null)
const ids = { heading: useId(), code: useId(), codeError: useId() }

const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

let left = false
onBeforeUnmount(() => {
  left = true
})

// The app and its recovery codes go with the password, so a setup that waits and codes on show are of no use then.
watch(
  () => session.user.value?.has_password,
  (hasPassword) => {
    if (hasPassword === false) {
      setup.value = null
      codes.value = []
    }
  },
)

// send runs a change and returns the answer when it worked. Otherwise the section says why not.
async function send<T>(change: keyof typeof changes, request: () => Promise<PageAnswer<T>>) {
  failure.value = codeError.value = ''
  tooOld.value = null
  const answer = await ask(request)
  if (answer.response?.ok) {
    return answer
  }

  if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, changes[change].failed)) {
    await refuse(change, answer)
  }

  return undefined
}

// refusedCode is what is wrong with the code that was typed, if the refusal is about it. A setup that another tab
// started since has a key of its own, which no code of the key shown here matches.
function refusedCode(answer: PageAnswer<unknown>): string {
  return answer.error?.code === 'invalid_code'
    ? `${reasonOf(answer)} If it stays wrong, cancel and set up again for a new key.`
    : (fieldErrors(answer.error).code ?? '')
}

async function refuse(change: keyof typeof changes, answer: PageAnswer<unknown>) {
  const refusal = answer.error?.code
  const ofCode = refusedCode(answer)
  if (refusal === 'reconfirmation_required') {
    // A setup that waits is started anew after signing in, so its key goes now.
    setup.value = null
    tooOld.value = changes[change]
  } else if (ofCode) {
    codeError.value = ofCode
    if (refusal === 'invalid_code') {
      code.value = ''
    }
    await focusRefused(
      () => form.value,
      () => codeInput.value,
    )
  } else {
    failure.value = reasonOf(answer)
    if (refusal && stale.has(refusal)) {
      setup.value = null
      await reload()
    }
  }
}

// act runs one change at a time, and gives the focus back once it was answered.
async function act(change: () => Promise<void>) {
  if (busy.value) {
    return
  }

  busy.value = true
  await change()
  busy.value = false
  await focusAfterAction(() => heading.value)
}

function start() {
  return act(async () => {
    const answer = await send('setUp', () => api.POST('/api/v1/me/authenticator'))
    if (answer?.data) {
      setup.value = answer.data
      code.value = ''
    }
  })
}

function cancel() {
  return act(async () => {
    setup.value = null
    failure.value = codeError.value = ''
  })
}

// show takes the codes that a change has made. They are shown only now, so whoever has left the page is told that they
// were made and are not shown.
async function show(made: string[], missed: string) {
  if (left) {
    // It stays until dismissed: nothing else says that there are codes to make.
    toasts.info(`${missed} Make new ones under Security.`, { timeoutMs: 0 })

    return
  }

  codes.value = made
  await reload()
}

function confirm() {
  return act(async () => {
    const answer = await send('setUp', () =>
      api.POST('/api/v1/me/authenticator/confirm', { body: { code: code.value.trim() } }),
    )
    if (answer?.data) {
      setup.value = null
      code.value = ''
      await show(
        answer.data.codes,
        'Your authenticator app is on, but your recovery codes are not shown, as you left the page.',
      )
    }
  })
}

function renew() {
  return act(async () => {
    const answer = await send('renew', () => api.POST('/api/v1/me/authenticator/recovery-codes'))
    if (answer?.data) {
      await show(
        answer.data.codes,
        'New recovery codes are made but not shown, as you left the page.',
      )
    }
  })
}

function remove() {
  return act(async () => {
    if (await send('remove', () => api.DELETE('/api/v1/me/authenticator'))) {
      toasts.success('The authenticator app is removed.')
      await reload()
    }
  })
}

const questions = computed(() => ({
  renew: {
    title: 'Make new recovery codes?',
    says: 'Your current recovery codes stop working, and your other sessions end.',
    does: 'Make new codes',
  },
  remove: {
    title: 'Remove the authenticator app?',
    says: passwordSignIn
      ? 'Your password then signs in by itself again, your recovery codes stop working, and your other sessions end.'
      : 'Your recovery codes stop working, and your other sessions end.',
    does: 'Remove',
  },
}))

function confirmed() {
  return asking.value === 'renew' ? renew() : remove()
}

async function codesSaved() {
  codes.value = []
  await focusAfterAction(() => heading.value)
}
</script>

<template>
  <section :aria-labelledby="ids.heading" class="flex flex-col gap-3">
    <h4 :id="ids.heading" ref="heading" tabindex="-1" class="title-sub">Authenticator app</h4>

    <SignInAgain v-if="tooOld" :action="tooOld.action" :next="tooOld.next" />
    <p v-if="failure" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ failure }}
    </p>

    <RecoveryCodes
      v-if="codes.length > 0"
      :codes="codes"
      :password-sign-in="passwordSignIn"
      @saved="codesSaved"
    />

    <form
      v-else-if="setup"
      ref="form"
      class="flex flex-col gap-3"
      novalidate
      @submit.prevent="confirm"
    >
      <p>
        Scan the QR code with your authenticator app, or type the key into it. Then enter the code
        that the app shows.
      </p>
      <!-- White in every theme, with room around it: the image has hardly a margin, and without one some apps find no
           code. -->
      <div class="w-fit max-w-full bg-white p-4">
        <img
          :src="setup.qr_code"
          alt="QR code"
          width="256"
          height="256"
          class="h-auto max-w-full"
        />
      </div>
      <p>
        Key:
        <span data-key class="font-mono wrap-anywhere">{{
          setup.key.match(/.{1,4}/g)?.join(' ')
        }}</span>
      </p>
      <div class="flex flex-col gap-1">
        <label :for="ids.code" class="font-semibold"
          >Code<span aria-hidden="true" class="font-normal"> (required)</span></label
        >
        <input
          :id="ids.code"
          ref="codeInput"
          v-model="code"
          name="code"
          type="text"
          inputmode="numeric"
          autocomplete="one-time-code"
          required
          :class="inputClass"
          :readonly="busy"
          :aria-invalid="codeError ? 'true' : undefined"
          :aria-describedby="codeError ? ids.codeError : undefined"
        />
        <p v-if="codeError" :id="ids.codeError" class="text-destructive">{{ codeError }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button v-unavailable="busy" type="submit" :class="buttonVariants()">Turn it on</button>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'ghost' })"
          @click="cancel"
        >
          Cancel
        </button>
      </div>
    </form>

    <template v-else-if="authenticator">
      <p v-if="passwordSignIn">
        Your password signs you in only together with a code of your authenticator app, set up on
        <time :datetime="authenticator.added_at">{{
          date.format(new Date(authenticator.added_at))
        }}</time>, or with a recovery code.
      </p>
      <p v-else>
        Your authenticator app has been set up since
        <time :datetime="authenticator.added_at">{{
          date.format(new Date(authenticator.added_at))
        }}</time>.
        {{
          passwordSignIn === false
            ? 'Password sign-in is turned off on this instance, so your password signs you in nowhere now.'
            : 'It, or a recovery code, is asked for whenever your password signs you in.'
        }}
      </p>
      <p>
        You have {{ authenticator.recovery_codes_left }} recovery
        {{ authenticator.recovery_codes_left === 1 ? 'code' : 'codes' }} left. New ones replace all
        earlier ones.
      </p>
      <RecentSignInHint action="Changing this" />
      <div class="flex flex-wrap gap-2">
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="asking = 'renew'"
        >
          Make new recovery codes
        </button>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="asking = 'remove'"
        >
          Remove the authenticator app
        </button>
      </div>
    </template>

    <p v-else-if="!session.user.value?.has_password">
      Your account has no password, so there is nothing that an authenticator app could protect.
    </p>

    <template v-else>
      <p v-if="passwordSignIn">
        With an authenticator app on your phone, your password alone no longer signs you in: you
        also enter a code that the app shows. Setting it up ends your other sessions.
      </p>
      <p v-else>
        {{
          passwordSignIn === false
            ? 'Password sign-in is turned off on this instance. An authenticator app set up now protects your password when password sign-in is turned on again.'
            : 'With an authenticator app on your phone, your password is not enough to sign in: you also enter a code that the app shows.'
        }}
        Setting it up ends your other sessions.
      </p>
      <RecentSignInHint action="Setting it up" />
      <div>
        <button v-unavailable="busy" type="button" :class="buttonVariants()" @click="start">
          Set up an authenticator app
        </button>
      </div>
    </template>

    <ConfirmDialog
      :open="asking !== null"
      :title="questions[asking ?? 'remove'].title"
      :confirm="questions[asking ?? 'remove'].does"
      @update:open="(open: boolean) => !open && (asking = null)"
      @confirm="confirmed"
    >
      {{ questions[asking ?? 'remove'].says }}
    </ConfirmDialog>
  </section>
</template>
