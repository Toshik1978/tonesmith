import { Inbox, LibraryBig, Music, SlidersHorizontal } from '@lucide/vue'
import type { Component } from 'vue'
import {
  createRouter,
  createWebHistory,
  type RouteLocationNormalized,
  type RouteLocationRaw,
  type RouterHistory,
  START_LOCATION,
} from 'vue-router'

import { isEntryKind } from './components/library/kinds'
import { keepReturnPath, keptReturnPath, returnPath } from './composables/returnPath'
import { appSession, type Session } from './composables/useSession'
import IdentityProviders from './pages/admin/IdentityProviders.vue'
import InstanceSettings from './pages/admin/InstanceSettings.vue'
import Libraries from './pages/admin/Libraries.vue'
import SecurityEvents from './pages/admin/SecurityEvents.vue'
import Users from './pages/admin/Users.vue'
import Entry from './pages/Entry.vue'
import Library from './pages/Library.vue'
import LinkComplete from './pages/LinkComplete.vue'
import NotFound from './pages/NotFound.vue'
import Account from './pages/settings/Account.vue'
import Identities from './pages/settings/Identities.vue'
import Security from './pages/settings/Security.vue'
import Sessions from './pages/settings/Sessions.vue'
import SettingsLayout from './pages/settings/SettingsLayout.vue'
import SignIn from './pages/SignIn.vue'

declare module 'vue-router' {
  interface RouteMeta {
    // public routes need no session.
    public?: boolean
    // admin routes are for administrators only.
    admin?: boolean
    // builtInLogin routes are about signing in with ToneSmith itself. They do not exist while a login in front of the
    // service replaces that.
    builtInLogin?: boolean
    // a child route of the Settings layout with a settingsSection label is listed in the Settings navigation.
    settingsSection?: string
    // a route with a section is a section of the app, listed in its navigation (composables/useSections.ts).
    section?: { label: string; icon: Component }
  }
}

// toSignIn sends a signed-out visitor to sign in, and back to the page they asked for, to, afterwards. The start page
// is where a sign-in leads anyway, so asking for it, with nothing after it, leaves no return address.
function toSignIn(to: RouteLocationNormalized): RouteLocationRaw {
  return to.redirectedFrom?.fullPath === '/'
    ? { name: 'sign-in' }
    : { name: 'sign-in', query: { redirect: to.fullPath } }
}

// takeReturnPath returns the address that the sign-in page kept, or null, and forgets it.
function takeReturnPath(): string | null {
  const kept = keptReturnPath()
  if (kept !== null) {
    keepReturnPath(undefined)
  }

  return kept
}

