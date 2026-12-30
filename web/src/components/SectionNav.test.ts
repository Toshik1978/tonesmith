import { readFileSync } from 'node:fs'

import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { Library, Music } from '@lucide/vue'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, type RouteRecordRaw } from 'vue-router'

import { createSession, sessionKey } from '../composables/useSession'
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
async function sectionNav(routes: RouteRecordRaw[], path = '/', me = () => meResponse()) {
  const { client } = stubApi({ 'GET /api/v1/me': me })
  const session = createSession(client)
  await session.refresh()
  const router = createRouter({ history: createMemoryHistory(), routes })
  await router.push(path)
  const wrapper = mount(SectionNav, {
    global: { plugins: [router], provide: { [sessionKey as symbol]: session } },
  })
  await flushPromises()

  return { wrapper, router }
}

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

    const mark = ['font-semibold', 'underline', 'decoration-2', 'underline-offset-4']
    const colours = ['bg-accent', 'text-accent-foreground']
    const current = wrapper.get('a[aria-current="page"]')
    expect(current.classes()).toEqual(expect.arrayContaining([...mark, ...colours]))
    for (const link of wrapper.findAll('a:not([aria-current])')) {
      for (const name of [...mark, ...colours]) {
        expect(link.classes()).not.toContain(name)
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

  it('has no bar at the bottom for one section, which a wide window still shows', async () => {
    const { wrapper } = await sectionNav([songs])

    const nav = wrapper.get('nav')
    expect(nav.attributes('data-bottom-bar')).toBeUndefined()
    expect(nav.classes()).toContain('max-md:hidden')
    expect(nav.classes()).not.toContain('hidden')
    expect(currentLinks(wrapper)).toEqual(['Songs'])
  })
})
