// A browser may read the file only after the click has returned, so its address is kept for this long.
const releaseAfterMs = 60_000

// fileNameOf reads the name that the server gives a file, quoted or not, from its Content-Disposition header.
function fileNameOf(response: Response): string | undefined {
  const header = response.headers.get('content-disposition') ?? ''

  return /filename="?([^";]+)"?/i.exec(header)?.[1]
}

// saveDownload hands a file that was fetched to the browser as a download, under the name that the server gives it, or
// fallbackName. A page fetches a file, instead of linking to it, so that a refusal is told there in words: a browser
// would save the problem document as the file, or show it in place of the page.
export function saveDownload(content: Blob, response: Response, fallbackName: string) {
  saveFile(content, fileNameOf(response) ?? fallbackName)
}

// saveFile hands content to the browser as a download named name, such as what the page holds and the server does not
// give as a file.
export function saveFile(content: Blob, name: string) {
  const url = URL.createObjectURL(content)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  document.body.append(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), releaseAfterMs)
}
