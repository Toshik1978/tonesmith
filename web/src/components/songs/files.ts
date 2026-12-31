// What the page checks of a file before it sends it, as a refusal of the server can come only after minutes, or get lost
// while the file is still going out. files.test.ts holds the endings and the limits to those of the server.

const tabs = ['.gp', '.gpx', '.gp5', '.gp4', '.gp3', '.gtp', '.ptb', '.tg']
const tracks = ['.mp3', '.wav', '.flac', '.ogg', '.opus', '.m4a', '.aac', '.wma', '.aif', '.aiff']
const videos = ['.mp4', '.m4v', '.mov', '.webm', '.mkv', '.avi', '.wmv', '.mpg']
const documents = ['.pdf', '.txt', '.doc', '.docx', '.png', '.jpg', '.jpeg', '.musicxml', '.mxl']

// fileEndings are the endings of the files that a song can have.
export const fileEndings = [...tabs, ...tracks, ...videos, ...documents]

// maxFileBytes is the largest file that can be added, maxFactsBytes the largest that is asked for title and artist.
export const maxFileBytes = 500_000_000
export const maxFactsBytes = 20_000_000

const endingOf = (name: string) => /\.[^.]*$/.exec(name)?.[0].toLowerCase() ?? ''

// wrongWith says why a file cannot be added, or nothing.
export function wrongWith(file: File): string {
  if (!fileEndings.includes(endingOf(file.name))) {
    return 'Only tabs, tracks, videos and documents can be added to a song, such as a .gp, .mp3, .mp4 or .pdf file. Choose another file.'
  }
  if (file.size === 0) {
    return 'The file is empty. Choose another one.'
  }

  return file.size > maxFileBytes ? 'The file is larger than 500 MB. Choose a smaller one.' : ''
}

// saysNames tells whether the server can read title and artist from a file.
export const saysNames = (file: File) =>
  ['.gp', '.mp3'].includes(endingOf(file.name)) && file.size <= maxFactsBytes

// titleOf is the title that the name of a file proposes: the name without its ending.
export const titleOf = (name: string) => name.slice(0, -endingOf(name).length || undefined) || name
