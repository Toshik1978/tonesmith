import type { components } from '../../api/schema'
import { kindLabels, type EntryKind } from './kinds'

type Files = components['schemas']['LibraryFileCounts']
// Standing is a folder or file with what it counts as.
export type Standing = components['schemas']['LibraryFolderItem']
export type Choice = components['schemas']['LibraryPlacementChoice']
export type FileKind = NonNullable<components['schemas']['LibraryEntryPlace']['file_kind']>

// Place is a folder or a file that the user decides about.
export interface Place {
  library_id: string
  // path is relative to the folder of the library.
  path: string
  // file_kind is null for a folder.
  file_kind: FileKind | null
  // shared says that every user sees what is in the library.
  shared: boolean
  // entry is the one that it belongs to; none while it waits.
  entry?: {
    // id is not known on the page of a folder.
    id?: string
    // made are the kinds that the entry has, corrected and read, when it was made of this folder or file; else empty.
    made: EntryKind[]
  }
  // isSingle says that it is kept as single entries already: a file, or a folder by the layout.
  isSingle?: boolean
}

// isAlone says that an entry of these kinds is one file by itself, and not a book or a course.
const isAlone = (made: EntryKind[]) => made.some((kind) => kind !== 'book' && kind !== 'course')

// canBeSingle says that a file of this kind is an entry by itself.
const canBeSingle = (file: FileKind | null) => file !== 'ebook' && file !== 'other'

// choicesFor returns what a place can become, in the order in which it is offered. What the entry of the place is
// already is left out: another decision for it would make a new entry without the corrections, and its kind is corrected
// instead. Songs come only of a folder. A single file is no course, only what can be read is a book, and an e-book or
// another file is no entry by itself.
export function choicesFor({ file_kind: file, entry, isSingle }: Place): Choice[] {
  const made = entry?.made ?? []
  const offered: [Choice, boolean][] = [
    ['songs', file === null],
    ['song', file === null],
    ['book', !made.includes('book') && (file === null || file === 'document' || file === 'ebook')],
    ['course', !made.includes('course') && file === null],
    ['entry', true],
    ['single', !isSingle && !isAlone(made) && canBeSingle(file)],
    ['left_out', true],
  ]

  return offered.flatMap(([choice, fits]) => (fits ? [choice] : []))
}

const number = new Intl.NumberFormat()

const words = {
  tab: ['tab', 'tabs'],
  track: ['track', 'tracks'],
  video: ['video', 'videos'],
  document: ['document', 'documents'],
  ebook: ['e-book', 'e-books'],
  other: ['other file', 'other files'],
} as const
const kinds = Object.keys(words) as FileKind[]

// countOf is how many files there are.
export const countOf = (files: Files) => kinds.reduce((sum, kind) => sum + files[kind], 0)

// contentsOf says how many files of each kind there are.
export const contentsOf = (files: Files) =>
  kinds
    .filter((kind) => files[kind] > 0)
    .map((kind) => `${number.format(files[kind])} ${words[kind][files[kind] === 1 ? 0 : 1]}`)
    .join(', ')

// kindOf is the kind of a single file, from the numbers of an item of a list; null for a folder.
const kindOf = ({ is_folder, files }: { is_folder: boolean; files: Files }) =>
  is_folder ? null : kinds.find((kind) => files[kind] > 0)!

// placeOf returns the place that an item of a list is. One that waits has nothing about what it is already.
export function placeOf(
  item: {
    library_id: string
    path: string
    shared: boolean
    is_folder: boolean
    files: Files
  } & Partial<Pick<Standing, 'counts_as' | 'decided' | 'made'>>,
): Place {
  const { library_id, path, shared, is_folder, made = [] } = item

  return {
    library_id,
    path,
    shared,
    file_kind: kindOf(item),
    entry: { made },
    isSingle: item.counts_as === 'single' && !(is_folder && item.decided),
  }
}

// folderAddress is the page of a folder.
export const folderAddress = (library: string, path: string) => ({
  name: 'library-folder',
  query: { library, path },
})

const standings: Record<components['schemas']['LibraryStanding'], string> = {
  waiting: 'Waits to be sorted',
  book: kindLabels.book.name,
  course: kindLabels.course.name,
  entry: 'Belongs to a book or course',
  single: 'Single entries',
  songs: 'Songs by artist',
  song: 'One song',
  left_out: 'Left out',
}

// standingOf says what a folder or file counts as now. Of single entries an e-book and another file are none by
// themselves.
export function standingOf(item: Standing) {
  if (item.counts_as === 'single' && !item.is_folder) {
    return canBeSingle(kindOf(item)) ? 'Single entry' : 'Found by its name only'
  }

  return item.counts_as ? standings[item.counts_as] : ''
}

// songsMade says how many songs come of a folder. Songs without an artist beside others are a sign that the folder is
// arranged in another way, so they are said in place of the artists.
export function songsMade(
  made: Pick<components['schemas']['LibrarySongPreview'], 'songs' | 'artists' | 'without_artist'>,
) {
  const { songs, artists, without_artist: without } = made
  if (songs === 0) {
    return 'Nothing in it can be a song.'
  }
  const what = `This makes ${number.format(songs)} ${songs === 1 ? 'song' : 'songs'}`
  if (without === songs) {
    return `${what} without an artist.`
  }
  if (without > 0) {
    return `${what}, ${number.format(without)} of them without an artist.`
  }

  return `${what} by ${number.format(artists)} ${artists === 1 ? 'artist' : 'artists'}.`
}

// nameOf is the name of the folder or file at a path.
export const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1)
