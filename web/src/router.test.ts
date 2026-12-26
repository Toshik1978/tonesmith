import { describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { createAppRouter } from './router'

describe('the routes of the application', () => {
  it.each([
    ['/', 'home'],
    ['/no/such/page', 'not-found'],
  ])('opens %s as %s', async (path, name) => {
    const router = createAppRouter(createMemoryHistory())

    await router.push(path)

    expect(router.currentRoute.value.name).toBe(name)
    expect(router.currentRoute.value.fullPath).toBe(path)
  })

  // The service answers a path whose last segment has a dot with 404, not with the app.
  it('has no fixed path whose last segment contains a dot', () => {
    const paths = createAppRouter(createMemoryHistory())
      .getRoutes()
      .map((route) => route.path)
      .filter((path) => !path.includes(':'))

    expect(paths).toContain('/')
    expect(paths.filter((path) => path.split('/').at(-1)!.includes('.'))).toEqual([])
  })
})
