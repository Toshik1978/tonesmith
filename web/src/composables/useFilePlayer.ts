import { inject, type InjectionKey, provide, type ShallowRef, shallowRef } from 'vue'

import type { components } from '../api/schema'
import { focusAfterAction } from './focusAfterAction'

// OpenableFile is what the app needs to know about a file to play, open or download it.
export type OpenableFile = NonNullable<components['schemas']['LibrarySingleFile']>

interface FilePlayer {
  // playing is the file in the player, if there is one. It is a new object with every press, also on the same file.
  playing: Readonly<ShallowRef<OpenableFile | null>>
  play: (file: OpenableFile) => void
  close: () => Promise<void>
}

const key: InjectionKey<FilePlayer> = Symbol('file player')

// contentPath is where the server has the content of a file, or with download the same as an attachment.
export const contentPath = (file: OpenableFile, { download = false } = {}) =>
  `/api/v1/library/files/${file.id}/content${download ? '?download=true' : ''}`

// controlOf finds the control that plays a file, by the id that FileControls gives it.
export const controlId = (file: OpenableFile) => `play-${file.id}`
export const controlOf = (file: OpenableFile) => document.getElementById(controlId(file))

// playerTitleId is the id of the name in the player, where the focus goes when it is led there.
export const playerTitleId = 'player-title'

// provideFilePlayer makes a page the owner of the one player for the files in it: the page shows a MediaPlayer while
// something is in it, and the rows of the files find it with useFilePlayer. Leaving the page ends it. The focus of a
// player that is closed goes to the file that was played, or to its folder when that is shut, or else to the heading.
export function provideFilePlayer(heading: () => HTMLElement | null): FilePlayer {
  const playing = shallowRef<OpenableFile | null>(null)

  const player: FilePlayer = {
    playing,
    play(file) {
      playing.value = { ...file }
    },
    async close() {
      const file = playing.value
      if (!file) {
        return
      }

      playing.value = null
      const control = () => controlOf(file)
      await focusAfterAction(
        control,
        () => control()?.closest('details')?.querySelector('summary'),
        heading,
      )
    },
  }
  provide(key, player)

  return player
}

export const useFilePlayer = () => inject(key)!
