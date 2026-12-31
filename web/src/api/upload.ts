// asUpload returns what a request of the API client needs besides its params to send content, a file or a piece of one,
// as its body. The request goes through the client like any other. Only the sending is done by XMLHttpRequest in place
// of fetch, which does not say how much of a body has gone out: onProgress gets that, from 0 to 1. The browser reads
// the file while it sends it.
export function asUpload(
  content: Blob,
  {
    signal,
    onProgress = () => {},
  }: {
    // signal ends the request, which then fails.
    signal: AbortSignal
    onProgress?: (sent: number) => void
  },
) {
  return {
    // The type of the contract calls the content a string. It goes past the client, to send below.
    body: '',
    bodySerializer: () => undefined,
    headers: { 'Content-Type': 'application/octet-stream' },
    fetch: (request: Request) => send(request, content, signal, onProgress),
  }
}

function send(
  request: Request,
  content: Blob,
  signal: AbortSignal,
  onProgress: (sent: number) => void,
): Promise<Response> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted()

    const xhr = new XMLHttpRequest()
    xhr.open(request.method, request.url)
    request.headers.forEach((value, name) => xhr.setRequestHeader(name, value))
    xhr.upload.onprogress = ({ lengthComputable, loaded, total }) => {
      if (lengthComputable && total > 0) {
        onProgress(loaded / total)
      }
    }
    xhr.onload = () =>
      resolve(new Response(xhr.responseText, { status: xhr.status, headers: headersOf(xhr) }))
    xhr.onerror = () => reject(new TypeError('The file could not be sent.'))
    xhr.onabort = () => reject(new DOMException('The sending was ended.', 'AbortError'))
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(content)
  })
}

function headersOf(xhr: XMLHttpRequest): Headers {
  const headers = new Headers()
  for (const line of xhr.getAllResponseHeaders().split('\r\n')) {
    const colon = line.indexOf(':')
    if (colon > 0) {
      headers.append(line.slice(0, colon), line.slice(colon + 1).trim())
    }
  }

  return headers
}
