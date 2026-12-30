import { readFileSync } from 'node:fs'

import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { Library, Music } from '@lucide/vue'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, type RouteRecordRaw } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createUnsorted, unsortedKey } from '../composables/useUnsorted'
import { meResponse, problem, stubApi } from '../testing/apiStub'
import { classesOf, expectNewLook } from '../testing/newLook'
import SectionNav from './SectionNav.vue'

enableAutoUnmount(afterEach)

const Page = defineComponent(() => () => h('p'))

const songs: RouteRecordRaw = {
  path: '/',
  name: 'songs',
  component: Page,
  meta: { section: { label: 'Songs', icon: Music } },
}
const other = (name: string, label: string): RouteRecordRaw => ({
  path: `/${name}`,
  name,
  component: Page,
  meta: { section: { label, icon: Library } },
})
const four: RouteRecordRaw[] = [
  songs,
  { ...other('library', 'Library'), children: [{ path: ':id', component: Page }] },
  other('rigs', 'Rigs'),
  other('to-sort', 'To sort'),
]

// sectionNav mounts the navigation on the page at path, for a signed-in user unless me says otherwise.
// unsorted answers how much waits to be sorted.
async function sectionNav(
  routes: RouteRecordRaw[],
  path = '/',
  me = () => meResponse(),
  unsorted = () => waiting(0),
) {
  const { client, fetch } = stubApi({
    'GET /api/v1/me': me,
    'GET /api/v1/library/unsorted': unsorted,
  })
  const session = createSession(client)
  await session.refresh()
  const router = createRouter({ history: createMemoryHistory(), routes })
  await router.push(path)
  const wrapper = mount(SectionNav, {
    global: {
      plugins: [router],
      provide: {
        [sessionKey as symbol]: session,
        [apiKey as symbol]: client,
        [unsortedKey as symbol]: createUnsorted(),
      },
    },
  })
  await flushPromises()
  const asked = () =>
    fetch.mock.calls.filter(([request]) => request.url.includes('/unsorted')).length

  return { wrapper, router, session, asked }
}

const waiting = (total: number) =>
  Response.json({ items: [], next_cursor: null, total, libraries: 1 })

const currentLinks = (wrapper: Awaited<ReturnType<typeof sectionNav>>['wrapper']) =>
  wrapper.findAll('a[aria-current="page"]').map((link) => link.text())

