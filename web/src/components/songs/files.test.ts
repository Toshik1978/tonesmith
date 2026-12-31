import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

import { fileEndings, maxFactsBytes, maxFileBytes, saysNames, titleOf, wrongWith } from './files'

// What the page checks of a file before it sends it (004/FR-023), as the server has it.

const source = (path: string) => readFileSync(resolve('../internal', path), 'utf8')
const file = (name: string, size = 1) => {
  const made = new File([], name)
  Object.defineProperty(made, 'size', { value: size })

  return made
}

describe('the rules of the server', () => {
  it('has the same endings', () => {
    const cases = source('library/layout/layout.go').matchAll(/case (.+):\n\t\treturn (\w+)\n/g)
    const kinds = ['Tab', 'Track', 'Video', 'Document']
    const endings = [...cases]
      .filter(([, , kind]) => kinds.includes(kind!))
      .flatMap(([, listed]) => [...listed!.matchAll(/"(\.\w+)"/g)].map(([, ending]) => ending))

    expect(endings.length).toBeGreaterThan(30)
    expect(fileEndings).toEqual(endings)
  })

  it('has the same limits', () => {
    const limit = (name: string) =>
      Number(
        new RegExp(`const ${name} = ([\\d_]+)`)
          .exec(source('httpapi/songs_files.go'))![1]!
          .replaceAll('_', ''),
      )

    expect(maxFileBytes).toBe(limit('MaxFileBytes'))
    expect(maxFactsBytes).toBe(limit('MaxFactsFileBytes'))
  })
})

describe('a file', () => {
  it.each(['lead.gp', 'Lead.GP5', 'slow.mp3', 'take.mov', 'sheet.pdf'])('can be %s', (name) => {
    expect(wrongWith(file(name, maxFileBytes))).toBe('')
  })

  it.each(['book.epub', 'songs.zip', 'gp', 'lead.gp.part'])('cannot be %s', (name) => {
    expect(wrongWith(file(name))).toContain('Only tabs, tracks, videos and documents')
  })

  it('is neither empty nor larger than the limit', () => {
    expect(wrongWith(file('lead.gp', 0))).toContain('empty')
    expect(wrongWith(file('take.mp4', maxFileBytes + 1))).toContain('500 MB')
  })

  it('is asked for its names when it can say them and is small enough', () => {
    expect(saysNames(file('Lead.GP', maxFactsBytes))).toBe(true)
    expect(saysNames(file('slow.mp3'))).toBe(true)
    expect(saysNames(file('slow.mp3', maxFactsBytes + 1))).toBe(false)
    expect(saysNames(file('lead.gp5'))).toBe(false)
  })

  it('proposes its name without the ending as the title', () => {
    expect(titleOf('Long Road.v2.gp')).toBe('Long Road.v2')
    expect(titleOf('.gp')).toBe('.gp')
  })
})
