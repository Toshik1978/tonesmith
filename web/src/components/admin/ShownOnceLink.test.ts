import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import ShownOnceLink from './ShownOnceLink.vue'

const url = `https://app.example.com/link#${'T'.repeat(43)}`
const expiresAt = '2026-01-11T00:00:00Z'

const writeText = vi.fn<(text: string) => Promise<void>>()

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
})

afterEach(() => {
  vi.restoreAllMocks()
})

function panel(props: Record<string, unknown> = {}) {
  return mount(ShownOnceLink, {
    props: { kind: 'reset', label: 'Reset link', url, expiresAt, ...props },
    slots: { default: 'Reset link for <strong>Olive</strong>,' },
  })
}

describe('shown-once link panel', () => {
  it('shows the link in a labelled read-only field, with its expiry and the promise that it is shown once', () => {
    const wrapper = panel()

    const field = wrapper.get('input[name="reset_url"]')
    expect((field.element as HTMLInputElement).value).toBe(url)
    expect(field.attributes('readonly')).toBeDefined()
    expect(wrapper.get(`label[for="${field.attributes('id')}"]`).text()).toBe('Reset link')
    expect(wrapper.get('time').attributes('datetime')).toBe(expiresAt)
    expect(wrapper.text()).toContain('Reset link for Olive')
    expect(wrapper.text()).toContain('shown only once')
  })

  it('copies the link and says so', async () => {
    const wrapper = panel()

    await wrapper.get('button[data-action="copy"]').trigger('click')
    await flushPromises()

    expect(writeText).toHaveBeenCalledWith(url)
    expect(wrapper.get('[data-copy-status]').text()).toBe('Copied.')
  })

  it('says to copy by hand when the clipboard refuses', async () => {
    writeText.mockRejectedValue(new DOMException('denied', 'NotAllowedError'))
    const wrapper = panel()

    await wrapper.get('button[data-action="copy"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-copy-status]').text()).toContain('copy it from the field')
  })

  it('forgets how the last copy went when it shows another link', async () => {
    const wrapper = panel()
    await wrapper.get('button[data-action="copy"]').trigger('click')
    await flushPromises()

    await wrapper.setProps({ url: `${url}2` })

    expect(wrapper.get('[data-copy-status]').text()).toBe('')
  })

  it('offers a Done button only when asked, and says when it is pressed', async () => {
    expect(panel().find('button[data-action="dismiss"]').exists()).toBe(false)

    const wrapper = panel({ dismissible: true })
    await wrapper.get('button[data-action="dismiss"]').trigger('click')

    expect(wrapper.emitted('dismiss')).toHaveLength(1)
  })
})
