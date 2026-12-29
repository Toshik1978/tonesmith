<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf, type PageAnswer } from '../../composables/pageRequest'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'
import ConfirmDialog from '../ConfirmDialog.vue'
import DetailDialog from '../DetailDialog.vue'
import SignInAgain from '../SignInAgain.vue'
import ShownOnceLink from './ShownOnceLink.vue'
import { alertVariants } from '../ui/alert'
import { buttonVariants } from '../ui/button'
import { linkClass } from '../ui/link'

type AdminUser = components['schemas']['AdminUser']

// UserDialog is where an administrator looks at one account and acts on it: disable or enable it, issue or revoke its
// reset link, end its sessions, remove its authenticator app, delete it. It shows account metadata only. The page owns
// the list and which account is open; the dialog has it load the list again after each action, whatever the answer,
// because a refusal often means that the list was stale. Behind a login in front of the service only disabling,
// enabling and deleting are left.
const { user, passwordSignIn, reload } = defineProps<{
  // user is the account to show; the dialog has nothing to show without one.
  user: AdminUser | undefined
  // passwordSignIn is whether password sign-in is on, null while that is not known. No reset link is issued while it
  // is off.
  passwordSignIn: boolean | null
  reload: () => Promise<void>
}>()

const open = defineModel<boolean>('open', { required: true })

// Action is a change that asks for a confirmation first, because it cannot be taken back or it cuts the user off.
type Action = 'disable' | 'end-sessions' | 'revoke-link' | 'remove-authenticator' | 'delete'

interface IssuedReset {
  userId: string
  url: string
  expiresAt: string
}

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()
const toasts = useToasts()

const busy = ref(false)
const confirming = ref<Action | null>(null)
const issuedReset = ref<IssuedReset | null>(null)
const actionError = ref('')
// Set when the server refused an action because the sign-in is too old.
const tooOld = ref(false)
const actionsHeading = ref<HTMLElement | null>(null)
const actionsId = useId()

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function formatted(value: string) {
  return dateTime.format(new Date(value))
}

const methodNames: Record<AdminUser['sign_in_methods'][number], string> = {
  password: 'password',
  passkey: 'passkey',
  provider: 'identity provider',
}

// waysOf says in words how the account can sign in.
function waysOf(account: AdminUser) {
  const names = account.sign_in_methods.map((method) => methodNames[method]).join(', ')

  return names ? names[0]!.toUpperCase() + names.slice(1) : 'None'
}

// The server refuses to disable or delete the account of whoever asks.
const isOwn = computed(() => user !== undefined && user.id === session.user.value?.id)

// Each opening of the dialog is a showing of its own. An answer that arrives in a later one is not shown in it.
let showing = 0

// Closing the dialog forgets what it showed: a reset link is shown once, and a question left unanswered is not
// answered by opening the dialog again.
watch(open, (isOpen) => {
  if (!isOpen) {
    showing++
    confirming.value = null
    issuedReset.value = null
    actionError.value = ''
    tooOld.value = false
  }
})

const questions: Record<Action, { title: (name: string) => string; says: string; does: string }> = {
  disable: {
    title: (name) => `Disable ${name}?`,
    says: 'They are signed out everywhere at once, an open reset link stops working, and they cannot sign in until the account is enabled again.',
    does: 'Disable',
  },
  'end-sessions': {
    title: (name) => `End the sessions of ${name}?`,
    says: 'They are signed out everywhere and have to sign in again.',
    does: 'End sessions',
  },
  'revoke-link': {
    title: (name) => `Revoke the reset link of ${name}?`,
    says: 'The link stops working. You can issue a new one.',
    does: 'Revoke link',
  },
  'remove-authenticator': {
    title: (name) => `Remove the authenticator app of ${name}?`,
    says: 'Their password then signs in by itself again, their recovery codes stop working, and they are signed out everywhere.',
    does: 'Remove authenticator app',
  },
  delete: {
    title: (name) => `Delete ${name}?`,
    says: 'The account and all the data it owns are removed. This cannot be undone.',
    does: 'Delete account',
  },
}

const question = computed(() => questions[confirming.value ?? 'delete'])

// externalSays is what the questions say behind a login in front of the service.
const externalSays: Partial<Record<Action, string>> = {
  disable: 'They have no access until the account is enabled again.',
  delete: `${questions.delete.says} While they are in the list of users, their next visit creates a new, empty account.`,
}

// A link that is revoked can be replaced only while reset links are issued.
const asks = computed(() => {
  if (session.isExternal.value) {
    return externalSays[confirming.value ?? 'delete'] ?? question.value.says
  }

  return confirming.value === 'revoke-link' && passwordSignIn === false
    ? 'The link stops working.'
    : question.value.says
})

// On one's own account the question speaks to the reader, who is the one signed out.
const says = computed(() => {
  if (!isOwn.value) {
    return asks.value
  }

  return confirming.value === 'end-sessions'
    ? 'This is your own account. You are signed out everywhere, this browser included, and have to sign in again.'
    : `This is your own account. ${asks.value}`
})

