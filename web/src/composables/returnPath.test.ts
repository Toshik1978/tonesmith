import { describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

import { returnPath } from './returnPath'

const Page = defineComponent({ render: () => h('p', 'page') })

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/', name: 'home', component: Page },
    { path: '/notes', component: Page },
    { path: '/:path(.*)*', name: 'not-found', component: Page },
  ],
})

const origin = window.location.origin
const host = window.location.host

describe('the return address after signing in', () => {
  it.each(['/notes', '/notes?sort=name#top', '/'])(
    'keeps %s, a page of the application',
    (path) => {
      expect(returnPath(router, path)).toBe(path)
    },
  )

  it.each([
    ['nothing', undefined],
    ['an empty value', ''],
    ['a repeated parameter', ['/notes', '/notes']],
    ['a path without a slash', 'notes'],
    ['another site', 'https://evil.example.com/notes'],
    ['an absolute address of this site', `${origin}/notes`],
    ['a script', 'javascript:alert(1)'],
    ['a protocol-relative address', '//evil.example.com/notes'],
    ['a protocol-relative address of this site', `//${host}/notes`],
    ['a backslash read as a slash', '/\\evil.example.com/notes'],
    ['backslashes', '\\\\evil.example.com'],
    ['a backslash to this site', `/\\${host}/notes`],
    ['a tab between two slashes', '/\t/evil.example.com'],
    ['a tab before this site', `/\t/${host}/notes`],
    ['a newline between two slashes', '/\n/evil.example.com'],
    ['dot segments that leave two slashes', '/.//evil.example.com'],
    ['encoded dot segments that leave two slashes', '/%2e//evil.example.com'],
    ['encoded slashes', '/%2F%2Fevil.example.com'],
    ['a wholly encoded address', '%2F%2Fevil.example.com'],
    ['an encoded backslash', '/%5Cevil.example.com'],
    ['an address of the service', '/api/v1/me'],
    ['no page of the application', '/no/such/page'],
  ])('goes to the start page instead of %s', (_, wanted) => {
    expect(returnPath(router, wanted)).toBe('/')
  })
})
