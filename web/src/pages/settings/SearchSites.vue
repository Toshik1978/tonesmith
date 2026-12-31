<script setup lang="ts">
import { nextTick, reactive, ref, shallowRef, useId } from 'vue'

import { useApi } from '../../api/client'
import { fieldErrors } from '../../api/problems'
import type { components } from '../../api/schema'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import DetailDialog from '../../components/DetailDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import LoadFailure from '../../components/LoadFailure.vue'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { inputClass } from '../../components/ui/field'
import { focusAfterAction, focusRefused } from '../../composables/focusAfterAction'
import { ask, reasonOf } from '../../composables/pageRequest'
import { useGoneRefusal } from '../../composables/useGoneRefusal'
import { usePageLoad } from '../../composables/usePageLoad'
import { useSessionEnded } from '../../composables/useSessionEnded'
import { useToasts } from '../../composables/useToasts'
import { vUnavailable } from '../../directives/unavailable'

// SearchSites is where a user keeps the sites on which they look for a tab. The server stores the list as a whole, so
// each change sends the whole list and shows the one that the server answers with.
defineOptions({ name: 'SettingsSearchSites' })

type Site = components['schemas']['SearchSite']
// A site has no ID. The key keeps its place on the page, and the focus in it, when the list is ordered.
type Row = Site & { key: number }

const api = useApi()
const sessionEnded = useSessionEnded()
const toasts = useToasts()
const toldElsewhere = useGoneRefusal()

const heading = ref<HTMLElement | null>(null)

let keys = 0
const rowsOf = (sites: Site[], known: Row[] = []): Row[] =>
  sites.map((site, index) => ({ ...site, key: known[index]?.key ?? ++keys }))

const {
  data: rows,
  loadError,
  retrying,
  retry,
} = usePageLoad(
  async () => {
    const { data, response } = await api.GET('/api/v1/me/search-sites')
    if (response.status === 401) {
      await sessionEnded()
    }

    return { data: data && rowsOf(data.sites) }
  },
  'Your search sites could not be loaded.',
  () => heading.value,
)

const busy = ref(false)
// What the server refused, said at the site, or without a key at the button that restores the list.
const failure = ref<{ key?: number; reason: string } | null>(null)
// Where a site is after a move, for a screen reader.
const place = ref('')
// The button that started a change, which has the focus again once it is answered.
let trigger: HTMLElement | null = null

// store sends the list, or null for that of the start, and shows the one that is stored. It returns the answer when the
// list was refused and the page still has to say so.
async function store(next: Row[] | null, failed: string, closed: () => boolean = () => false) {
  busy.value = true
  failure.value = null
  place.value = ''
  const sites = next?.map(({ name, url }) => ({ name, url })) ?? null
  const answer = await ask(() => api.PUT('/api/v1/me/search-sites', { body: { sites } }))
  busy.value = false

  if (answer.data) {
    rows.value = rowsOf(answer.data.sites, next ?? [])

    return { stored: true }
  }
  if (answer.response?.status === 401) {
    await sessionEnded()
  } else if (!toldElsewhere(answer, failed, { closed: closed() })) {
    return { stored: false, refusal: answer }
  }

  return { stored: false }
}

async function move(row: Row, by: -1 | 1, event: Event) {
  const next = [...(rows.value ?? [])]
  const from = next.indexOf(row)
  if (busy.value || !next[from + by]) {
    return
  }

  trigger = event.currentTarget as HTMLElement
  next.splice(from, 1)
  next.splice(from + by, 0, row)
  const { stored, refusal } = await store(next, `Moving ${row.name} failed.`)
  if (stored) {
    place.value = `${row.name} is now ${from + by + 1} of ${next.length}.`
  } else if (refusal) {
    failure.value = { key: row.key, reason: reasonOf(refusal) }
  }
  // A browser takes the focus from a button that moves in the page.
  await focusAfterAction(
    () => trigger,
    () => heading.value,
  )
}

// The question before something is lost: a site, or without one the whole list.
const asking = ref(false)
const removing = shallowRef<Row | null>(null)

function askFirst(row: Row | null, event: Event) {
  if (busy.value) {
    return
  }

  trigger = event.currentTarget as HTMLElement
  removing.value = row
  asking.value = true
}

