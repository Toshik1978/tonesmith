import { ask, type PageAnswer } from '../composables/pageRequest'
import type { ApiClient } from './client'
import type { components } from './schema'

// The calls of the browser for passkeys (WebAuthn), with the API calls around them. The browser itself turns the JSON
// of the server into what the device is asked for, and the answer of the device back into JSON; a browser that cannot
// is offered no passkeys.

// The most characters that the contract takes for the name of a passkey.
export const maxPasskeyName = 80

// DeviceEnd is how a ceremony ends without an answer of the device: the person closed the dialog, or the page was left
// ('cancelled'), or the browser or the device could not do it ('failed').
export type DeviceEnd = 'cancelled' | 'failed'

// What adding a passkey takes besides its name.
type NewCredential = Omit<components['schemas']['NewPasskey'], 'name'>

export function passkeysSupported(): boolean {
  return (
    typeof PublicKeyCredential !== 'undefined' &&
    typeof PublicKeyCredential.parseRequestOptionsFromJSON === 'function' &&
    typeof PublicKeyCredential.parseCreationOptionsFromJSON === 'function'
  )
}

// fromDevice runs one request to the device and returns its answer as JSON. signal closes the dialog of the browser.
async function fromDevice(
  signal: AbortSignal,
  request: () => Promise<Credential | null>,
): Promise<{ credential: Record<string, unknown> } | DeviceEnd | 'exists'> {
  if (signal.aborted) {
    return 'cancelled'
  }

  try {
    const made = (await request()) as PublicKeyCredential

    return { credential: { ...made.toJSON() } }
  } catch (error) {
    const name = error instanceof DOMException ? error.name : ''
    // A browser says NotAllowedError both for a dialog that was closed and for one that ran out.
    if (signal.aborted || name === 'NotAllowedError') {
      return 'cancelled'
    }

    // The device holds one of the passkeys that the server told it not to make again.
    return name === 'InvalidStateError' ? 'exists' : 'failed'
  }
}

// signInWithPasskey asks the device for a passkey and signs in with it. It returns the answer of the server, whose
// response is ok when the user is signed in, or how the device ended it.
export async function signInWithPasskey(
  api: ApiClient,
  signal: AbortSignal,
): Promise<PageAnswer<unknown> | DeviceEnd> {
  const started = await ask(() => api.POST('/api/v1/auth/passkey/start'))
  const ceremony = started.data
  if (!ceremony) {
    return started
  }

  const answer = await fromDevice(signal, async () =>
    navigator.credentials.get({
      publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(
        ceremony.options as unknown as PublicKeyCredentialRequestOptionsJSON,
      ),
      signal,
    }),
  )
  if (typeof answer === 'string') {
    return answer === 'cancelled' ? answer : 'failed'
  }

  return ask(() =>
    api.POST('/api/v1/auth/passkey/finish', {
      body: { ceremony_id: ceremony.ceremony_id, ...answer },
    }),
  )
}

// createPasskey asks the device to make a passkey for the signed-in user. The data of its answer is what adding the
// passkey takes besides a name; without data it is the refusal of the server. 'exists' says that the device has a
// passkey of the account already.
export async function createPasskey(
  api: ApiClient,
  signal: AbortSignal,
): Promise<PageAnswer<NewCredential> | DeviceEnd | 'exists'> {
  const started = await ask(() => api.POST('/api/v1/me/passkeys/start'))
  const ceremony = started.data
  if (!ceremony) {
    return { error: started.error, response: started.response }
  }

  const answer = await fromDevice(signal, async () =>
    navigator.credentials.create({
      publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(
        ceremony.options as unknown as PublicKeyCredentialCreationOptionsJSON,
      ),
      signal,
    }),
  )
  if (typeof answer === 'string') {
    return answer
  }

  return {
    data: { ceremony_id: ceremony.ceremony_id, ...answer },
    response: started.response,
  }
}
