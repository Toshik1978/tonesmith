import { onBeforeUnmount } from 'vue'

import { useApi } from '../api/client'
import { fieldErrors } from '../api/problems'
import { persons } from '../components/library/kinds'
import { useOpenSong } from './openSong'
import { reasonOf, type PageAnswer } from './pageRequest'
import { useSongChange } from './useSongChange'
import { useToasts } from './useToasts'

// Made is the song that an entry has in the end, and how it came to it.
interface Made {
  song: string
  how: 'had' | 'found' | 'new'
}

// useMakeSong is "Make it a song", on a page whose place is what it shows: an entry, or the words of a search. It makes a
// song with the title of the entry, or finds the one of that name, attaches the entry and goes to the song. What the page
// shows can be old, so the entry is asked for first, and one that has a song by now leads to that. When attaching fails,
// the next press finds the song and goes on. reload is for an entry that is no more.
export function useMakeSong(place: () => string, reload: () => Promise<void>) {
  const api = useApi()
  const openSong = useOpenSong()
  const toasts = useToasts()
  const { busy, failure, change } = useSongChange(place, reload)

  let left = false
  onBeforeUnmount(() => {
    left = true
  })

  async function makeSong(entry: { id: string; title: string }, button: HTMLElement) {
    const from = place()
    const path = { id: entry.id }
    let isThere = false
    const notAdded = `The song is there, but ${entry.title} was not added to it.`

    async function request(): Promise<PageAnswer<Made>> {
      const now = await api.GET('/api/v1/library/entries/{id}', { params: { path } })
      if (!now.data) {
        return now
      }
      const { title, person, kind, songs } = now.data
      if (songs[0]) {
        return { data: { song: songs[0].id, how: 'had' }, response: now.response }
      }

      // The teacher of a video and the author of a document are no artists of a song.
      const artist = persons[kind] === 'Artist' ? person : ''
      const made = await api.POST('/api/v1/songs', { body: { title, artist } })
      if (!made.data) {
        return made
      }

      isThere = true
      const attached = await api.PUT('/api/v1/songs/{id}/entries/{entry_id}', {
        params: { path: { id: made.data.id, entry_id: entry.id } },
        body: {},
      })
      const how = made.response.status === 201 ? 'new' : 'found'

      return attached.data
        ? { data: { song: made.data.id, how }, response: attached.response }
        : attached
    }

    await change({
      at: entry.id,
      failed: () => (isThere ? notAdded : `Making a song of ${entry.title} failed.`),
      button: () => button,
      reason: (answer) =>
        isThere
          ? `${notAdded} ${reasonOf(answer)}`
          : (Object.values(fieldErrors(answer.error))[0] ?? reasonOf(answer)),
      request,
      async done({ song, how }) {
        const stays = left || from !== place()
        if (how === 'had') {
          if (stays) {
            return
          }
          toasts.info(`${entry.title} has a song already.`)
        } else {
          toasts.success(
            how === 'new'
              ? 'The song is added.'
              : `${entry.title} is added to the song that you have already.`,
            stays
              ? { link: { label: 'Go to the song', to: { name: 'song', params: { id: song } } } }
              : undefined,
          )
        }
        if (!stays) {
          await openSong(song)
        }
      },
    })
  }

  return { busy, failure, makeSong }
}
