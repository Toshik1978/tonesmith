import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { nextTick } from 'vue'

import LoadFailure from './LoadFailure.vue'
import { alertVariants } from './ui/alert'
import { buttonVariants } from './ui/button'

enableAutoUnmount(afterEach)

describe('load failure', () => {
  it('shows the message in an alert with a button that asks for another try', async () => {
    const wrapper = mount(LoadFailure, { props: { message: 'The users could not be loaded.' } })

    expect(wrapper.get('[role="alert"]').text()).toContain('The users could not be loaded.')
    const button = wrapper.get('button[data-action="retry"]')
    expect(button.text()).toBe('Try again')
    await button.trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
  })

  it('is a destructive alert box with an ordinary button', () => {
    const wrapper = mount(LoadFailure, { props: { message: 'The users could not be loaded.' } })

    expect(wrapper.get('[data-load-failure]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(wrapper.get('[data-action="retry"]').classes()).toEqual(
      buttonVariants({ variant: 'outline' }).split(' '),
    )
  })

  it('offers no other try when one cannot help', () => {
    const wrapper = mount(LoadFailure, { props: { message: 'Only administrators.', retry: false } })

    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('keeps the button out of the alert, so that it is announced without it', () => {
    const wrapper = mount(LoadFailure, { props: { message: 'The users could not be loaded.' } })

    expect(wrapper.get('[role="alert"]').find('button').exists()).toBe(false)
  })

  it('does not ask again while a try is running, and keeps the button enabled for the focus', async () => {
    const wrapper = mount(LoadFailure, {
      props: { message: 'The users could not be loaded.', busy: true },
    })

    const button = wrapper.get('button[data-action="retry"]')
    expect(button.attributes('aria-disabled')).toBe('true')
    expect(button.attributes('disabled')).toBeUndefined()
    await button.trigger('click')
    expect(wrapper.emitted('retry')).toBeUndefined()

    await wrapper.setProps({ busy: false })
    expect(button.attributes('aria-disabled')).toBeUndefined()
    await button.trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
  })

  it('puts the same message into the alert again when a try failed again, so that it is announced again', async () => {
    const wrapper = mount(LoadFailure, { props: { message: 'The users could not be loaded.' } })
    const button = wrapper.get('button[data-action="retry"]').element
    const first = wrapper.get('[role="alert"]').element.firstElementChild

    await wrapper.setProps({ busy: true })
    expect(wrapper.get('[role="alert"]').element.firstElementChild).toBe(first)
    await wrapper.setProps({ busy: false })
    await nextTick()

    const second = wrapper.get('[role="alert"]').element.firstElementChild
    expect(second).not.toBe(first)
    expect(second?.textContent).toBe('The users could not be loaded.')
    expect(wrapper.get('button[data-action="retry"]').element).toBe(button)
  })

  it('puts the same message into the alert again for another failure that it tells, so that it is announced again', async () => {
    const wrapper = mount(LoadFailure, {
      props: { message: 'The users could not be loaded.', told: {} },
    })
    const first = wrapper.get('[role="alert"]').element.firstElementChild

    await wrapper.setProps({ message: 'The users could not be loaded.' })
    expect(wrapper.get('[role="alert"]').element.firstElementChild).toBe(first)
    await wrapper.setProps({ told: {} })
    await nextTick()

    const second = wrapper.get('[role="alert"]').element.firstElementChild
    expect(second).not.toBe(first)
    expect(second?.textContent).toBe('The users could not be loaded.')
  })
})
