import type { components } from '../../api/schema'

// nameOfEntry is what the page of a song calls an entry: by its file, as several files of a song have one title.
export const nameOfEntry = ({
  file_name,
  title,
}: Pick<components['schemas']['SongEntry'], 'file_name' | 'title'>) => file_name || title
