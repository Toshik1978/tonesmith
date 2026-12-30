import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

import { createToasts, toastsKey } from '../composables/useToasts'
import { setTwice } from '../testing/recipeClasses'
import ToastHost from './ToastHost.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

enableAutoUnmount(afterEach)
beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

// host mounts the toasts; in the document when attachTo says so, because only what is in it can take the focus.
function host(attachTo?: HTMLElement) {
  const toasts = createToasts()
  const wrapper = mount(ToastHost, {
    attachTo,
    global: { provide: { [toastsKey as symbol]: toasts } },
  })

  return { wrapper, toasts }
}

describe('toast host', () => {
  it('has a polite and an assertive live region, present before any toast, that claim no role of the page', () => {
    const { wrapper } = host()

    // A role of alert or status here would be found by every page's own alerts and statuses.
    expect(wrapper.find('[role]').exists()).toBe(false)
    expect(wrapper.get('[aria-live="polite"]').attributes('aria-live')).toBe('polite')
    expect(wrapper.get('[aria-live="assertive"]').attributes('aria-live')).toBe('assertive')
    expect(wrapper.findAll('[data-toast]')).toHaveLength(0)
  })

  // Content outside a landmark is lost to a screen reader that moves by landmarks, and axe says so (rule region). A toast
  // can stay until it is dismissed, as the one after a reload for another account does (api/expectedUser.ts).
  it('puts its live regions and its toasts in one landmark of their own', async () => {
    const { wrapper, toasts } = host(document.body)

    toasts.info('Stays', { timeoutMs: 0 })
    await nextTick()

    const landmark = document.querySelector('section[aria-label="Notifications"]')!
    expect(landmark).not.toBeNull()
    expect(landmark.querySelectorAll('[aria-live]')).toHaveLength(2)
    expect(landmark.querySelector('[data-toast]')?.textContent).toContain('Stays')
    wrapper.unmount()
  })

  it('shows success and info messages in the polite region and errors in the assertive one', async () => {
    const { wrapper, toasts } = host()

    toasts.success('Saved')
    toasts.info('Syncing')
    toasts.error('Could not save')
    await nextTick()

    expect(wrapper.get('[aria-live="polite"]').text()).toContain('Saved')
    expect(wrapper.get('[aria-live="polite"]').text()).toContain('Syncing')
    expect(wrapper.get('[aria-live="polite"]').text()).not.toContain('Could not save')
    expect(wrapper.get('[aria-live="assertive"]').text()).toContain('Could not save')
    expect(wrapper.get('[aria-live="assertive"]').text()).not.toContain('Saved')
  })

  it('announces the message without the dismiss button, which is described by its message', async () => {
    const { wrapper, toasts } = host()
    toasts.error('Could not save')
    await nextTick()

    const region = wrapper.get('[aria-live="assertive"]')
    expect(region.text()).toBe('Error: Could not save')
    expect(region.find('button').exists()).toBe(false)
    const toast = wrapper.get('[data-toast]')
    expect(toast.element.closest('[aria-live]')).toBeNull()
    const described = toast.get('button').attributes('aria-describedby')
    expect(toast.get(`#${described}`).text()).toBe('Error: Could not save')
  })

  it.each([
    ['pointerenter', 'pointerleave'],
    ['focusin', 'focusout'],
  ])('does not time out a toast between %s and %s', async (start, end) => {
    const { wrapper, toasts } = host()
    toasts.success('Saved')
    await nextTick()
    const toast = wrapper.get('[data-toast]')
    await toast.trigger(start)
    vi.advanceTimersByTime(60_000)
    expect(toasts.items.value).toHaveLength(1)
    await toast.trigger(end)
    vi.advanceTimersByTime(5_000)
    expect(toasts.items.value).toHaveLength(0)
  })

  it('leaves no timer behind when the toast that holds the focus is dismissed with its button', async () => {
    const { wrapper, toasts } = host()
    toasts.error('Could not save')
    await nextTick()
    const toast = wrapper.get('[data-toast]')
    await toast.trigger('pointerenter')
    await toast.trigger('focusin')

    await toast.get('button').trigger('click')
    vi.advanceTimersByTime(60_000)

    expect(toasts.items.value).toHaveLength(0)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('has one stack that holds the toasts as its own children', async () => {
    const { wrapper, toasts } = host()
    toasts.info('One')
    toasts.info('Two')
    await nextTick()

    const stack = wrapper.get('[data-toasts]')
    expect(stack.element.querySelectorAll(':scope > [data-toast]')).toHaveLength(2)
    expect(stack.classes()).not.toContain('toast')
    // Above the bottom bar and the player, where there are any.
    expect(stack.classes()).toContain('bottom-[calc(var(--bottom-space)+1rem)]')
    expect(setTwice(stack.attributes('class')!)).toEqual([])
  })

  it('draws each toast as the alert of its kind, with the ghost icon button to dismiss it', async () => {
    const { wrapper, toasts } = host()
    toasts.success('Saved')
    toasts.info('Syncing')
    toasts.error('Could not save')
    await nextTick()

    const shown = wrapper.findAll('[data-toast]')
    const variants = ['success', 'info', 'destructive'] as const
    expect(shown).toHaveLength(variants.length)
    for (const [index, toast] of shown.entries()) {
      expect(toast.classes()).toEqual(alertVariants({ variant: variants[index] }).split(' '))
      const button = toast.get('button')
      expect(button.classes()).toEqual(
        expect.arrayContaining(buttonVariants({ variant: 'ghost', size: 'icon' }).split(' ')),
      )
      expect(button.classes()).not.toContain('btn')
      expect(setTwice(toast.attributes('class')!)).toEqual([])
      expect(setTwice(button.attributes('class')!)).toEqual([])
    }
  })

  it('labels each toast with its kind in words, not only in colour', async () => {
    const { wrapper, toasts } = host()

    toasts.success('Saved')
    toasts.error('Could not save')
    toasts.info('Syncing')
    await nextTick()

    const labels = wrapper.findAll('[data-toast]').map((toast) => toast.get('strong').text())
    expect(labels).toEqual(['Success:', 'Info:', 'Error:'])
  })

  it('dismisses a toast with its dismiss button, which has an accessible name', async () => {
    const { wrapper, toasts } = host()
    toasts.info('One')
    toasts.info('Two')
    await nextTick()

    const button = wrapper.get('[data-toast] button')
    expect(button.attributes('type')).toBe('button')
    expect(button.attributes('aria-label')).toBe('Dismiss notification')
    await button.trigger('click')

    expect(wrapper.findAll('[data-toast]')).toHaveLength(1)
    expect(wrapper.text()).toContain('Two')
    expect(wrapper.text()).not.toContain('One')
  })

  it('removes a toast from the page when its timeout runs out', async () => {
    const { wrapper, toasts } = host()
    toasts.success('Saved')
    await nextTick()

    vi.advanceTimersByTime(5000)
    await nextTick()

    expect(wrapper.findAll('[data-toast]')).toHaveLength(0)
  })

  it('shows its regions inside the container that has taken the toasts, and in place again once it lets go', async () => {
    const { wrapper, toasts } = host()
    const container = document.createElement('div')
    document.body.append(container)
    toasts.info('One')

    const release = toasts.hostIn(container)
    await nextTick()

    expect(container.querySelector('[aria-live="polite"]')?.textContent).toContain('One')
    expect(container.querySelector('[aria-live="assertive"]')).not.toBeNull()
    expect(wrapper.find('[aria-live="polite"]').exists()).toBe(false)

    release()
    await nextTick()

    expect(container.querySelector('[aria-live="polite"]')).toBeNull()
    expect(wrapper.get('[aria-live="polite"]').text()).toContain('One')
    container.remove()
  })

  it('keeps the focus in the container when the dismissed toast had it, so a modal dialog does not lose it', async () => {
    const { toasts } = host()
    const container = document.createElement('div')
    container.tabIndex = -1
    document.body.append(container)
    toasts.hostIn(container)
    toasts.error('Could not save')
    await nextTick()
    const button = container.querySelector('button')!
    button.focus()

    button.click()
    await nextTick()

    expect(container.querySelector('button')).toBeNull()
    expect(document.activeElement).toBe(container)
    container.remove()
  })

  it('gives the focus back to where it came from when the dismissed toasts had it', async () => {
    const { wrapper, toasts } = host(document.body)
    toasts.info('One')
    toasts.info('Two')
    await nextTick()
    // Vue ignores a bubbling event of the very millisecond in which its listener was added.
    vi.advanceTimersByTime(1)
    const other = document.createElement('button')
    document.body.append(other)
    other.focus()
    const [first, second] = wrapper.findAll<HTMLButtonElement>('[data-toast] button')
    // Moving from one toast to the next is not coming from outside.
    first.element.focus()
    second.element.focus()
    expect(document.activeElement).toBe(second.element)

    second.element.click()
    await nextTick()
    await nextTick()

    expect(document.activeElement).toBe(other)
    other.remove()
  })

  it('gives the focus to the content of the page when it came from nowhere', async () => {
    const { wrapper, toasts } = host(document.body)
    const main = document.createElement('main')
    document.body.append(main)
    toasts.info('One')
    await nextTick()
    const button = wrapper.get<HTMLButtonElement>('[data-toast] button').element
    button.focus()

    button.click()
    await nextTick()
    await nextTick()

    expect(document.activeElement).toBe(main)
    main.blur()
    expect(main.hasAttribute('tabindex')).toBe(false)
    main.remove()
  })

  it('leaves the focus alone when a toast is dismissed in the page', async () => {
    const { wrapper, toasts } = host()
    toasts.info('One')
    toasts.info('Two')
    await nextTick()
    const other = document.createElement('button')
    document.body.append(other)
    other.focus()

    await wrapper.get('[data-toast] button').trigger('click')

    expect(document.activeElement).toBe(other)
    other.remove()
  })
})

describe('a toast with a link', () => {
  it('leads to the page and goes, and its link is not read out as part of the message', async () => {
    const page = { template: '<p />' }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: page },
        { path: '/books/:id', name: 'book', component: page },
      ],
    })
    const toasts = createToasts()
    const wrapper = mount(ToastHost, {
      global: { plugins: [router], provide: { [toastsKey as symbol]: toasts } },
    })
    toasts.success('Old is a new book.', {
      link: { label: 'Go to the book', to: { name: 'book', params: { id: '7' } } },
    })
    await nextTick()

    const link = wrapper.get('[data-toast] a')
    expect(link.text()).toBe('Go to the book')
    expect(link.attributes('href')).toBe('/books/7')
    expect(link.classes()).toEqual(expect.arrayContaining(['min-h-11', 'underline']))
    expect(wrapper.get('[aria-live="polite"]').text()).not.toContain('Go to the book')

    await link.trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('book'))
    expect(wrapper.find('[data-toast]').exists()).toBe(false)
  })
})
