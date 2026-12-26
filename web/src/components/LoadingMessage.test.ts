import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import LoadingMessage from './LoadingMessage.vue'

describe('LoadingMessage', () => {
  beforeEach(() => void vi.useFakeTimers())
  afterEach(() => void vi.useRealTimers())

  it('is a status that is there before its words, so that they are announced', async () => {
    const wrapper = mount(LoadingMessage, { props: { text: 'Loading jobs…' } })
    const status = wrapper.get('[role="status"]')
    expect(status.text()).toBe('')

    await vi.advanceTimersByTimeAsync(100)

    expect(status.text()).toBe('Loading jobs…')
    expect(wrapper.get('[role="status"]').element).toBe(status.element)
  })

  it('leaves no timer behind when the answer comes first', () => {
    mount(LoadingMessage, { props: { text: 'Loading jobs…' } }).unmount()

    expect(vi.getTimerCount()).toBe(0)
  })
})
