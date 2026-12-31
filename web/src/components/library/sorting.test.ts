import { describe, expect, it } from 'vitest'

import { choicesFor, nameOf, placeOf, songsMade, type FileKind, type Place } from './sorting'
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
    expect(choicesFor(place(null))).toEqual([
      'songs',
      'song',
      'book',
      'course',
      'entry',
      'single',
      'left_out',
    ])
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
    ['a book', null, ['book'], ['songs', 'song', 'course', 'entry', 'single', 'left_out']],
    ['a course', null, ['course'], ['songs', 'song', 'book', 'entry', 'single', 'left_out']],
    [
      'a book corrected to a course',
      null,
      ['course', 'book'],
      ['songs', 'song', 'entry', 'single', 'left_out'],
    ],
    ['another entry', null, [], ['songs', 'song', 'book', 'course', 'entry', 'single', 'left_out']],
    ['a track', 'track', ['track'], ['entry', 'left_out']],
    ['a book of one file', 'document', ['book'], ['entry', 'single', 'left_out']],
  ] as const)('does not offer again what the place of %s is', (_, kind, made, choices) => {
    expect(choicesFor(place(kind, [...made]))).toEqual(choices)
  })
})

describe('placeOf', () => {
  const files = { tab: 0, track: 0, video: 0, document: 1, ebook: 0, other: 0 }
  const item = { library_id: 'l', path: 'Old/A', shared: false, files }

  it.each([
    ['a folder of single entries by the layout', true, '', [], false],
    ['a folder that was decided about', true, 'Old', [], true],
    ['a file among single entries', false, 'Old', [], false],
    ['a book corrected to a document', false, '', ['book'], false],
  ] as const)('knows whether %s can become single', (_, is_folder, decided, made, can) => {
    const choices = choicesFor(
      placeOf({ ...item, is_folder, decided, made: [...made], counts_as: 'single' }),
    )

    expect(choices.includes('single')).toBe(can)
    expect(choices.includes('book')).toBe(made.length === 0)
  })
})

describe('songsMade', () => {
  const [many, more, most] = [1234, 1000, 1200].map((count) => count.toLocaleString())

  it.each([
    [81, 47, 0, 'This makes 81 songs by 47 artists.'],
    [1, 1, 0, 'This makes 1 song by 1 artist.'],
    [2, 1, 0, 'This makes 2 songs by 1 artist.'],
    [1234, 1000, 0, `This makes ${many} songs by ${more} artists.`],
    [3, 0, 3, 'This makes 3 songs without an artist.'],
    [1, 0, 1, 'This makes 1 song without an artist.'],
    [201, 1, 200, 'This makes 201 songs, 200 of them without an artist.'],
    [2, 1, 1, 'This makes 2 songs, 1 of them without an artist.'],
    [1234, 2, 1200, `This makes ${many} songs, ${most} of them without an artist.`],
    [0, 0, 0, 'Nothing in it can be a song.'],
  ])('says %i songs by %i artists, %i without one, in words', (songs, artists, without, said) => {
    expect(songsMade({ songs, artists, without_artist: without })).toBe(said)
  })
})

describe('nameOf', () => {
  it('is the last part of a path', () => {
    expect(nameOf('Old/CD 1')).toBe('CD 1')
    expect(nameOf('Old')).toBe('Old')
  })
})