const asked = computed({
  get: () => confirming.value !== null,
  set: (value: boolean) => {
    if (!value) {
      confirming.value = null
    }
  },
})

// buttonOf is the button a click event came from. It reads the button at once: the event no longer knows it after the
// first await.
function buttonOf(event: Event): HTMLElement | null {
  return event.currentTarget instanceof HTMLElement ? event.currentTarget : null
}

// The button that put the question, which has the focus again once the question is gone.
let asking: HTMLElement | null = null

function confirmFirst(action: Action, event: Event) {
  if (busy.value) {
    return
  }
  asking = buttonOf(event)
  confirming.value = action
}

// perform sends one action on the account shown and says how it went: a success in a toast, a refusal at the actions,
// or in a toast too when the dialog of that account is no longer there. Once it is answered the focus goes back to
// trigger, or to the heading of the actions when that is gone. leaves marks an action that ends the session this page
// uses when the server accepts it: there is nothing to load then, and the page leaves for the sign-in page. done may be
// a function, for words that depend on what the answer found. It says whether the server accepted the action.
async function perform(
  account: AdminUser,
  send: () => Promise<PageAnswer<unknown>>,
  done: string | (() => string),
  trigger: HTMLElement | null,
  leaves = false,
): Promise<boolean> {
  if (busy.value) {
    return false
  }

  busy.value = true
  actionError.value = ''
  tooOld.value = false
  const mine = showing
  const answer = await ask(send)
  if (answer.response?.status === 401) {
    busy.value = false
    await sessionEnded()

    return false
  }

  const accepted = answer.response?.ok === true
  if (accepted) {
    toasts.success(typeof done === 'string' ? done : done())
    if (leaves) {
      busy.value = false
      await sessionEnded()

      return true
    }
  }
  await reload()
  if (!accepted) {
    if (mine !== showing || user?.id !== account.id) {
      toasts.error(reasonOf(answer))
    } else if (answer.error?.code === 'reconfirmation_required') {
      tooOld.value = true
    } else {
      actionError.value = reasonOf(answer)
    }
  }
  busy.value = false
  await focusAfterAction(
    () => trigger,
    () => actionsHeading.value,
  )

  return accepted
}

function path(account: AdminUser) {
  return { params: { path: { id: account.id } } }
}

function setStatus(account: AdminUser, status: AdminUser['status'], trigger: HTMLElement | null) {
  return perform(
    account,
    () => api.PUT('/api/v1/admin/users/{id}/status', { ...path(account), body: { status } }),
    `${account.display_name} is ${status === 'active' ? 'enabled' : 'disabled'}.`,
    trigger,
  )
}

// toggleStatus is the one button that disables an active account, after asking, and enables a disabled one. It stays
// the same element when the status changes, so that the focus it holds stays with it.
function toggleStatus(account: AdminUser, event: Event) {
  if (account.status === 'active') {
    return confirmFirst('disable', event)
  }

  return setStatus(account, 'active', buttonOf(event))
}

async function issueResetLink(account: AdminUser, event: Event) {
  if (busy.value) {
    return
  }
  issuedReset.value = null
  const mine = showing
  // Whether a link arrived that this showing of the dialog is no longer there for, which only the answer can tell:
  // the dialog may also close later, with the link seen, or without any link having been issued.
  let unseen = false
  const issued = `A reset link is issued for ${account.display_name}.`
  await perform(
    account,
    async () => {
      const answer = await api.POST('/api/v1/admin/users/{id}/reset-link', path(account))
      if (answer.data) {
        unseen = mine !== showing
        if (!unseen) {
          issuedReset.value = {
            userId: account.id,
            url: answer.data.url,
            expiresAt: answer.data.expires_at,
          }
        }
      }

      return answer
    },
    // The link is shown only once, so whoever cannot see it appear is told that it did.
    () => (unseen ? issued : `${issued} It is shown below the actions, this once.`),
    buttonOf(event),
  )
  if (unseen) {
    // The success said that there is a link, so this says why it is not to be seen.
    toasts.info(
      `The reset link for ${account.display_name} is not shown, as the dialog was closed. Issue another one.`,
    )
  }
}

function endSessions(account: AdminUser, trigger: HTMLElement | null) {
  return perform(
    account,
    () => api.DELETE('/api/v1/admin/users/{id}/sessions', path(account)),
    `The sessions of ${account.display_name} are ended.`,
    trigger,
    // One's own sessions include the one of this page.
    isOwn.value,
  )
}

