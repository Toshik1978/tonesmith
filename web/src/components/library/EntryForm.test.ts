import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { problem, stubApi } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import EntryForm from './EntryForm.vue'

type Entry = components['schemas']['LibraryEntry']

// Changing a paper book that was added by hand (003/FR-030). Adding one is tested where it is offered, on the Library
// page.

const book = {
  id: '00000000-0000-4000-8000-000000000001',
  title: 'Kitchen Table Chords',
  person: 'Jane Example',
  description: 'First line\nSecond line',
}
const entry: Entry = {
  ...book,
  kind: 'book',
  read: { kind: 'book', title: book.title, person: book.person, description: book.description },
  corrected: [],
  songs: [],
  guessed: false,
  shared: false,
  by_hand: true,
  paper: true,
  own_paper: true,
  folders: [],
  unreachable_libraries: [],
}

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())
enableAutoUnmount(afterEach)

async function opened(answer: () => Response | Promise<Response>, shown = entry) {
  const toasts = createToasts()
  const { client, fetch } = stubApi({ [`PATCH /api/v1/library/entries/${book.id}`]: answer })
  const reload = vi.fn(() => Promise.resolve())
  const wrapper = mount(EntryForm, {
    attachTo: document.body,
    props: {
      entry: shown,
      reload,
      open: false,
      'onUpdate:open': (open: boolean) => wrapper.setProps({ open }),
    },
    global: { provide: { [apiKey as symbol]: client, [toastsKey as symbol]: toasts } },
  })
  await wrapper.setProps({ open: true })
  await flushPromises()

  return {
    wrapper,
    fetch,
    reload,
    messages: () => toasts.items.value.map(({ kind, message }) => `${kind}: ${message}`),
  }
}

describe('EntryForm for a book', () => {
  it('starts with its texts and saves them whole', async () => {
    const { wrapper, fetch, reload, messages } = await opened(() => Response.json({}))
    expect(wrapper.get('h2').text()).toBe('Change Kitchen Table Chords')
    const values = wrapper
      .findAll<HTMLInputElement>('input, textarea')
      .map(({ element }) => element.value)
    expect(values).toEqual([book.title, book.person, book.description])

    await wrapper.get('[name="person"]').setValue('')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    const request = fetch.mock.calls[0]![0]
    expect(await request.json()).toEqual({
      title: book.title,
      person: '',
      description: book.description,
    })
    expect(wrapper.props('open')).toBe(false)
    expect(reload).toHaveBeenCalledOnce()
    expect(messages()).toEqual(['success: The book is changed.'])
  })

  it('closes and tells the page when the book is gone', async () => {
    const { wrapper, reload, messages } = await opened(() =>
      problem(404, 'not_found', 'No entry has this ID.'),
    )

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.props('open')).toBe(false)
    expect(messages()).toEqual(['error: No entry has this ID.'])
    expect(reload).toHaveBeenCalledOnce()
    expect(wrapper.emitted('gone')).toHaveLength(1)
  })
})

describe('EntryForm for any other entry', () => {
  it('lets no field be changed while it is saved', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper } = await opened(() => new Promise((resolve) => (answer = resolve)), {
      ...entry,
      by_hand: false,
    })
    const kind = wrapper.get<HTMLSelectElement>('[name="kind"]').element
    expect(kind.disabled).toBe(false)
    expect(wrapper.text()).toContain('The files on the server are never changed.')

    await wrapper.get('[name="title"]').setValue('Scales')
    await wrapper.get('form').trigger('submit')
    expect(kind.disabled).toBe(true)
    expect(wrapper.get('[name="title"]').attributes()).toHaveProperty('readonly')

    answer(problem(500, 'internal_error'))
    await flushPromises()
    expect(kind.disabled).toBe(false)
  })
})
