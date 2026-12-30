import type { components } from '../../api/schema'

export type EntryKind = components['schemas']['LibraryEntryKind']
type ResultKind = components['schemas']['LibraryResult']['kind']

// kindLabels has the name of each kind of a result and the classes of its label. A course and a video are lessons, and
// what has no colour of its own has that of a note (docs/DESIGN.md, "Kinds of material"). The classes are written out
// whole, as Tailwind finds only whole names in the source.
export const kindLabels: Record<ResultKind, { name: string; fill: string }> = {
  book: { name: 'Book', fill: 'bg-kind-book text-kind-book-foreground' },
  course: { name: 'Course', fill: 'bg-kind-lesson text-kind-lesson-foreground' },
  tab: { name: 'Tab', fill: 'bg-kind-tab text-kind-tab-foreground' },
  track: { name: 'Track', fill: 'bg-kind-track text-kind-track-foreground' },
  video: { name: 'Video', fill: 'bg-kind-lesson text-kind-lesson-foreground' },
  document: { name: 'Document', fill: 'bg-kind-note text-kind-note-foreground' },
  other: { name: 'File', fill: 'bg-kind-note text-kind-note-foreground' },
}

// persons says who the person of an entry is, by its kind.
export const persons: Record<EntryKind, string> = {
  book: 'Author',
  course: 'Teacher',
  tab: 'Artist',
  track: 'Artist',
  video: 'Teacher',
  document: 'Author',
}

// notesOf says what is only guessed and what is shared, of an entry or a result; empty when neither.
export const notesOf = ({ guessed, shared }: { guessed: boolean; shared: boolean }) =>
  [guessed && 'Guessed from the name', shared && 'Shared with everyone'].filter(Boolean).join(' · ')

// entryKinds are the kinds to choose from, in the order in which they are offered.
export const entryKinds: EntryKind[] = ['book', 'course', 'tab', 'track', 'video', 'document']

export const isEntryKind = (value: unknown): value is EntryKind =>
  entryKinds.includes(value as EntryKind)

// pluralOf is the name of a kind for several of it, as in "Books".
export const pluralOf = (kind: EntryKind) => `${kindLabels[kind].name}s`
