import { inject, readonly, ref, type InjectionKey } from 'vue'

// ThemePreference is what the user chose for this device: follow the device setting, or force a theme.
export type ThemePreference = 'system' | 'light' | 'dark'

export const themePreferences: readonly ThemePreference[] = ['system', 'light', 'dark']

// themeStorageKey is where the override is kept in the browser's local storage, which is per device and browser.
export const themeStorageKey = 'tonesmith.theme'

// The themes are defined in style.css. With no data-theme attribute the CSS alone follows the device setting
// (tonesmith-light by default, tonesmith-dark when the device prefers dark).
const themeNames = { light: 'tonesmith-light', dark: 'tonesmith-dark' } as const

function isPreference(value: unknown): value is ThemePreference {
  return themePreferences.includes(value as ThemePreference)
}

// createTheme keeps the theme preference of this device. The storage comes from a function because merely reaching
// for localStorage can throw (blocked storage, some privacy modes); every storage failure is tolerated, and the
// preference then lasts for this visit only. The page is themed through the data-theme attribute of root, never
// through inline script, which the content security policy forbids.
export function createTheme(storage: () => Storage, root: HTMLElement) {
  const preference = ref<ThemePreference>('system')

  function apply(value: ThemePreference) {
    preference.value = value
    if (value === 'system') {
      delete root.dataset.theme
    } else {
      root.dataset.theme = themeNames[value]
    }
  }

  // restore takes over the stored override. It runs before the application mounts. public/theme.js has applied the
  // same value while the page loaded, so that nothing is painted in the other theme. A missing, unreadable or unknown
  // stored value means the device setting.
  function restore() {
    let stored: string | null = null
    try {
      stored = storage().getItem(themeStorageKey)
    } catch {
      // Storage is unavailable: follow the device.
    }

    apply(isPreference(stored) ? stored : 'system')
  }

  // choose applies a preference and remembers it on this device. Choosing system forgets the override.
  function choose(value: ThemePreference) {
    if (!isPreference(value)) {
      return
    }

    apply(value)
    try {
      if (value === 'system') {
        storage().removeItem(themeStorageKey)
      } else {
        storage().setItem(themeStorageKey, value)
      }
    } catch {
      // The choice still holds until the page is closed.
    }
  }

  return { preference: readonly(preference), restore, choose }
}

export type Theme = ReturnType<typeof createTheme>

// appTheme is the theme of the running application.
export const appTheme = createTheme(() => window.localStorage, document.documentElement)

export const themeKey: InjectionKey<Theme> = Symbol('theme')

// useTheme returns the theme provided to the application, or the application's own when none is provided.
export function useTheme(): Theme {
  return inject(themeKey, appTheme)
}
