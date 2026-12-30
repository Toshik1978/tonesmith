import { vi } from 'vitest'

// jsdom plays no media and measures nothing. installMediaStub gives media elements a play and a load that do nothing and
// records on which element each was called, and the page a ResizeObserver that never calls. It returns the two mocks, and
// restore, which takes all of it away again.
export function installMediaStub() {
  const prototype = HTMLMediaElement.prototype
  const play = vi.spyOn(prototype, 'play').mockResolvedValue()
  const load = vi.spyOn(prototype, 'load').mockReturnValue()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  )

  return {
    play,
    load,
    restore() {
      play.mockRestore()
      load.mockRestore()
      vi.unstubAllGlobals()
    },
  }
}
