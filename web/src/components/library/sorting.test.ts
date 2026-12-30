import { describe, expect, it } from 'vitest'

import { choicesFor, nameOf, type FileKind, type Place } from './sorting'
import type { EntryKind } from './kinds'

// The choices about a folder or a file (003/FR-016): those that would change nothing or make nothing are left out.

const place = (file_kind: FileKind | null, made?: EntryKind[]): Place => ({
  library_id: 'l',
  path: 'Old/Discs',
  file_kind,
  shared: false,
  ...(made ? { entry: { id: 'e', made } } : {}),
})

describe('choicesFor', () => {
  it('has all of them for a folder that waits', () => {
    expect(choicesFor(place(null))).toEqual(['book', 'course', 'entry', 'single', 'left_out'])
  })

  it.each([
    ['document', ['book', 'entry', 'single', 'left_out']],
    ['ebook', ['book', 'entry', 'left_out']],
    ['video', ['entry', 'single', 'left_out']],
    ['tab', ['entry', 'single', 'left_out']],
    ['other', ['entry', 'left_out']],
  ] as const)('has for a single file of the kind %s only what it can be', (kind, choices) => {
    expect(choicesFor(place(kind))).toEqual(choices)
  })

  it.each([
    ['a book', null, ['book'], ['course', 'entry', 'single', 'left_out']],
    ['a course', null, ['course'], ['book', 'entry', 'single', 'left_out']],
    ['a book corrected to a course', null, ['course', 'book'], ['entry', 'single', 'left_out']],
    ['another entry', null, [], ['book', 'course', 'entry', 'single', 'left_out']],
    ['a track', 'track', ['track'], ['entry', 'left_out']],
    ['a book of one file', 'document', ['book'], ['entry', 'single', 'left_out']],
  ] as const)('does not offer again what the place of %s is', (_, kind, made, choices) => {
    expect(choicesFor(place(kind, [...made]))).toEqual(choices)
  })
})

describe('nameOf', () => {
  it('is the last part of a path', () => {
    expect(nameOf('Old/CD 1')).toBe('CD 1')
    expect(nameOf('Old')).toBe('Old')
  })
})