async function confirmed() {
  const row = removing.value
  const next = row && (rows.value ?? []).filter((one) => one !== row)
  const { stored, refusal } = await store(
    next,
    row ? `Removing ${row.name} failed.` : 'Restoring the original list failed.',
  )
  if (stored) {
    toasts.success(row ? `${row.name} is removed.` : 'The original list is back.')
  } else if (refusal) {
    failure.value = { key: row?.key, reason: reasonOf(refusal) }
  }
  await focusAfterAction(
    () => trigger,
    () => heading.value,
  )
}

// The form, which adds a site when it changes none.
const editing = ref(false)
const changing = shallowRef<Row | null>(null)
const values = reactive<Site>({ name: '', url: '' })
const errors = ref<Partial<Site>>({})
const formError = ref('')

const form = ref<HTMLFormElement | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)
const urlInput = ref<HTMLInputElement | null>(null)
const saveButton = ref<HTMLButtonElement | null>(null)
const ids = {
  name: useId(),
  nameError: useId(),
  url: useId(),
  urlHint: useId(),
  urlError: useId(),
}

async function edit(row: Row | null) {
  if (busy.value) {
    return
  }

  changing.value = row
  values.name = row?.name ?? ''
  values.url = row?.url ?? ''
  errors.value = {}
  formError.value = ''
  editing.value = true
  // The dialog opens with the next update, and only then its first field can take the focus.
  await nextTick()
  nameInput.value?.focus()
}

async function save() {
  if (busy.value) {
    return
  }

  errors.value = {}
  formError.value = ''
  const row = changing.value
  const next = [...(rows.value ?? [])]
  const index = row ? next.indexOf(row) : next.length
  next[index] = { ...values, key: row?.key ?? ++keys }

  const { stored, refusal } = await store(
    next,
    'Saving the search site failed.',
    () => !editing.value,
  )
  if (stored) {
    toasts.success(`${rows.value?.[index]?.name} is ${row ? 'saved' : 'added'}.`)
    editing.value = false
  } else if (refusal) {
    const messages = fieldErrors(refusal.error)
    errors.value = {
      name: messages[`sites.${index}.name`],
      url: messages[`sites.${index}.url`],
    }
    if (errors.value.name || errors.value.url) {
      await focusRefused(
        () => form.value,
        () => (errors.value.name ? nameInput.value : urlInput.value),
      )
    } else {
      formError.value = reasonOf(refusal)
      await focusAfterAction(() => saveButton.value)
    }
  }
}
</script>

