import { useApi } from '../api/client'
import { usePageLoad } from './usePageLoad'
import { useSessionEnded } from './useSessionEnded'

// useSearchSites loads the search sites of the user for a page that offers them, which works without them, too. After
// another try that worked the focus goes to heading.
export function useSearchSites(heading: () => HTMLElement | null) {
  const api = useApi()
  const sessionEnded = useSessionEnded()

  return usePageLoad(
    async () => {
      const { data, response } = await api.GET('/api/v1/me/search-sites')
      if (response.status === 401) {
        await sessionEnded()
      }

      return { data: data?.sites }
    },
    'Your search sites could not be loaded.',
    heading,
  )
}
