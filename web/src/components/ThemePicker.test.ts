import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import { createTheme, themeKey, themeStorageKey } from '../composables/useTheme'
import { memoryStorage } from '../testing/memoryStorage'
import { daisyClassesIn, setTwice } from '../testing/recipeClasses'
import { radioClass } from './ui/field'
import ThemePicker from './ThemePicker.vue'

function picker(stored?: string) {
  const root = document.createElement('html')
  const storage = memoryStorage(stored ? { [themeStorageKey]: stored } : {})
  const theme = createTheme(() => storage, root)
  theme.restore()
  const wrapper = mount(ThemePicker, {
    global: { provide: { [themeKey as symbol]: theme } },
  })

  return { wrapper, theme, root }
}

describe('theme picker', () => {
  it('is a labelled group of three choices, System, Light and Dark, each with an accessible name', () => {
    const { wrapper } = picker()

    const group = wrapper.get('fieldset')
    expect(group.get('legend').text()).toBe('Theme')
    const radios = wrapper.findAll<HTMLInputElement>('input[type="radio"]')
    expect(radios.map((radio) => radio.element.labels?.[0]?.textContent?.trim())).toEqual([
      'System',
      'Light',
      'Dark',
    ])
    expect(new Set(radios.map((radio) => radio.attributes('name'))).size).toBe(1)
  })

  it('has the look of the design system, without a class of DaisyUI', () => {
    const { wrapper } = picker()

    expect(wrapper.get('fieldset').classes()).toEqual(['min-w-0'])
    expect(wrapper.get('legend').classes()).toEqual(['font-semibold'])
    for (const label of wrapper.findAll('label')) {
      expect(label.classes()).toContain('min-h-11')
      expect(setTwice(label.attributes('class')!)).toEqual([])
      expect(label.get('input').classes()).toEqual(radioClass.split(' '))
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('shows the current preference as selected', () => {
    const { wrapper } = picker('dark')

    const checked = wrapper
      .findAll<HTMLInputElement>('input[type="radio"]')
      .filter((radio) => radio.element.checked)
    expect(checked.map((radio) => radio.element.value)).toEqual(['dark'])
  })

  it('selects System when nothing is stored', () => {
    const { wrapper } = picker()

    expect(wrapper.get<HTMLInputElement>('input[value="system"]').element.checked).toBe(true)
  })

  it('applies and remembers the choice the user makes', async () => {
    const { wrapper, theme, root } = picker()

    await wrapper.get('input[value="dark"]').setValue(true)

    expect(theme.preference.value).toBe('dark')
    expect(root.getAttribute('data-theme')).toBe('tonesmith-dark')
    expect(wrapper.get<HTMLInputElement>('input[value="dark"]').element.checked).toBe(true)

    await wrapper.get('input[value="system"]').setValue(true)
    expect(root.hasAttribute('data-theme')).toBe(false)
  })

  it('can be reached and operated with the keyboard: the choices are native radio buttons', () => {
    const { wrapper } = picker()

    for (const radio of wrapper.findAll('input')) {
      expect(radio.attributes('type')).toBe('radio')
      expect(radio.attributes('tabindex')).toBeUndefined()
      expect(radio.attributes('disabled')).toBeUndefined()
    }
  })
})