describe('navigation of the sections', () => {
  it('is not there without sections', async () => {
    const { wrapper } = await sectionNav(four, '/', () => problem(401, 'unauthenticated'))

    expect(wrapper.find('nav').exists()).toBe(false)
  })

  it('lists each section as a link with its icon and its name, in one navigation', async () => {
    const { wrapper } = await sectionNav(four)

    expect(wrapper.findAll('nav')).toHaveLength(1)
    expect(wrapper.get('nav').attributes('aria-label')).toBe('Main')
    const links = wrapper.findAll('nav > ul > li > a')
    expect(links.map((link) => link.text())).toEqual(['Songs', 'Library', 'Rigs', 'To sort'])
    expect(links.map((link) => link.attributes('href'))).toEqual([
      '/',
      '/library',
      '/rigs',
      '/to-sort',
    ])
    for (const link of links) {
      expect(link.get('svg').attributes('aria-hidden')).toBe('true')
    }
  })

  it.each([
    ['/', 'Songs'],
    ['/to-sort', 'To sort'],
    // A page below a section, where the link of the section is not the exact one.
    ['/library/7', 'Library'],
  ])('marks on %s the link of %s as the current page', async (path, label) => {
    const { wrapper } = await sectionNav(four, path)

    expect(currentLinks(wrapper)).toEqual([label])
  })

  it('moves the mark to the section that is opened', async () => {
    const { wrapper, router } = await sectionNav(four)

    await router.push('/rigs')
    await flushPromises()

    expect(currentLinks(wrapper)).toEqual(['Rigs'])
  })

  it('marks the current section by weight and underline too, not by colour alone', async () => {
    const { wrapper } = await sectionNav(four, '/library')

    const mark = ['font-semibold', 'bg-accent', 'text-accent-foreground']
    const line = ['underline', 'decoration-2', 'underline-offset-4']
    const current = wrapper.get('a[aria-current="page"]')
    expect(current.classes()).toEqual(expect.arrayContaining(mark))
    expect(current.get('[data-label]').classes()).toEqual(expect.arrayContaining(line))
    for (const link of wrapper.findAll('a:not([aria-current])')) {
      const classes = [...link.classes(), ...link.get('[data-label]').classes()]
      for (const name of [...mark, ...line]) {
        expect(classes).not.toContain(name)
      }
    }
  })

  it('has links of at least 44 px that show the focus, inside their place at the bottom', async () => {
    const { wrapper } = await sectionNav(four)

    for (const link of wrapper.findAll('a')) {
      expect(link.classes()).toEqual(
        expect.arrayContaining([
          'min-h-11',
          // In px: in rem it would grow with the text and push sections out of a narrow window.
          'min-w-[44px]',
          'focus-visible:outline-2',
          'focus-visible:outline-ring',
          'max-md:focus-visible:-outline-offset-2',
          'md:focus-visible:outline-offset-2',
        ]),
      )
    }
    expectNewLook(wrapper)
  })

  it('leaves the whole of a narrow window to the names', async () => {
    const { wrapper } = await sectionNav(four)

    // Between the columns and at their sides; the icon keeps its gap to the name.
    expect(
      wrapper
        .get('ul')
        .classes()
        .filter((name) => /^(max-md:)?gap-/.test(name)),
    ).toEqual([])
    for (const element of [wrapper.get('ul'), ...wrapper.findAll('a')]) {
      expect(element.classes().filter((name) => /^(max-md:)?px?-/.test(name))).toEqual([])
    }
  })

  // jsdom applies no styles, so these read them.
  it('is low in px, and the focus outline is scrolled clear of the bar and the player', () => {
    const styles = readFileSync('src/style.css', 'utf8')

    expect(styles).toContain(
      '@custom-variant short (@media (height < 480px) and (width >= 480px));',
    )
    expect(styles).toContain('scroll-padding-bottom: calc(var(--bottom-space) + 0.5rem);')
  })

  it('stands at the bottom of a narrow window, and says so to the styles', async () => {
    const { wrapper } = await sectionNav(four)

    const nav = wrapper.get('nav')
    expect(nav.attributes('data-bottom-bar')).toBeDefined()
    expect(classesOf(nav).split(' ')).toEqual(
      expect.arrayContaining(['max-md:fixed', 'max-md:bottom-0', 'max-md:inset-x-0']),
    )
    expect(nav.classes()).not.toContain('max-md:hidden')
  })
})

// The number of what waits stands beside the name of the section (003/FR-015).
describe('the number at To sort', () => {
  const toSort = (wrapper: Awaited<ReturnType<typeof sectionNav>>['wrapper']) =>
    wrapper.get('a[href="/to-sort"]')
  const signedIn = () => meResponse()

  it('is seen as a badge and heard as words', async () => {
    const { wrapper } = await sectionNav(four, '/', signedIn, () => waiting(1234))

    const badge = toSort(wrapper).get('[data-count]')
    expect(badge.text()).toBe('1,234')
    expect(badge.classes()).toContain('bg-accent')
    expect(toSort(wrapper).get('.sr-only').text()).toBe('To sort, 1,234 waiting')
    expect(toSort(wrapper).get('[data-label]').attributes('aria-hidden')).toBe('true')
    expectNewLook(wrapper)
  })

  it('is not on accent where the link is', async () => {
    const { wrapper } = await sectionNav(four, '/to-sort', signedIn, () => waiting(3))

    const badge = toSort(wrapper).get('[data-count]')
    expect(badge.classes()).toContain('bg-background')
    // The line of the current section is under its name, not under the number.
    expect(toSort(wrapper).get('[data-label]').classes()).toContain('underline')
    expect(toSort(wrapper).classes()).not.toContain('underline')
    expect(badge.classes()).not.toContain('bg-accent')
  })

  it.each([
    ['nothing waits', () => waiting(0)],
    ['the server fails', () => problem(500, 'internal_error')],
  ])('is not there when %s', async (_, answer) => {
    const { wrapper } = await sectionNav(four, '/', signedIn, answer)

    expect(toSort(wrapper).text()).toBe('To sort')
    expect(toSort(wrapper).find('[aria-hidden]:not(svg)').exists()).toBe(false)
  })

  it('is asked for once for each user, and not on every page', async () => {
    let id = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10'
    let total = 3
    const { wrapper, router, session, asked } = await sectionNav(
      four,
      '/',
      () => meResponse({ id }),
      () => waiting(total),
    )
    await router.push('/library')
    await flushPromises()
    expect(asked()).toBe(1)

    id = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a11'
    total = 0
    await session.refresh()
    await flushPromises()

    expect(asked()).toBe(2)
    expect(toSort(wrapper).text()).toBe('To sort')
  })
})
