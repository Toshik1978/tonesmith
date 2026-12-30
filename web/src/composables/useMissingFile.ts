import { useApi } from '../api/client'
import { ask } from './pageRequest'
import type { OpenableFile } from './useFilePlayer'
import { useToasts } from './useToasts'

// useMissingFile returns the listeners for a link to the content of a file. The browser follows the link by itself and
// tells the page nothing about it, so with each press that opens or saves the file the page asks the server as well, and
// says it when the file is not there. The link does not wait for the answer, and no other failure is told.
export function useMissingFile() {
  const api = useApi()
  const toasts = useToasts()

  async function tellIfMissing(file: OpenableFile) {
    const { error } = await ask(async () => {
      const answer = await api.GET('/api/v1/library/files/{id}/content', {
        params: { path: { id: file.id } },
        // One byte, which is neither read nor kept. The cache would also have this request and the link wait for each
        // other.
        headers: { Range: 'bytes=0-0' },
        cache: 'no-store',
        parseAs: 'stream',
      })

      // A range that cannot be satisfied is answered with a text, which is no problem document.
      return typeof answer.error === 'object' ? { error: answer.error } : {}
    })
    if (error?.code === 'file_missing') {
      toasts.error(
        `${file.name} is missing: it is gone from its folder, or the folder is out of reach. Check the folder, or try again later.`,
      )
    }
  }

  return (file: OpenableFile) => ({
    onClick: () => void tellIfMissing(file),
    // The middle button opens a tab; the secondary one opens only a menu.
    onAuxclick: (event: MouseEvent) => {
      if (event.button === 1) {
        void tellIfMissing(file)
      }
    },
  })
}
