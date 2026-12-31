import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { Inbox, Library, LibraryBig, Music } from '@lucide/vue'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'

import { createAppRouter } from '../router'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import { useSections } from './useSections'
import { createSession, sessionKey, type Session } from './useSession'

enableAutoUnmount(afterEach)

// sessionOf returns a session that has asked who is signed in. server.me is what the server says, which the test may
// change.
async function sessionOf(me = () => meResponse()) {
  const server = { me }
  const { client } = stubApi({ 'GET /api/v1/me': () => server.me() })
  const session = createSession(client)
  await session.refresh()

  return { session, server }
}

async function sectionsOn(router: Router, path: string, session: Session) {
  await router.push(path)
  let sections!: ReturnType<typeof useSections>
  mount(
    defineComponent(() => {
      sections = useSections()

      return () => h('p')
    }),
    { global: { plugins: [router], provide: { [sessionKey as symbol]: session } } },
  )
  await flushPromises()

  return sections
}

const Page = defineComponent(() => () => h('p'))
const section = (label: string) => ({ section: { label, icon: Library } })

// fourSections is a router whose declared order is not the order of getRoutes(), which ranks a path by how specific it
// is.
function fourSections() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'songs', component: Page, meta: section('Songs') },
      {
        path: '/library',
        name: 'library',
        component: Page,
        meta: section('Library'),
        children: [{ path: ':id', name: 'library-item', component: Page }],
      },
      { path: '/about', name: 'about', component: Page },
      { path: '/:kind(rigs)', name: 'rigs', component: Page, meta: section('Rigs') },
      { path: '/to-sort', name: 'to-sort', component: Page, meta: section('To sort') },
    ],
  })
}

const currentOf = (sections: ReturnType<typeof useSections>) =>
  sections.value.filter(({ current }) => current).map(({ name }) => name)

describe('useSections', () => {
  it('lists the sections in the order the routes are declared', async () => {
    const router = fourSections()
    const { session } = await sessionOf()

    const sections = await sectionsOn(router, '/', session)

    // The order below would prove nothing if getRoutes() kept the declared one.
    const ranked = router.getRoutes().flatMap(({ meta }) => meta.section?.label ?? [])
    expect(ranked).not.toEqual(['Songs', 'Library', 'Rigs', 'To sort'])
    expect(sections.value.map(({ label }) => label)).toEqual([
      'Songs',
      'Library',
      'Rigs',
      'To sort',
    ])
    expect(sections.value[1]).toEqual({
      name: 'library',
      label: 'Library',
      icon: Library,
      current: false,
    })
  })

  it.each([
    ['/', ['songs']],
    ['/library', ['library']],
    ['/library/7', ['library']],
    ['/rigs', ['rigs']],
    ['/about', []],
  ])('marks on %s the section of the page or of a parent of it', async (path, current) => {
    const { session } = await sessionOf()

    const sections = await sectionsOn(fourSections(), path, session)

    expect(currentOf(sections)).toEqual(current)
  })

  it('follows the page that is opened', async () => {
    const router = fourSections()
    const { session } = await sessionOf()
    const sections = await sectionsOn(router, '/', session)

    await router.push('/to-sort')

    expect(currentOf(sections)).toEqual(['to-sort'])
  })

  it('lists none to a visitor', async () => {
    const { session } = await sessionOf(() => problem(401, 'unauthenticated'))

    const sections = await sectionsOn(fourSections(), '/', session)

    expect(sections.value).toEqual([])
  })

  it.each([
    ['ended', () => new Response('', { status: 401 })],
    ['is refused', () => problem(403, 'no_access')],
  ])('lists none while the access %s', async (_, answer) => {
    const external = () => meResponse({ external_auth: true })
    const { session, server } = await sessionOf(external)
    const sections = await sectionsOn(fourSections(), '/', session)

    server.me = answer
    await session.refresh()

    expect(sections.value).toEqual([])

    server.me = external
    await session.refresh()

    expect(sections.value).toHaveLength(4)
  })

  it('lists none after the account is deleted', async () => {
    const { session } = await sessionOf()
    const sections = await sectionsOn(fourSections(), '/', session)

    session.markDeleted()

    expect(sections.value).toEqual([])
  })
})

describe('the sections of the application', () => {
  it.each([
    ['/', 'home'],
    ['/?q=road', 'home'],
    ['/songs/7', 'home'],
    ['/library?q=setup', 'library'],
    ['/library/entries/7', 'library'],
    ['/library/to-sort', 'to-sort'],
    ['/library/folder?library=7&path=Tabs', 'to-sort'],
    ['/settings/account', undefined],
    ['/settings/admin/users', undefined],
    ['/no/such/page', undefined],
  ])('are Songs, the Library and To sort on %s, current: %s', async (path, current) => {
    const { session } = await sessionOf()

    const sections = await sectionsOn(
      createAppRouter(createMemoryHistory(), session),
      path,
      session,
    )

    expect(sections.value).toEqual([
      { name: 'home', label: 'Songs', icon: Music, current: current === 'home' },
      { name: 'library', label: 'Library', icon: LibraryBig, current: current === 'library' },
      { name: 'to-sort', label: 'To sort', icon: Inbox, current: current === 'to-sort' },
    ])
  })
})
