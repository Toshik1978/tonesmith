import { useRouter, type Router } from 'vue-router'

// ledTo is the song that an action leads to, until its page takes it.
const ledTo = new WeakMap<Router, string>()

// useOpenSong returns what an action does that ends on the page of a song, such as adding one: it goes there, and the
// title of the song takes the focus once it is loaded, as the control that had it is gone. A link needs none of this.
export function useOpenSong() {
  const router = useRouter()

  return async function openSong(id: string): Promise<void> {
    ledTo.set(router, id)
    // The router says so when it did not go there. No page takes the song then.
    if (await router.push({ name: 'song', params: { id } })) {
      ledTo.delete(router)
    }
  }
}

// useLedHere returns what the page of a song asks when it shows the song id: whether an action led there. It says so once.
export function useLedHere() {
  const router = useRouter()

  return function ledHere(id: string): boolean {
    const led = ledTo.get(router) === id
    ledTo.delete(router)

    return led
  }
}
