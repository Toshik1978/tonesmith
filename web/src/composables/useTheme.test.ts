import { beforeEach, describe, expect, it, vi } from 'vitest'

import { memoryStorage } from '../testing/memoryStorage'
import { createTheme, themeStorageKey } from './useTheme'

describe('theme', () => {
  let root: HTMLElement

  beforeEach(() => {
    root = document.createElement('html')
  })

  it('follows the device when nothing is stored: the preference is system and no theme is forced', () => {
    const theme = createTheme(() => memoryStorage(), root)
    theme.restore()

    expect(theme.preference.value).toBe('system')
    expect(root.hasAttribute('data-theme')).toBe(false)
  })

  it.each([
    ['light', 'tonesmith-light'],
    ['dark', 'tonesmith-dark'],
  ] as const)('applies a stored %s choice to the page before anything is shown', (stored, name) => {
    const theme = createTheme(() => memoryStorage({ [themeStorageKey]: stored }), root)
    theme.restore()

    expect(theme.preference.value).toBe(stored)
    expect(root.getAttribute('data-theme')).toBe(name)
  })

  it('remembers a manual choice on this device and applies it at once', () => {
    const storage = memoryStorage()
    const theme = createTheme(() => storage, root)

    theme.choose('dark')

    expect(theme.preference.value).toBe('dark')
    expect(root.getAttribute('data-theme')).toBe('tonesmith-dark')
    expect(storage.getItem(themeStorageKey)).toBe('dark')

    const next = createTheme(() => storage, document.createElement('html'))
    next.restore()
    expect(next.preference.value).toBe('dark')
  })

  it('goes back to the device setting when the user chooses system, forgetting the override', () => {
    const storage = memoryStorage({ [themeStorageKey]: 'dark' })
    const theme = createTheme(() => storage, root)
    theme.restore()

    theme.choose('system')

    expect(theme.preference.value).toBe('system')
    expect(root.hasAttribute('data-theme')).toBe(false)
    expect(storage.getItem(themeStorageKey)).toBeNull()
  })

  it.each(['sepia', '', 'Dark', 'tonesmith-dark'])(
    'ignores the invalid stored value %j',
    (stored) => {
      const theme = createTheme(() => memoryStorage({ [themeStorageKey]: stored }), root)
      theme.restore()

      expect(theme.preference.value).toBe('system')
      expect(root.hasAttribute('data-theme')).toBe(false)
    },
  )

  it('rejects an invalid choice without changing anything', () => {
    const storage = memoryStorage()
    const theme = createTheme(() => storage, root)

    theme.choose('sepia' as never)

    expect(theme.preference.value).toBe('system')
    expect(storage).toHaveLength(0)
  })

  describe('when storage is unavailable', () => {
    const unavailable = () => {
      throw new DOMException('denied', 'SecurityError')
    }
    const throwing: Storage = {
      ...memoryStorage(),
      getItem: vi.fn(unavailable),
      setItem: vi.fn(unavailable),
      removeItem: vi.fn(unavailable),
    }

    it('still starts with the device setting when the storage cannot be reached at all', () => {
      const theme = createTheme(unavailable, root)

      expect(() => theme.restore()).not.toThrow()
      expect(theme.preference.value).toBe('system')
    })

    it('still starts with the device setting when reading throws', () => {
      const theme = createTheme(() => throwing, root)

      expect(() => theme.restore()).not.toThrow()
      expect(theme.preference.value).toBe('system')
    })

    it.each([
      ['unreachable', unavailable],
      ['throwing', () => throwing],
    ])('still applies a choice for this visit when the storage is %s', (_, storage) => {
      const theme = createTheme(storage, root)

      expect(() => theme.choose('light')).not.toThrow()
      expect(theme.preference.value).toBe('light')
      expect(root.getAttribute('data-theme')).toBe('tonesmith-light')
      expect(() => theme.choose('system')).not.toThrow()
      expect(root.hasAttribute('data-theme')).toBe(false)
    })
  })
})
