import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { useSession } from './useSession'

// useSections returns the sections of the app, for its navigation: the routes that carry a section in their meta
// (router.ts), in the order the router declares them, which getRoutes() does not keep. A section leads to its own route
// or, when that has no page itself, to its first child. The current one is the route of the open page or a parent of
// it. A visitor has none, and neither has a user whose access ended.
export function useSections() {
  const route = useRoute()
  const router = useRouter()
  const session = useSession()

  return computed(() => {
    if (!session.isSignedIn.value || session.access.value !== 'open') {
      return []
    }

    return router.options.routes.flatMap(({ name, meta, children }) =>
      meta?.section
        ? [
            {
              name: (name ?? children?.[0]?.name)!,
              ...meta.section,
              current: route.matched.some((record) => record.meta.section === meta.section),
            },
          ]
        : [],
    )
  })
}