async function confirmed(account: AdminUser) {
  switch (confirming.value) {
    case 'disable':
      return setStatus(account, 'disabled', asking)
    case 'end-sessions':
      return endSessions(account, asking)
    case 'revoke-link': {
      const revoked = await perform(
        account,
        () => api.DELETE('/api/v1/admin/users/{id}/reset-link', path(account)),
        `The reset link of ${account.display_name} is revoked.`,
        asking,
      )
      if (revoked) {
        issuedReset.value = null
      }

      return
    }
    case 'remove-authenticator':
      return perform(
        account,
        () => api.DELETE('/api/v1/admin/users/{id}/authenticator', path(account)),
        `The authenticator app of ${account.display_name} is removed.`,
        asking,
      )
    case 'delete':
      return perform(
        account,
        () => api.DELETE('/api/v1/admin/users/{id}', path(account)),
        `${account.display_name} is deleted.`,
        asking,
      )
  }
}
</script>

<template>
  <DetailDialog v-model:open="open" :title="user?.display_name ?? 'Account'">
    <div v-if="user" class="flex max-w-2xl flex-col gap-6">
      <dl
        class="grid grid-cols-1 gap-x-4 gap-y-1 min-[20rem]:grid-cols-[max-content_minmax(0,1fr)]"
      >
        <dt class="font-semibold">Email</dt>
        <dd class="break-all">{{ user.email }}</dd>
        <dt class="font-semibold">Role</dt>
        <dd>{{ user.is_admin ? 'Administrator' : 'User' }}</dd>
        <dt class="font-semibold">Status</dt>
        <dd>{{ user.status === 'active' ? 'Active' : 'Disabled' }}</dd>
        <template v-if="!session.isExternal.value">
          <dt class="font-semibold">Ways to sign in</dt>
          <dd>{{ waysOf(user) }}</dd>
          <dt class="font-semibold">Authenticator app</dt>
          <dd>{{ user.has_authenticator ? 'Set up' : 'Not set up' }}</dd>
        </template>
        <template v-if="user.reset_link_expires_at && !session.isExternal.value">
          <dt class="font-semibold">Open reset link</dt>
          <dd>
            valid until
            <time :datetime="user.reset_link_expires_at">{{
              formatted(user.reset_link_expires_at)
            }}</time>
          </dd>
        </template>
      </dl>

      <section :aria-labelledby="actionsId" class="flex flex-col gap-3">
        <h3 :id="actionsId" ref="actionsHeading" tabindex="-1" class="title-sub">Actions</h3>
        <SignInAgain v-if="tooOld" action="This change" next="make it again" />
        <p v-if="actionError" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ actionError }}
        </p>
        <p v-if="isOwn">This is your own account. You cannot disable or delete your own account.</p>
        <p v-if="isOwn && !session.isExternal.value">Change your own password under Account.</p>
        <p v-if="isOwn && user.has_authenticator && !session.isExternal.value">
          Remove your own authenticator app under Security.
        </p>
        <div class="flex flex-wrap gap-2">
          <button
            v-if="!isOwn"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="toggleStatus(user, $event)"
          >
            {{ user.status === 'active' ? 'Disable' : 'Enable' }}
          </button>
          <template v-if="!session.isExternal.value">
            <button
              v-if="!isOwn && passwordSignIn !== false"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              @click="issueResetLink(user, $event)"
            >
              Issue reset link
            </button>
            <button
              v-if="user.reset_link_expires_at"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              @click="confirmFirst('revoke-link', $event)"
            >
              Revoke reset link
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              @click="confirmFirst('end-sessions', $event)"
            >
              End sessions
            </button>
            <button
              v-if="!isOwn && user.has_authenticator"
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              @click="confirmFirst('remove-authenticator', $event)"
            >
              Remove authenticator app
            </button>
          </template>
          <button
            v-if="!isOwn"
            v-unavailable="busy"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            @click="confirmFirst('delete', $event)"
          >
            Delete account
          </button>
        </div>
        <div v-if="!session.isExternal.value && passwordSignIn === false">
          <p>Password sign-in is turned off, so no reset link can be issued.</p>
          <RouterLink :to="{ name: 'admin-instance' }" :class="linkClass"
            >Go to Instance settings</RouterLink
          >
        </div>
        <p v-else-if="!isOwn && !session.isExternal.value" class="text-sm text-muted-foreground">
          A new reset link ends the one that is open.
        </p>
      </section>

      <ShownOnceLink
        v-if="issuedReset && issuedReset.userId === user.id"
        kind="reset"
        label="Reset link"
        :url="issuedReset.url"
        :expires-at="issuedReset.expiresAt"
      >
        Reset link for <strong>{{ user.display_name }}</strong>,
      </ShownOnceLink>
    </div>
  </DetailDialog>
  <!-- Beside the dialog and not in it, so that no key or click of the question reaches the dialog behind it. -->
  <ConfirmDialog
    v-model:open="asked"
    :title="question.title(user?.display_name ?? '')"
    :confirm="question.does"
    @confirm="user && confirmed(user)"
  >
    <p>{{ says }}</p>
  </ConfirmDialog>
</template>
