import { onMounted, ref, shallowRef } from 'vue'

import { latestLoad } from './latestLoad'
import { useRetryLoad } from './useRetryLoad'

// usePageLoad loads what a page shows and does not edit, such as a list, when the page opens, and again with retry, which
// LoadFailure.vue asks for.
//
// request asks the server with the typed API client, and failed is the sentence for a load that did not work. data is null
// until something was loaded, which is not the same as an empty list. When another try worked, the focus goes to the
// heading of the page, as the button that asked is gone (useRetryLoad). A load that a newer one overtook changes nothing
// (latestLoad). load asks again after a change, and leaves the focus to whoever made it.
export function usePageLoad<T>(
  request: () => Promise<{ data?: T }>,
  failed: string,
  heading: () => HTMLElement | null,
) {
  const data = shallowRef<T | null>(null)
  const loadError = ref('')

  const load = latestLoad(async () => {
    try {
      const { data: loaded } = await request()
      if (loaded !== undefined) {
        return () => {
          data.value = loaded
          loadError.value = ''
        }
      }
    } catch {
      // reported below, as for any other failure
    }

    return () => {
      loadError.value = failed
    }
  })

  onMounted(load)

  return { data, loadError, load, ...useRetryLoad(load, heading) }
}