<template>
  <section aria-labelledby="search-sites-heading" class="flex flex-col gap-4">
    <h3 id="search-sites-heading" ref="heading" tabindex="-1" class="title-section">
      Search sites
    </h3>
    <p>
      The sites where you look for a tab, a track or a lesson that you do not have, in the order in
      which they are offered to you. ToneSmith only opens them with the search filled in; it never
      contacts them itself.
    </p>

    <LoadFailure v-if="loadError" :message="loadError" :busy="retrying" @retry="retry" />
    <LoadingMessage v-else-if="!rows" text="Loading your search sites…" />

    <template v-if="rows">
      <div>
        <button v-unavailable="busy" type="button" :class="buttonVariants()" @click="edit(null)">
          Add a site
        </button>
      </div>

      <EmptyState
        v-if="rows.length === 0"
        :level="4"
        title="No search site"
        description="Add one, or restore the original list. The sites are offered where a song is missing something."
      />
      <!-- One column at every width: the order is what the list is about. -->
      <ol v-else role="list" aria-labelledby="search-sites-heading" class="flex flex-col gap-3">
        <li
          v-for="(row, index) in rows"
          :key="row.key"
          class="flex flex-col gap-2 rounded-lg border border-border p-4"
        >
          <h4 class="title-sub">{{ row.name }}</h4>
          <p class="text-sm break-all text-muted-foreground">{{ row.url }}</p>
          <p
            v-if="failure?.key === row.key"
            role="alert"
            :class="alertVariants({ variant: 'destructive' })"
          >
            {{ failure.reason }}
          </p>
          <div class="flex flex-wrap gap-2">
            <button
              v-unavailable="busy || index === 0"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Move up: ${row.name}`"
              @click="move(row, -1, $event)"
            >
              Move up
            </button>
            <button
              v-unavailable="busy || index === rows.length - 1"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Move down: ${row.name}`"
              @click="move(row, 1, $event)"
            >
              Move down
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Change ${row.name}`"
              @click="edit(row)"
            >
              Change
            </button>
            <button
              v-unavailable="busy"
              type="button"
              :class="buttonVariants({ variant: 'outline' })"
              :aria-label="`Remove ${row.name}`"
              @click="askFirst(row, $event)"
            >
              Remove
            </button>
          </div>
        </li>
      </ol>

      <p
        v-if="failure && failure.key === undefined"
        role="alert"
        :class="alertVariants({ variant: 'destructive' })"
      >
        {{ failure.reason }}
      </p>
      <div>
        <button
          v-unavailable="busy"
          type="button"
          :class="buttonVariants({ variant: 'outline' })"
          @click="askFirst(null, $event)"
        >
          Restore the original list
        </button>
      </div>
    </template>
    <p role="status" class="sr-only">{{ place }}</p>

    <DetailDialog
      v-model:open="editing"
      :title="changing ? `Change ${changing.name}` : 'Add a search site'"
    >
      <form ref="form" class="flex max-w-2xl flex-col gap-4" novalidate @submit.prevent="save">
        <p v-if="formError" role="alert" :class="alertVariants({ variant: 'destructive' })">
          {{ formError }}
        </p>
        <div class="flex flex-col gap-1">
          <label :for="ids.name" class="font-semibold"
            >Name<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <input
            :id="ids.name"
            ref="nameInput"
            v-model="values.name"
            name="name"
            type="text"
            autocomplete="off"
            required
            :class="inputClass"
            :readonly="busy"
            :aria-invalid="errors.name ? 'true' : undefined"
            :aria-describedby="errors.name ? ids.nameError : undefined"
          />
          <p v-if="errors.name" :id="ids.nameError" class="text-destructive">{{ errors.name }}</p>
        </div>
        <div class="flex flex-col gap-1">
          <label :for="ids.url" class="font-semibold"
            >Address<span aria-hidden="true" class="font-normal"> (required)</span></label
          >
          <div
            :id="ids.urlHint"
            data-hint
            class="flex flex-col gap-1 text-sm text-muted-foreground"
          >
            <p>
              Search for anything on the site, copy the address of the results, and put {query} in
              place of your words: this is where artist and title go.
            </p>
            <p>
              A search of the whole web, such as Google, also has to know what you look for. Put
              {kind} there, and it becomes “guitar tab”, “backing track” or “guitar lesson”.
            </p>
            <p class="break-all">Example: https://example.com/search?q={query}+{kind}</p>
          </div>
          <input
            :id="ids.url"
            ref="urlInput"
            v-model="values.url"
            name="url"
            type="url"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            required
            :class="inputClass"
            :readonly="busy"
            :aria-invalid="errors.url ? 'true' : undefined"
            :aria-describedby="errors.url ? `${ids.urlError} ${ids.urlHint}` : ids.urlHint"
          />
          <p v-if="errors.url" :id="ids.urlError" class="text-destructive">{{ errors.url }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button ref="saveButton" v-unavailable="busy" type="submit" :class="buttonVariants()">
            {{ changing ? 'Save site' : 'Add site' }}
          </button>
          <button
            type="button"
            :class="buttonVariants({ variant: 'ghost' })"
            @click="editing = false"
          >
            Cancel
          </button>
        </div>
      </form>
    </DetailDialog>
    <ConfirmDialog
      v-model:open="asking"
      :title="removing ? `Remove ${removing.name}?` : 'Restore the original list?'"
      :confirm="removing ? 'Remove site' : 'Restore list'"
      @confirm="confirmed"
    >
      {{
        removing
          ? 'It is no longer offered when you look for something, and its address is lost.'
          : 'You get the sites that every user starts with. The sites that you added or changed are lost.'
      }}
    </ConfirmDialog>
  </section>
</template>
