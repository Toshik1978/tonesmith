import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import EmptyState from './EmptyState.vue'

describe('empty state', () => {
  it('shows its title as a heading and its description', () => {
    const wrapper = mount(EmptyState, {
      props: { title: 'No jobs yet', description: 'Jobs you track will appear here.' },
    })

    expect(wrapper.get('h2').text()).toBe('No jobs yet')
    expect(wrapper.text()).toContain('Jobs you track will appear here.')
  })

  it.each([
    [undefined, 'h2', 'title-page'],
    [3, 'h3', 'title-section'],
    [4, 'h4', 'title-sub'],
  ] as const)('has the heading level %s asks for, and its title style', (level, tag, style) => {
    const wrapper = mount(EmptyState, {
      props: { title: 'Nothing yet', description: 'Soon.', level },
    })

    expect(wrapper.get(tag).text()).toBe('Nothing yet')
    expect(wrapper.get(tag).classes()).toEqual([style])
  })

  it('leaves out the icon and the action when it is given none', () => {
    const wrapper = mount(EmptyState, { props: { title: 'Nothing', description: 'Nothing here.' } })

    expect(wrapper.find('[data-empty-icon]').exists()).toBe(false)
    expect(wrapper.find('[data-empty-action]').exists()).toBe(false)
  })

  it('shows an icon, hidden from assistive technology, and an action when given them', () => {
    const wrapper = mount(EmptyState, {
      props: { title: 'Nothing', description: 'Nothing here.' },
      slots: {
        icon: '<svg data-testid="icon" />',
        action: '<button type="button">Add a job</button>',
      },
    })

    const icon = wrapper.get('[data-empty-icon]')
    expect(icon.attributes('aria-hidden')).toBe('true')
    expect(icon.find('[data-testid="icon"]').exists()).toBe(true)
    expect(wrapper.get('[data-empty-action] button').text()).toBe('Add a job')
  })
})