// createAppRouter returns the application's router. Every route needs a signed-in user unless it is public, and a route
// marked admin an administrator; the session says who is signed in.
export function createAppRouter(
  history: RouterHistory = createWebHistory(),
  session: Session = appSession,
) {
  const router = createRouter({
    history,
    // The last segment of a client route must not contain a dot: the service answers such a path with 404 when it is
    // loaded directly, not with the app. A value that may contain a dot goes into the query.
    routes: [
      // The start page is the Library until the songs are built. The router leads on before its guards run: they see the
      // Library, redirected from home.
      { path: '/', name: 'home', redirect: { name: 'library' } },
      // A section with more than one page: its first page is where the navigation leads.
      {
        path: '/library',
        meta: { section: { label: 'Library', icon: LibraryBig } },
        children: [
          {
            path: '',
            name: 'library',
            component: Library,
            props: ({ query: { q, kind } }) => ({
              q: typeof q === 'string' ? q.trim() : '',
              kind: isEntryKind(kind) ? kind : '',
            }),
          },
          { path: 'entries/:id', name: 'library-entry', component: Entry, props: true },
        ],
      },
      {
        path: '/sign-in',
        name: 'sign-in',
        component: SignIn,
        meta: { public: true, builtInLogin: true },
      },
      // Where a one-time link leads; its token is in the fragment, which no server sees.
      {
        path: '/link',
        name: 'link-complete',
        component: LinkComplete,
        meta: { public: true, builtInLogin: true },
      },
      // Settings is a layout with a navigation of its sections. It opens on the account of whoever is signed in, and its
      // administration on the users. The instance settings hold only the switch of password sign-in so far, so they
      // belong to the built-in login.
      {
        path: '/settings',
        component: SettingsLayout,
        children: [
          { path: '', redirect: { name: 'account' } },
          {
            path: 'account',
            name: 'account',
            component: Account,
            meta: { settingsSection: 'Account' },
          },
          {
            path: 'security',
            name: 'security',
            component: Security,
            meta: { builtInLogin: true, settingsSection: 'Security' },
          },
          {
            path: 'identities',
            name: 'identities',
            component: Identities,
            meta: { builtInLogin: true, settingsSection: 'Linked identities' },
          },
          {
            path: 'sessions',
            name: 'sessions',
            component: Sessions,
            meta: { builtInLogin: true, settingsSection: 'Sessions' },
          },
          { path: 'admin', redirect: { name: 'admin-users' } },
          {
            path: 'admin/users',
            name: 'admin-users',
            component: Users,
            meta: { admin: true, settingsSection: 'Users' },
          },
          {
            path: 'admin/providers',
            name: 'admin-providers',
            component: IdentityProviders,
            meta: { admin: true, builtInLogin: true, settingsSection: 'Identity providers' },
          },
          {
            path: 'admin/instance',
            name: 'admin-instance',
            component: InstanceSettings,
            meta: { admin: true, builtInLogin: true, settingsSection: 'Instance settings' },
          },
          {
            path: 'admin/libraries',
            name: 'admin-libraries',
            component: Libraries,
            meta: { admin: true, settingsSection: 'Libraries' },
          },
          {
            path: 'admin/security-events',
            name: 'admin-security-events',
            component: SecurityEvents,
            meta: { admin: true, settingsSection: 'Security events' },
          },
        ],
      },
      // The end-to-end tests of the shared components (web/e2e/components.spec.ts) run against the Vite development
      // server and open these pages, for what the end-to-end tests of the feature pages do not reach, and for the sample
      // of rules that no feature page follows yet. Nothing of it is in the built application.
      ...(import.meta.env.DEV
        ? [
            {
              path: '/__harness/dialog',
              name: 'dev-dialog-harness',
              component: () => import('./pages/dev/DialogHarness.vue'),
              meta: { public: true },
            },
            // A sample of a song's page, which tries the visual rules of later features.
            {
              path: '/__harness/song',
              name: 'dev-song-harness',
              component: () => import('./pages/dev/SampleSongPage.vue'),
              meta: { public: true },
            },
            // The navigation with four sections: the three that are not built yet are pages of the harness, and exist
            // only when the application was opened there, so that no other page lists them.
            ...(history.location.startsWith('/__harness/navigation')
              ? [
                  { path: '/__harness/navigation', redirect: '/__harness/navigation/songs' },
                  ...[
                    { slug: 'songs', label: 'Songs', icon: Music },
                    { slug: 'rigs', label: 'Rigs', icon: SlidersHorizontal },
                    { slug: 'to-sort', label: 'To sort', icon: Inbox },
                  ].map(({ slug, label, icon }) => ({
                    path: `/__harness/navigation/${slug}`,
                    name: `dev-navigation-${slug}`,
                    component: () => import('./pages/dev/NavigationHarness.vue'),
                    meta: { public: true, section: { label, icon } },
                  })),
                ]
              : []),
          ]
        : []),
      { path: '/:path(.*)*', name: 'not-found', component: NotFound },
    ],
  })

  router.beforeEach(async (to, from) => {
    await session.ensureLoaded()

    // The return address that the sign-in page kept is for the visitor who was sent there. Whatever page a signed-in
    // user opens first, it is used or forgotten here, so that it does not lead the next one who uses this tab.
    const kept = session.isSignedIn.value ? takeReturnPath() : null

    if (to.name === 'sign-in' && session.isSignedIn.value) {
      // The server sends a link of an identity that failed here, with the code of what went wrong; the user is told on
      // the page of their identities.
      const { error } = to.query
      if (typeof error === 'string') {
        return { name: 'identities', query: { error } }
      }

      // There is nothing to sign in to; the page that the address names is what was wanted.
      return returnPath(router, to.query.redirect)
    }

    if (to.meta.builtInLogin && session.isExternal.value) {
      return { name: 'home' }
    }

    if (to.meta.public) {
      return true
    }
    if (!session.isSignedIn.value) {
      return toSignIn(to)
    }

    // The service ends every sign-in through a provider on the start page, which loads the application anew. The
    // visitor goes on to the page they signed in for, if the sign-in page kept one.
    if (from === START_LOCATION && to.redirectedFrom?.name === 'home' && kept !== null) {
      const path = returnPath(router, kept)
      if (path !== '/') {
        return path
      }
    }

    // The server refuses the requests of such a page too; there is nothing on it to show.
    return to.meta.admin && !session.user.value?.is_admin ? { name: 'home' } : true
  })

  return router
}
