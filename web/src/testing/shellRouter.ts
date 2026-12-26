import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const Page = defineComponent({ render: () => h('p', 'page') })

// shellRouter returns a router with a placeholder page for the paths that the tests of the application shell open, so
// that shell components can be tested without the application's pages.
export function shellRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: ['/', '/other'].map((path) => ({ path, component: Page })),
  })
}
