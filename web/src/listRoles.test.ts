import { describe, expect, it } from 'vitest'

const files = import.meta.glob<string>('./**/*.vue', {
  query: '?raw',
  import: 'default',
  eager: true,
})

// lists returns the attributes of the lists of a component. A list in a <nav> is left out: Safari keeps it a list.
function lists(source: string): string[] {
  return [
    ...source.replace(/<nav\b.*?<\/nav>/gs, '').matchAll(/<[uo]l\b((?:"[^"]*"|[^>"])*)>/g),
  ].map(([, attributes]) => attributes!)
}

// Safari takes a list without bullets or numbers, which the styles remove, for no list, and role="list" makes it one
// again. On a list that shows them the role says nothing.
describe('the lists of the web app', () => {
  it('have the role where they have no bullets, and nowhere else', () => {
    const wrong = Object.entries(files).flatMap(([file, source]) =>
      lists(source)
        .filter(
          (attributes) =>
            attributes.includes('role="list"') === /\blist-(disc|decimal)\b/.test(attributes),
        )
        .map((attributes) => `${file}: <ul${attributes}>`),
    )

    expect(Object.keys(files)).not.toEqual([])
    expect(wrong).toEqual([])
  })
})
