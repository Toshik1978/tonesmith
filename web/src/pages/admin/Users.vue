<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import ShownOnceLink from '../../components/admin/ShownOnceLink.vue'
import UserDialog from '../../components/admin/UserDialog.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import SignInAgain from '../../components/SignInAgain.vue'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { latestLoad } from '../../composables/latestLoad'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useSignInProviders } from '../../composables/useSignInProviders'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'

defineOptions({ name: 'AdminUsers' })

type AdminUser = components['schemas']['AdminUser']
type Invite = components['schemas']['Invite']

// IssuedInvite is an invite just created, with its link. The link holds the invite's token and the server shows it
// this once, so it lives in this component only: never in storage, and gone when the administrator leaves the page.
interface IssuedInvite {
  id: string
  email: string
  url: string
  expiresAt: string
}

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()

// null until the first answer, which is not the same as nobody.
const list = ref<components['schemas']['AdminUserList'] | null>(null)
const loadError = ref('')
// Another try cannot help against a refusal.
const refused = ref(false)

const email = ref('')
const inviting = ref(false)
const emailError = ref('')
const inviteError = ref('')
// Set when the server refused the invite because the sign-in is too old.
const tooOld = ref(false)
const issued = ref<IssuedInvite | null>(null)

const revoking = ref<Invite | null>(null)
const revokeBusy = ref(false)
const revokeError = ref('')

const selectedId = ref('')
const dialogOpen = ref(false)

const heading = ref<HTMLElement | null>(null)
const inviteHeading = ref<HTMLElement | null>(null)
const pendingHeading = ref<HTMLElement | null>(null)
const accountsHeading = ref<HTMLElement | null>(null)
const emailInput = ref<HTMLInputElement | null>(null)
const inviteButton = ref<HTMLButtonElement | null>(null)

const id = useId()
const ids = { email: `${id}-email`, emailError: `${id}-email-error` }

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function formatted(value: string) {
  return dateTime.format(new Date(value))
}

