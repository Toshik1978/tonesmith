import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

import { createToasts } from './useToasts'

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('toasts', () => {
  it('starts empty and lists pushed messages in order with their kind', () => {
    const toasts = createToasts()
    expect(toasts.items.value).toEqual([])

    toasts.success('Saved')
    toasts.error('Could not save')
    toasts.info('Syncing')

    expect(toasts.items.value.map(({ kind, message }) => [kind, message])).toEqual([
      ['success', 'Saved'],
      ['error', 'Could not save'],
      ['info', 'Syncing'],
    ])
  })

  it('gives every toast its own id', () => {
    const toasts = createToasts()

    const first = toasts.success('One')
    const second = toasts.success('One')

    expect(first).not.toBe(second)
  })

  it('removes a toast when it is dismissed and leaves the others', () => {
    const toasts = createToasts()
    const first = toasts.info('One')
    toasts.info('Two')

    toasts.dismiss(first)

    expect(toasts.items.value.map((toast) => toast.message)).toEqual(['Two'])
  })

  it('ignores dismissing a toast that is already gone', () => {
    const toasts = createToasts()
    const id = toasts.info('One')

    toasts.dismiss(id)
    toasts.dismiss(id)

    expect(toasts.items.value).toEqual([])
  })

  it('dismisses a success or info toast by itself after five seconds', () => {
    const toasts = createToasts()
    toasts.success('Saved')
    toasts.info('Syncing')

    vi.advanceTimersByTime(4999)
    expect(toasts.items.value).toHaveLength(2)

    vi.advanceTimersByTime(1)
    expect(toasts.items.value).toEqual([])
  })

  it('keeps an error toast for ten seconds, so it can be read', () => {
    const toasts = createToasts()
    toasts.error('Could not save')

    vi.advanceTimersByTime(9999)
    expect(toasts.items.value).toHaveLength(1)

    vi.advanceTimersByTime(1)
    expect(toasts.items.value).toEqual([])
  })

  it('takes a timeout of its own, and keeps a toast without one until it is dismissed', () => {
    const toasts = createToasts()
    toasts.info('Quick', { timeoutMs: 1000 })
    const sticky = toasts.info('Sticky', { timeoutMs: 0 })

    vi.advanceTimersByTime(1000)
    expect(toasts.items.value.map((toast) => toast.message)).toEqual(['Sticky'])

    vi.advanceTimersByTime(60_000)
    expect(toasts.items.value).toHaveLength(1)

    toasts.dismiss(sticky)
    expect(toasts.items.value).toEqual([])
  })

  it('does not dismiss a newer toast when the timer of a dismissed one runs out', () => {
    const toasts = createToasts()
    const first = toasts.info('One')
    toasts.dismiss(first)
    vi.advanceTimersByTime(2000)
    toasts.info('Two')

    vi.advanceTimersByTime(3000)

    expect(toasts.items.value.map((toast) => toast.message)).toEqual(['Two'])
  })

  describe('while they are held', () => {
    it('keeps a toast while it is held and restarts its full time when the last hold ends', () => {
      const toasts = createToasts()
      const id = toasts.error('Could not save')
      vi.advanceTimersByTime(9_000)
      toasts.hold(id, 'pointer')
      toasts.hold(id, 'focus')
      vi.advanceTimersByTime(60_000)
      toasts.release(id, 'pointer')
      vi.advanceTimersByTime(60_000)
      expect(toasts.items.value).toHaveLength(1)

      toasts.release(id, 'focus')
      vi.advanceTimersByTime(9_999)
      expect(toasts.items.value).toHaveLength(1)
      vi.advanceTimersByTime(1)
      expect(toasts.items.value).toHaveLength(0)
    })

    it('changes nothing when a toast that is not held is released', () => {
      const toasts = createToasts()
      const id = toasts.info('Saved')
      vi.advanceTimersByTime(4_000)

      toasts.release(id, 'pointer')
      vi.advanceTimersByTime(1_000)

      expect(toasts.items.value).toHaveLength(0)
    })

    it('never times out a sticky toast, held or not, and ignores a hold on a toast that is gone', () => {
      const toasts = createToasts()
      const id = toasts.info('Stays', { timeoutMs: 0 })
      toasts.hold(id, 'pointer')
      toasts.release(id, 'pointer')
      vi.advanceTimersByTime(60_000)
      expect(toasts.items.value).toHaveLength(1)

      toasts.dismiss(id)
      toasts.hold(id, 'focus')
      toasts.release(id, 'focus')
      expect(vi.getTimerCount()).toBe(0)
    })

    it('leaves no timer and no hold behind when a held toast is dismissed', () => {
      const toasts = createToasts()
      const id = toasts.info('Held')
      toasts.hold(id, 'focus')

      toasts.dismiss(id)
      toasts.release(id, 'focus')

      expect(vi.getTimerCount()).toBe(0)
      expect(toasts.items.value).toHaveLength(0)
    })

    it('ends every hold when the toasts move to another container', async () => {
      const toasts = createToasts()
      const id = toasts.info('Moves')
      toasts.hold(id, 'pointer')
      toasts.hostIn(document.createElement('div'))
      await nextTick()
      vi.advanceTimersByTime(5_000)
      expect(toasts.items.value).toHaveLength(0)
    })
  })

  describe('where they are shown', () => {
    it('is nowhere in particular until a container takes them', () => {
      expect(createToasts().target.value).toBeNull()
    })

    it('is the container that last took them, and the one before it again once that is released', () => {
      const toasts = createToasts()
      const page = document.createElement('div')
      const dialog = document.createElement('div')

      const releasePage = toasts.hostIn(page)
      const releaseDialog = toasts.hostIn(dialog)
      expect(toasts.target.value).toBe(dialog)

      releaseDialog()
      expect(toasts.target.value).toBe(page)

      releasePage()
      expect(toasts.target.value).toBeNull()
    })

    it('keeps the newest container when an older one is released first, and ignores a second release', () => {
      const toasts = createToasts()
      const first = document.createElement('div')
      const second = document.createElement('div')
      const releaseFirst = toasts.hostIn(first)
      toasts.hostIn(second)

      releaseFirst()
      releaseFirst()

      expect(toasts.target.value).toBe(second)
    })
  })
})
