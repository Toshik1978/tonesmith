<script setup lang="ts">
import { onMounted, ref } from 'vue'

import { useApi } from '../../api/client'
import type { components } from '../../api/schema'
import EmptyState from '../../components/EmptyState.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { focusAfterAction } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useRetryLoad } from '../../composables/useRetryLoad'
import { useSession } from '../../composables/useSession'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { vUnavailable } from '../../directives/unavailable'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'

defineOptions({ name: 'AdminSecurityEvents' })

type SecurityEvent = components['schemas']['SecurityEvent']

const api = useApi()
const session = useSession()
const sessionEnded = useSessionEnded()

const loaded = ref(false)
const events = ref<SecurityEvent[]>([])
// nextCursor is where the next, older page starts; empty when this is the last page.
const nextCursor = ref('')
const loadingMore = ref(false)
// loadError is why the first page is not shown, and moreError why a further one could not be added. The first has a
// button for another try; the second does not, because Load more is the other try.
const loadError = ref('')
const moreError = ref('')
// Another try cannot help against a refusal.
const refused = ref(false)
const tableBox = ref<HTMLElement | null>(null)
const heading = ref<HTMLElement | null>(null)
const moreButton = ref<HTMLButtonElement | null>(null)

const firstFailed = 'The security events could not be loaded.'
const moreFailed = 'The next security events could not be loaded. Try again.'

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

// The words for the kinds of events the service records (see the security log of the service). A kind this page does
// not know yet is shown in words made from its name.
const kindLabels: Record<string, string> = {
  sign_in_succeeded: 'Sign-in succeeded',
  sign_in_failed: 'Sign-in failed',
  signed_out: 'Signed out',
  sessions_ended: 'Sessions ended',
  invite_issued: 'Invite issued',
  invite_revoked: 'Invite revoked',
  invite_used: 'Invite used',
  setup_link_issued: 'Setup link issued',
  reset_link_issued: 'Reset link issued',
  reset_link_revoked: 'Reset link revoked',
  password_changed: 'Password changed',
  display_name_changed: 'Display name changed',
  user_disabled: 'User disabled',
  user_enabled: 'User enabled',
  user_deleted: 'User deleted',
  identity_linked: 'Identity linked',
  identity_unlinked: 'Identity unlinked',
  instance_setting_changed: 'Instance setting changed',
  provider_changed: 'Identity provider changed',
  account_deleted: 'Account deleted',
  data_exported: 'Data exported',
  authenticator_added: 'Authenticator app added',
  authenticator_removed: 'Authenticator app removed',
  recovery_codes_created: 'Recovery codes created',
  recovery_code_used: 'Recovery code used',
  passkey_added: 'Passkey added',
  passkey_removed: 'Passkey removed',
  password_removed: 'Password removed',
  library_connected: 'Library connected',
  library_shared: 'Library shared with everyone',
  library_unshared: 'Library no longer shared',
  library_disconnected: 'Library disconnected',
  library_adding_allowed: 'Adding files to a library allowed',
  library_adding_ended: 'Adding files to a library ended',
}

function kindLabel(kind: string): string {
  const known = kindLabels[kind]
  if (known) {
    return known
  }

  const words = kind.replaceAll('_', ' ').trim()

  return words.charAt(0).toUpperCase() + words.slice(1)
}

// The server leaves the address out when the user is gone, and gives only their ID. An event about somebody without an
// account loses even that when the address goes, except for these kinds, which may have no target to begin with.
const neverTarget = new Set([
  'sign_in_failed',
  'setup_link_issued',
  'instance_setting_changed',
  'provider_changed',
  'library_connected',
  'library_shared',
  'library_disconnected',
])

// detailOf returns the detail of event as a plain object; the server gives none for an event that has no extras.
function detailOf(event: SecurityEvent): Record<string, unknown> {
  return (event.detail as Record<string, unknown> | undefined) ?? {}
}

// deletedUser names a user of whom only the ID is left.
const deletedUser = (id: string) => `Deleted user (ID ${id})`

// actorLabel names the actor. What the operator does on the command line has no user as its actor and comes from no
// address.
function actorLabel(event: SecurityEvent): string {
  if (event.actor) {
    return event.actor
  }

  if (event.actor_id) {
    return deletedUser(event.actor_id)
  }

  if (!event.ip) {
    return 'Operator command'
  }

  return 'None'
}

// targetLabel names the target.
function targetLabel(event: SecurityEvent): string {
  if (event.target) {
    return event.target
  }

  if (event.target_id) {
    return deletedUser(event.target_id)
  }

  return neverTarget.has(event.kind) ? 'None' : 'Deleted user'
}

