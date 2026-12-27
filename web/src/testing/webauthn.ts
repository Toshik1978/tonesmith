import { vi } from 'vitest'

// stubWebAuthn stands in for the WebAuthn methods of a browser, which jsdom has none of. The device answers get and
// create with answer unless a test says otherwise. removeWebAuthn takes it away again.

type Ask = (options: { publicKey: unknown; signal?: AbortSignal }) => Promise<unknown>

export const parsedOptions = { challenge: 'parsed' }
export const answer = { id: 'made-up-credential', type: 'public-key' }

const answered: Ask = async () => ({ toJSON: () => answer })

export function stubWebAuthn({
  get = answered,
  create = answered,
}: { get?: Ask; create?: Ask } = {}) {
  const parseRequestOptionsFromJSON = vi.fn(() => parsedOptions)
  const parseCreationOptionsFromJSON = vi.fn(() => parsedOptions)
  vi.stubGlobal('PublicKeyCredential', {
    parseRequestOptionsFromJSON,
    parseCreationOptionsFromJSON,
  })
  const device = { get: vi.fn(get), create: vi.fn(create) }
  Object.defineProperty(navigator, 'credentials', { value: device, configurable: true })

  return { ...device, parseRequestOptionsFromJSON, parseCreationOptionsFromJSON }
}

export function removeWebAuthn() {
  vi.unstubAllGlobals()
  Reflect.deleteProperty(navigator, 'credentials')
}

// refusing is a device that fails as a browser does, with a DOMException of this name. NotAllowedError is what a
// browser says when the person closes its dialog.
export const refusing =
  (name: string): Ask =>
  async () => {
    throw new DOMException('made up', name)
  }

// waiting is a device whose dialog stays open until the page aborts it.
export const waiting: Ask = ({ signal }) =>
  new Promise((_, reject) => {
    signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
  })
