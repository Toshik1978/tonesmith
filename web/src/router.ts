import { createRouter, createWebHistory, type RouterHistory } from 'vue-router'

import NotFound from './pages/NotFound.vue'
import StartPage from './pages/StartPage.vue'

// createAppRouter returns the application's router.
export function createAppRouter(history: RouterHistory = createWebHistory()) {
  return createRouter({
    history,
    // The last segment of a client route must not contain a dot: the service answers such a path with 404 when it is
    // loaded directly, not with the app. A value that may contain a dot goes into the query.
    routes: [
      { path: '/', name: 'home', component: StartPage },
      // The end-to-end tests of the shared components (web/e2e/components.spec.ts) run against the Vite development
      // server and open this page, for what the end-to-end tests of the feature pages do not reach. Nothing of it is in
      // the built application.
      ...(import.meta.env.DEV
        ? [
            {
              path: '/__harness/dialog',
              name: 'dev-dialog-harness',
              component: () => import('./pages/dev/DialogHarness.vue'),
            },
          ]
        : []),
      { path: '/:path(.*)*', name: 'not-found', component: NotFound },
    ],
  })
}