// load fetches the accounts and the pending invites. A load that a newer one overtook changes nothing (latestLoad).
const load = latestLoad(async () => {
  const { data, response, error } = await ask(() => api.GET('/api/v1/admin/users'))
  if (data) {
    return () => {
      list.value = data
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
      : 'The users could not be loaded.'
  }
})

onMounted(load)

const { retrying, retry } = useRetryLoad(load, () => heading.value)

// Whether password sign-in is on decides what the dialog of an account offers. It is asked for when a dialog opens, as
// it may have been switched meanwhile. Behind a login in front of the service there is nothing to ask for.
const { passwordSignIn, load: loadProviders } = useSignInProviders()

async function loadOptions() {
  if (!session.isExternal.value) {
    await loadProviders()
  }
}

async function invite() {
  if (inviting.value) {
    return
  }

  inviting.value = true
  emailError.value = inviteError.value = ''
  tooOld.value = false
  issued.value = null

  const invited = email.value
  const answer = await ask(() => api.POST('/api/v1/admin/invites', { body: { email: invited } }))
  if (answer.data) {
    const { id: inviteId, url, expires_at: expiresAt } = answer.data
    issued.value = { id: inviteId, email: invited, url, expiresAt }
    email.value = ''
    // The focus stays on the button, so without this nothing says that the link, shown only once, has appeared.
    toasts.success(
      `The invite for ${invited} is created. Its link is shown below the form, this once.`,
    )
    await load()
  } else if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (answer.error?.code === 'reconfirmation_required') {
    tooOld.value = true
  } else {
    emailError.value =
      answer.error?.code === 'email_taken'
        ? reasonOf(answer)
        : (fieldErrors(answer.error).email ?? '')
    if (!emailError.value) {
      inviteError.value = reasonOf(answer)
    }
  }
  inviting.value = false

  if (emailError.value) {
    await nextTick()
    emailInput.value?.focus()

    return
  }
  await focusAfterAction(() => inviteButton.value)
}

async function dismiss() {
  issued.value = null
  await focusAfterAction(() => inviteHeading.value)
}

const revokeAsked = computed({
  get: () => revoking.value !== null,
  set: (value: boolean) => {
    if (!value) {
      revoking.value = null
    }
  },
})

async function revoke() {
  const pending = revoking.value
  if (!pending || revokeBusy.value) {
    return
  }

  // The button of the invite has the focus again by the time the answer is here, and goes away with its entry.
  revokeBusy.value = true
  revokeError.value = ''
  const answer = await ask(() =>
    api.DELETE('/api/v1/admin/invites/{id}', { params: { path: { id: pending.id } } }),
  )
  if (answer.response?.status === 401) {
    revokeBusy.value = false
    await sessionEnded()

    return
  }

  if (answer.response?.ok) {
    toasts.success(`The invite for ${pending.email} is revoked.`)
    if (issued.value?.id === pending.id) {
      issued.value = null
    }
  } else {
    revokeError.value = reasonOf(answer)
  }
  await load()
  revokeBusy.value = false
  await focusAfterAction(() => pendingHeading.value)
}

const selected = computed(() => list.value?.users.find((user) => user.id === selectedId.value))

function open(user: AdminUser) {
  selectedId.value = user.id
  dialogOpen.value = true
  void loadOptions()
}

// An account that is gone, deleted here or by someone else, has nothing left to manage.
watch(selected, (user) => {
  if (!user) {
    dialogOpen.value = false
  }
})

// refresh runs after the dialog asked to change an account. When the account is gone from the list, the entry that
// opened the dialog is gone with it: the list is where the administrator carries on.
async function refresh() {
  await Promise.all([load(), loadOptions()])
  if (!selected.value) {
    await focusAfterAction(() => accountsHeading.value)
  }
}
</script>

<template>
  <section aria-labelledby="users-heading" class="flex flex-col gap-6">
    <h3 id="users-heading" ref="heading" tabindex="-1" class="title-section">Users</h3>

    <LoadFailure
      v-if="loadError"
      :message="loadError"
      :retry="!refused"
      :busy="retrying"
      @retry="retry"
    />

    <LoadingMessage v-if="!list && !loadError" text="Loading the users…" />

    <template v-if="list">
      <p v-if="session.isExternal.value">
        People sign in through Cloudflare Access. Whoever runs this instance decides who may use it,
        with the setting <code class="break-all">TONESMITH_EXTERNAL_AUTH_USERS</code>; an account
        appears here with the first visit.
      </p>
      <template v-else>
        <section aria-labelledby="invite-heading" class="flex flex-col gap-4">
          <h4 id="invite-heading" ref="inviteHeading" tabindex="-1" class="title-sub">
            Invite someone
          </h4>

          <form class="flex flex-col gap-4" novalidate @submit.prevent="invite">
            <SignInAgain v-if="tooOld" action="Inviting someone" next="create the invite" />
            <p v-if="inviteError" role="alert" :class="alertVariants({ variant: 'destructive' })">
              {{ inviteError }}
            </p>

            <div class="flex flex-col gap-1">
              <label :for="ids.email" class="font-semibold"
                >Email<span aria-hidden="true" class="font-normal"> (required)</span></label
              >
              <input
                :id="ids.email"
                ref="emailInput"
                v-model="email"
                name="email"
                type="email"
                autocomplete="off"
                required
                :class="inputClass"
                :readonly="inviting"
                :aria-invalid="emailError ? 'true' : undefined"
                :aria-describedby="emailError ? ids.emailError : undefined"
              />
              <p v-if="emailError" :id="ids.emailError" class="text-destructive">
                {{ emailError }}
              </p>
            </div>

            <div>
              <button
                ref="inviteButton"
                v-unavailable="inviting"
                type="submit"
                :class="buttonVariants()"
              >
                Create invite
              </button>
            </div>
          </form>

          <ShownOnceLink
            v-if="issued"
            kind="invite"
            label="Invite link"
            :url="issued.url"
            :expires-at="issued.expiresAt"
            dismissible
            @dismiss="dismiss"
          >
            Invite for <strong class="wrap-anywhere">{{ issued.email }}</strong>,
          </ShownOnceLink>
        </section>

        <section aria-labelledby="pending-heading" class="flex flex-col gap-2">
          <h4 id="pending-heading" ref="pendingHeading" tabindex="-1" class="title-sub">
            Pending invites
          </h4>
          <p v-if="revokeError" role="alert" :class="alertVariants({ variant: 'destructive' })">
            {{ revokeError }}
          </p>
          <p v-if="list.invites.length === 0">No pending invites.</p>
          <ul v-else role="list" class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2">
            <li
              v-for="pending in list.invites"
              :key="pending.id"
              class="flex flex-col gap-2 rounded-lg border border-border p-4"
            >
              <p :id="`${id}-${pending.id}`" class="font-semibold wrap-anywhere">
                {{ pending.email }}
              </p>
              <p class="text-sm text-muted-foreground">
                Valid until
                <time :datetime="pending.expires_at">{{ formatted(pending.expires_at) }}</time>
              </p>
              <div>
                <button
                  v-unavailable="revokeBusy"
                  type="button"
                  :class="buttonVariants({ variant: 'outline' })"
                  :aria-describedby="`${id}-${pending.id}`"
                  @click="revoking = pending"
                >
                  Revoke invite
                </button>
              </div>
            </li>
          </ul>
        </section>
      </template>

      <section aria-labelledby="accounts-heading" class="flex flex-col gap-2">
        <h4 id="accounts-heading" ref="accountsHeading" tabindex="-1" class="title-sub">
          Accounts
        </h4>
        <ul role="list" class="grid grid-cols-1 items-start gap-3 lg:grid-cols-2">
          <li
            v-for="user in list.users"
            :key="user.id"
            class="flex flex-col gap-2 rounded-lg border border-border p-4"
          >
            <p class="font-semibold break-words">{{ user.display_name }}</p>
            <dl
              class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
            >
              <dt class="font-semibold">Email</dt>
              <dd class="break-all">{{ user.email }}</dd>
              <dt class="font-semibold">Role</dt>
              <dd>{{ user.is_admin ? 'Administrator' : 'User' }}</dd>
              <dt class="font-semibold">Status</dt>
              <dd>{{ user.status === 'active' ? 'Active' : 'Disabled' }}</dd>
              <dt class="font-semibold">Created</dt>
              <dd>
                <time :datetime="user.created_at">{{ formatted(user.created_at) }}</time>
              </dd>
              <dt class="font-semibold">Last sign-in</dt>
              <dd>
                <time v-if="user.last_sign_in_at" :datetime="user.last_sign_in_at">{{
                  formatted(user.last_sign_in_at)
                }}</time>
                <template v-else>Never</template>
              </dd>
            </dl>
            <div>
              <button
                type="button"
                :class="buttonVariants({ variant: 'outline' })"
                :aria-label="`Manage ${user.display_name} (${user.email})`"
                @click="open(user)"
              >
                Manage
              </button>
            </div>
          </li>
        </ul>
      </section>
    </template>

    <ConfirmDialog
      v-model:open="revokeAsked"
      :title="`Revoke the invite for ${revoking?.email ?? ''}?`"
      confirm="Revoke invite"
      @confirm="revoke"
    >
      <p>The link stops working, and nobody can join with it.</p>
    </ConfirmDialog>
    <UserDialog
      v-model:open="dialogOpen"
      :user="selected"
      :password-sign-in="passwordSignIn"
      :reload="refresh"
    />
  </section>
</template>
