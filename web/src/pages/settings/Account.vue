<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'

import { useApi } from '../../api/client'
import { passwordHint } from '../../api/passwordRules'
import { fieldErrors } from '../../api/problems'
import AccountDeletion from '../../components/AccountDeletion.vue'
import AccountExport from '../../components/AccountExport.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import SignInAgain from '../../components/SignInAgain.vue'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { useSession } from '../../composables/useSession'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useSignInProviders } from '../../composables/useSignInProviders'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'

// Account is where a signed-in user changes their name and password, downloads their data and deletes their account.
defineOptions({ name: 'SettingsAccount' })

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const heading = ref<HTMLElement | null>(null)

const ids = {
  name: useId(),
  nameError: useId(),
  current: useId(),
  currentError: useId(),
  next: useId(),
  nextError: useId(),
  nextHint: useId(),
}

// The name.
const name = ref(session.user.value?.display_name ?? '')
const savingName = ref(false)
const nameError = ref('')
const nameFormError = ref('')
const nameForm = ref<HTMLFormElement | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
const nameButton = ref<HTMLButtonElement | null>(null)

async function saveName() {
  if (savingName.value) {
    return
  }

  savingName.value = true
  nameError.value = nameFormError.value = ''

  const answer = await ask(() => api.PATCH('/api/v1/me', { body: { display_name: name.value } }))
  if (answer.data) {
    name.value = answer.data.display_name
    session.update(answer.data)
    toasts.success('Your name is changed.')
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, 'Changing your name failed.')) {
    await refuseName(answer)
  }
  savingName.value = false
  await focusAfterAction(
    () => nameButton.value,
    () => heading.value,
  )
}

async function refuseName(answer: PageAnswer<unknown>) {
  nameError.value =
    answer.error?.code === 'invalid_display_name'
      ? reasonOf(answer)
      : (fieldErrors(answer.error).display_name ?? '')
  if (!nameError.value) {
    nameFormError.value = reasonOf(answer)

    return
  }

  await focusRefused(
    () => nameForm.value,
    () => nameInput.value,
  )
}

// The password. A user who has none sets one without a current password. While password sign-in is off none is set or
// changed, and the one the user has is kept. Behind a login in front of the service there is no password at all.
const { status: optionsStatus, passwordSignIn, load: loadOptions } = useSignInProviders()
const optionsRetry = useRetryLoad(loadOptions, () => heading.value)
onMounted(() => {
  if (!session.isExternal.value) {
    void loadOptions()
  }
})
const hasPassword = computed(() => session.user.value?.has_password === true)
const currentPassword = ref('')
const newPassword = ref('')
const changingPassword = ref(false)
const currentError = ref('')
const newError = ref('')
const passwordFormError = ref('')
// The sign-in is too old for a first password: SignInAgain.vue then says what to do.
const needsSignIn = ref(false)
const passwordForm = ref<HTMLFormElement | null>(null)
const currentInput = ref<HTMLInputElement | null>(null)
const newInput = ref<HTMLInputElement | null>(null)
const passwordButton = ref<HTMLButtonElement | null>(null)