// detailLabel says in a few words what an event changed. Only the documented, non-sensitive keys are shown, and only
// for the kinds that have them: the setting key of a setting change, the provider and the action of a provider
// change. Nothing else of the detail is rendered.
function detailLabel(event: SecurityEvent): string {
  const detail = detailOf(event)

  if (event.kind === 'instance_setting_changed' && typeof detail.key === 'string') {
    return `Setting: ${detail.key}`
  }

  if (event.kind === 'provider_changed' && typeof detail.provider === 'string') {
    const action = typeof detail.action === 'string' ? `, ${detail.action}` : ''

    return `Provider: ${detail.provider}${action}`
  }

  return ''
}

// fetchPage asks for the page that starts at cursor, the newest when there is none. The server decides on every
// request whether the user is an administrator, so one whose rights were taken away meanwhile is told so.
async function fetchPage(cursor: string) {
  const { data, response, error } = await ask(() =>
    api.GET('/api/v1/admin/security-events', { params: { query: cursor ? { cursor } : {} } }),
  )
  if (data) {
    return data
  }

  // A login in front of the service leads nowhere from here when it ended, so the page says that it failed.
  if (response?.status === 401 && !session.isExternal.value) {
    await sessionEnded()

    return undefined
  }

  const forbidden = response?.status === 403
  const failed = cursor ? moreFailed : firstFailed
  const message = forbidden ? reasonOf({ response, error }) : failed
  if (cursor) {
    moreError.value = message
  } else {
    refused.value = forbidden
    loadError.value = message
  }

  return undefined
}

async function loadFirst() {
  const page = await fetchPage('')
  if (page) {
    events.value = page.events
    nextCursor.value = page.next_cursor ?? ''
    loaded.value = true
    loadError.value = ''
  }
}

onMounted(loadFirst)

const { retrying, retry } = useRetryLoad(loadFirst, () => heading.value)

async function loadMore() {
  if (loadingMore.value || !nextCursor.value) {
    return
  }

  loadingMore.value = true
  moreError.value = ''

  const page = await fetchPage(nextCursor.value)
  if (page) {
    events.value = [...events.value, ...page.events]
    nextCursor.value = page.next_cursor ?? ''
  }

  loadingMore.value = false

  // The button goes away with the last page; the focus goes to the table rather than to the top of the page.
  await focusAfterAction(
    () => moreButton.value,
    () => tableBox.value,
  )
}

// The classes of the column heads and the cells of the table.
const headClass = 'px-3 py-2 align-middle font-semibold whitespace-nowrap text-muted-foreground'
const cellClass = 'px-3 py-2 align-middle'
</script>

<template>
  <section aria-labelledby="security-events-heading" class="flex flex-col gap-4">
    <h3 id="security-events-heading" ref="heading" tabindex="-1" class="title-section">
      Security events
    </h3>

    <LoadingMessage v-if="!loaded && !loadError" text="Loading security events…" />
    <LoadFailure
      v-if="!loaded && loadError"
      :message="loadError"
      :retry="!refused"
      :busy="retrying"
      @retry="retry"
    />
    <p v-if="moreError" role="alert" :class="alertVariants({ variant: 'destructive' })">
      {{ moreError }}
    </p>

    <template v-if="loaded">
      <EmptyState
        v-if="events.length === 0"
        :level="4"
        title="No security events yet"
        description="Sign-ins, invites, password resets and changes made by administrators are recorded here, newest first."
      />

      <template v-else>
        <!-- A table of columns is the one thing a phone screen may scroll sideways, inside its own box, which the
             keyboard can reach. -->
        <section
          ref="tableBox"
          aria-label="Security events table"
          class="overflow-x-auto focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          tabindex="0"
        >
          <table class="w-full text-left text-sm">
            <thead>
              <tr class="border-b border-border">
                <th scope="col" :class="headClass">Time</th>
                <th scope="col" :class="headClass">Event</th>
                <th scope="col" :class="headClass">Actor</th>
                <th scope="col" :class="headClass">Target</th>
                <th scope="col" :class="headClass">Detail</th>
                <th scope="col" :class="headClass">Address</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="event in events" :key="event.id" class="border-b border-border">
                <td :class="cellClass">
                  <time :datetime="event.occurred_at">{{
                    dateTime.format(new Date(event.occurred_at))
                  }}</time>
                </td>
                <td :class="cellClass">{{ kindLabel(event.kind) }}</td>
                <td :class="cellClass">{{ actorLabel(event) }}</td>
                <td :class="cellClass">{{ targetLabel(event) }}</td>
                <td :class="cellClass">{{ detailLabel(event) }}</td>
                <td :class="cellClass">{{ event.ip || 'None' }}</td>
              </tr>
            </tbody>
          </table>
        </section>

        <div v-if="nextCursor">
          <button
            ref="moreButton"
            v-unavailable="loadingMore"
            type="button"
            :class="buttonVariants({ variant: 'outline' })"
            data-action="load-more"
            @click="loadMore"
          >
            Load more
          </button>
        </div>
      </template>
    </template>
  </section>
</template>
