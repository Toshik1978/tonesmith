import type { components } from '../../api/schema'
import type { EntryKind } from './kinds'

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
    id: string
    // made are the kinds that the entry has, corrected and read, when it was made of this folder or file; else empty.
    made: EntryKind[]
  }
}

// isAlone says that an entry of these kinds is one file by itself, and not a book or a course.
const isAlone = (made: EntryKind[]) => made.some((kind) => kind !== 'book' && kind !== 'course')

// choicesFor returns what a place can become, in the order in which it is offered. What the entry of the place is
// already is left out: another decision for it would make a new entry without the corrections, and its kind is corrected
// instead. A single file is no course, only what can be read is a book, and an e-book or another file is no entry by
// itself.
export function choicesFor({ file_kind: file, entry }: Place): Choice[] {
  const made = entry?.made ?? []
  const offered: [Choice, boolean][] = [
    ['book', !made.includes('book') && (file === null || file === 'document' || file === 'ebook')],
    ['course', !made.includes('course') && file === null],
    ['entry', true],
    ['single', !isAlone(made) && file !== 'ebook' && file !== 'other'],
    ['left_out', true],
  ]

  return offered.flatMap(([choice, fits]) => (fits ? [choice] : []))
}

// nameOf is the name of the folder or file at a path.
export const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1)