async function changePassword() {
  if (changingPassword.value) {
    return
  }

  changingPassword.value = true
  currentError.value = newError.value = passwordFormError.value = ''
  needsSignIn.value = false
  // Whose password this is, and whether it is a first one: both may be different by the time of the answer.
  const id = session.user.value?.id
  const first = !hasPassword.value

  const answer = await ask(() =>
    api.PUT('/api/v1/me/password', {
      body: {
        new_password: newPassword.value,
        ...(first ? {} : { current_password: currentPassword.value }),
      },
    }),
  )
  if (answer.response?.ok) {
    currentPassword.value = newPassword.value = ''
    holdsPassword(id)
    toasts.success(
      `Your password is ${first ? 'set' : 'changed'}. Your other sessions are signed out.`,
    )
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (
    !toldElsewhere(answer, 'Changing your password failed.', { tooMany: 'wrong passwords' })
  ) {
    await refusePassword(answer, id)
  }
  changingPassword.value = false
  // The button goes with the form when password sign-in is off.
  await focusAfterAction(
    () => passwordButton.value,
    () => heading.value,
  )
}

// holdsPassword notes that the user id has a password, unless another user is signed in by now.
function holdsPassword(id: string | undefined) {
  const user = session.user.value
  if (user && user.id === id) {
    session.update({ ...user, has_password: true, can_sign_in_again: true })
  }
}

// refusePassword shows why the server refused the password change, next to the field it is about when there is one.
async function refusePassword(answer: PageAnswer<unknown>, id: string | undefined) {
  if (answer.error?.code === 'reconfirmation_required') {
    needsSignIn.value = true

    return
  }
  if (answer.error?.code === 'password_sign_in_off') {
    currentPassword.value = newPassword.value = ''
    toasts.error(`Your password is not changed. ${reasonOf(answer)}`)
    await loadOptions()

    return
  }
  if (answer.error?.code === 'invalid_credentials') {
    currentError.value = reasonOf(answer)
    currentPassword.value = ''
  } else if (answer.error?.code === 'weak_password') {
    newError.value = reasonOf(answer)
  } else {
    const fields = fieldErrors(answer.error)
    // A password was set since the page loaded, as in another tab: the server asks for it, so the field is shown.
    if (fields.current_password) {
      holdsPassword(id)
    }
    currentError.value = fields.current_password ?? ''
    newError.value = fields.new_password ?? ''
  }

  if (!currentError.value && !newError.value) {
    passwordFormError.value = reasonOf(answer, 'wrong passwords')

    return
  }

  await focusRefused(
    () => passwordForm.value,
    () => (currentError.value ? currentInput : newInput).value,
  )
}
</script>

<template>
  <section aria-labelledby="account-heading" class="flex flex-col gap-8">
    <h3 id="account-heading" ref="heading" tabindex="-1" class="title-section">Account</h3>

    <dl class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]">
      <dt class="font-semibold">Email</dt>
      <dd class="break-all">{{ session.user.value?.email }}</dd>
    </dl>

    <div class="grid grid-cols-1 items-start gap-x-6 gap-y-8 lg:grid-cols-2">
      <form
        ref="nameForm"
        aria-labelledby="name-heading"
        class="flex flex-col gap-4"
        novalidate
        @submit.prevent="saveName"
      >
        <h4 id="name-heading" class="title-sub">Your name</h4>
        <p v-if="nameFormError" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ nameFormError }}
        </p>
        <div class="flex flex-col gap-1">
          <label :for="ids.name" class="font-semibold"
            >Display name<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <input
            :id="ids.name"
            ref="nameInput"
            v-model="name"
            name="display_name"
            type="text"
            autocomplete="name"
            required
            :class="inputClass"
            :readonly="savingName"
            :aria-invalid="nameError ? 'true' : undefined"
            :aria-describedby="nameError ? ids.nameError : undefined"
          />
          <p v-if="nameError" :id="ids.nameError" class="text-destructive">{{ nameError }}</p>
        </div>
        <div>
          <button
            ref="nameButton"
            v-unavailable="savingName"
            type="submit"
            :class="buttonVariants()"
          >
            Save name
          </button>
        </div>
      </form>

      <template v-if="session.isExternal.value" />
      <LoadingMessage
        v-else-if="optionsStatus === 'loading'"
        text="Loading the password settings…"
      />
      <LoadFailure
        v-else-if="optionsStatus === 'failed'"
        message="The password settings could not be loaded."
        :busy="optionsRetry.retrying.value"
        @retry="optionsRetry.retry"
      />
      <div v-else-if="!passwordSignIn" class="flex flex-col gap-4">
        <h4 class="title-sub">Password</h4>
        <p>
          Password sign-in is turned off on this instance, so a password cannot be set or changed.
          {{ hasPassword ? 'Yours is kept for when it is turned on again.' : '' }}
        </p>
      </div>
      <form
        v-else
        ref="passwordForm"
        aria-labelledby="password-heading"
        class="flex flex-col gap-4"
        novalidate
        @submit.prevent="changePassword"
      >
        <h4 id="password-heading" class="title-sub">
          {{ hasPassword ? 'Change password' : 'Set a password' }}
        </h4>
        <SignInAgain v-if="needsSignIn" action="Setting a first password" next="set the password" />
        <p v-if="passwordFormError" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ passwordFormError }}
        </p>
        <!-- For a password manager, which saves the new password with the address. -->
        <input
          :value="session.user.value?.email"
          name="email"
          type="email"
          autocomplete="username"
          readonly
          hidden
        />

        <div v-if="hasPassword" class="flex flex-col gap-1">
          <label :for="ids.current" class="font-semibold"
            >Current password<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <input
            :id="ids.current"
            ref="currentInput"
            v-model="currentPassword"
            name="current_password"
            type="password"
            autocomplete="current-password"
            required
            :class="inputClass"
            :readonly="changingPassword"
            :aria-invalid="currentError ? 'true' : undefined"
            :aria-describedby="currentError ? ids.currentError : undefined"
          />
          <p v-if="currentError" :id="ids.currentError" class="text-destructive">
            {{ currentError }}
          </p>
        </div>

        <div class="flex flex-col gap-1">
          <label :for="ids.next" class="font-semibold"
            >New password<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <p :id="ids.nextHint" data-hint class="text-sm text-muted-foreground">
            {{ passwordHint }}
          </p>
          <input
            :id="ids.next"
            ref="newInput"
            v-model="newPassword"
            name="new_password"
            type="password"
            autocomplete="new-password"
            required
            :class="inputClass"
            :readonly="changingPassword"
            :aria-invalid="newError ? 'true' : undefined"
            :aria-describedby="newError ? `${ids.nextError} ${ids.nextHint}` : ids.nextHint"
          />
          <p v-if="newError" :id="ids.nextError" class="text-destructive">{{ newError }}</p>
        </div>

        <div>
          <button
            ref="passwordButton"
            v-unavailable="changingPassword"
            type="submit"
            :class="buttonVariants()"
          >
            {{ hasPassword ? 'Change password' : 'Set password' }}
          </button>
        </div>
      </form>
    </div>

    <AccountExport />
    <AccountDeletion />
  </section>
</template>
