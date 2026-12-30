import { afterEach, describe, expect, it } from 'vitest'
import { nextTick } from 'vue'

import { pagedList } from './pagedList'

// all is what the server has; a page of it holds two.
function listOf(all: string[]) {
  const server = { all, fails: false, asked: [] as (string | undefined)[] }
  const list = pagedList(
    async (cursor) => {
      server.asked.push(cursor)
      const from = Number(cursor ?? 0)

      return server.fails
        ? null
        : {
            items: server.all.slice(from, from + 2),
            cursor: from + 2 < server.all.length ? String(from + 2) : '',
          }
    },
    { load: 'Not loaded.', more: 'No more loaded.' },
  )

  return { list, server }
}

const none = () => null

afterEach(() => {
  document.body.innerHTML = ''
})

describe('pagedList', () => {
  it('loads the first page, and adds the next ones on demand', async () => {
    const { list } = listOf(['a', 'b', 'c'])
    expect(list.items.value).toBeNull()

    await list.load()
    expect(list.items.value).toEqual(['a', 'b'])
    expect(list.cursor.value).toBe('2')

    await list.showMore(none, none, none)
    expect(list.items.value).toEqual(['a', 'b', 'c'])
    expect(list.cursor.value).toBe('')
  })

  it('loads again as many as it shows', async () => {
    const { list, server } = listOf(['a', 'b', 'c', 'd', 'e', 'f', 'g'])
    await list.load()
    await list.showMore(none, none, none)
    server.all = server.all.slice(1)

    await list.load()

    expect(list.items.value).toEqual(['b', 'c', 'd', 'e'])
    expect(list.cursor.value).toBe('4')
  })

  it('says what failed, and keeps what it has', async () => {
    const { list, server } = listOf(['a', 'b', 'c'])
    await list.load()
    server.fails = true

    await list.showMore(none, none, none)
    expect(list.moreError.value).toBe('No more loaded.')
    await list.load()
    expect(list.loadError.value).toBe('Not loaded.')
    expect(list.items.value).toEqual(['a', 'b'])

    server.fails = false
    await list.load()
    expect(list.loadError.value).toBe('')
    expect(list.moreError.value).toBe('')
  })

  it('drops further items that come after the list was loaded again', async () => {
    const { list } = listOf(['a', 'b', 'c'])
    await list.load()

    const more = list.showMore(none, none, none)
    const again = list.load()
    await Promise.all([more, again])

    expect(list.items.value).toEqual(['a', 'b'])
  })

  it('gives the focus to the first of the last items, as the button goes', async () => {
    const { list } = listOf(['a', 'b', 'c'])
    await list.load()
    document.body.innerHTML = '<ul><li></li><li></li><li tabindex="-1" id="new"></li></ul>'

    await list.showMore(none, () => document.querySelector('ul'), none)
    await nextTick()

    expect(document.activeElement?.id).toBe('new')
  })
})
