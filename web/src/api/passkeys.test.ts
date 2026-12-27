import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { afterEach, describe, expect, it } from 'vitest'

import { problem, stubApi } from '../testing/apiStub'
import {
  answer,
  parsedOptions,
  refusing,
  removeWebAuthn,
  stubWebAuthn,
  waiting,
} from '../testing/webauthn'
import { createPasskey, maxPasskeyName, passkeysSupported, signInWithPasskey } from './passkeys'

const ceremony = {
  ceremony_id: '0192f3a0-1c1e-7000-8000-000000000001',
  options: { challenge: 'abc' },
}
const start = () => Response.json(ceremony)
const signal = () => new AbortController().signal

afterEach(removeWebAuthn)

describe('passkeys of the browser', () => {
  it('are supported only where the browser reads the options from JSON', () => {
    expect(passkeysSupported()).toBe(false)
    stubWebAuthn()
    expect(passkeysSupported()).toBe(true)
  })

  it('limits a name as the contract does', () => {
    const contract = readFileSync(resolve('../api/openapi.yaml'), 'utf8')
    const schema = contract.slice(contract.indexOf('\n    NewPasskey:'))

    expect(Number(/name: .*maxLength: (\d+)/.exec(schema)![1])).toBe(maxPasskeyName)
  })
})

describe('signing in with a passkey', () => {
  it('asks the device and sends its answer with the ceremony', async () => {
    const device = stubWebAuthn()
    let finished: unknown
    const { client } = stubApi({
      'POST /api/v1/auth/passkey/start': start,
      'POST /api/v1/auth/passkey/finish': async (request) => {
        finished = await request.json()

        return new Response(null, { status: 204 })
      },
    })
    const leaving = signal()

    const result = await signInWithPasskey(client, leaving)

    expect(result).toMatchObject({ response: { ok: true } })
    expect(device.parseRequestOptionsFromJSON).toHaveBeenCalledWith(ceremony.options)
    expect(device.get).toHaveBeenCalledWith({ publicKey: parsedOptions, signal: leaving })
    expect(finished).toEqual({ ceremony_id: ceremony.ceremony_id, credential: answer })
  })

  it.each([
    ['NotAllowedError', 'cancelled'],
    ['SecurityError', 'failed'],
    ['InvalidStateError', 'failed'],
  ])('sends nothing on after %s of the device', async (name, result) => {
    stubWebAuthn({ get: refusing(name) })
    const { client, fetch } = stubApi({ 'POST /api/v1/auth/passkey/start': start })

    expect(await signInWithPasskey(client, signal())).toBe(result)
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('closes the dialog of the device when the page is left', async () => {
    stubWebAuthn({ get: waiting })
    const { client, fetch } = stubApi({ 'POST /api/v1/auth/passkey/start': start })
    const leaving = new AbortController()

    const result = signInWithPasskey(client, leaving.signal)
    await new Promise((done) => setTimeout(done))
    leaving.abort()

    expect(await result).toBe('cancelled')
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('opens no dialog when the page was left before the server answered', async () => {
    const device = stubWebAuthn()
    const leaving = new AbortController()
    const { client } = stubApi({
      'POST /api/v1/auth/passkey/start': () => {
        leaving.abort()

        return start()
      },
    })

    expect(await signInWithPasskey(client, leaving.signal)).toBe('cancelled')
    expect(device.get).not.toHaveBeenCalled()
  })

  it('returns the refusal of the server, or that there is no answer', async () => {
    stubWebAuthn()
    const unavailable = stubApi({
      'POST /api/v1/auth/passkey/start': () => problem(409, 'passkeys_unavailable'),
    })
    expect(await signInWithPasskey(unavailable.client, signal())).toMatchObject({
      error: { code: 'passkeys_unavailable' },
    })

    const refused = stubApi({
      'POST /api/v1/auth/passkey/start': start,
      'POST /api/v1/auth/passkey/finish': () => problem(401, 'passkey_refused'),
    })
    expect(await signInWithPasskey(refused.client, signal())).toMatchObject({
      error: { code: 'passkey_refused' },
    })

    const silent = stubApi({
      'POST /api/v1/auth/passkey/start': () => {
        throw new TypeError('offline')
      },
    })
    expect(await signInWithPasskey(silent.client, signal())).toEqual({})
  })
})

describe('making a passkey', () => {
  it('asks the device for one and returns what adding it takes', async () => {
    const device = stubWebAuthn()
    const { client } = stubApi({ 'POST /api/v1/me/passkeys/start': start })
    const leaving = signal()

    expect(await createPasskey(client, leaving)).toMatchObject({
      response: { ok: true },
      data: { ceremony_id: ceremony.ceremony_id, credential: answer },
    })
    expect(device.parseCreationOptionsFromJSON).toHaveBeenCalledWith(ceremony.options)
    expect(device.create).toHaveBeenCalledWith({ publicKey: parsedOptions, signal: leaving })
  })

  it.each([
    ['NotAllowedError', 'cancelled'],
    ['InvalidStateError', 'exists'],
    ['SecurityError', 'failed'],
  ])('says what %s of the device means', async (name, result) => {
    stubWebAuthn({ create: refusing(name) })
    const { client } = stubApi({ 'POST /api/v1/me/passkeys/start': start })

    expect(await createPasskey(client, signal())).toBe(result)
  })

  it('returns the refusal of the server', async () => {
    stubWebAuthn()
    const { client } = stubApi({
      'POST /api/v1/me/passkeys/start': () => problem(403, 'reconfirmation_required'),
    })

    expect(await createPasskey(client, signal())).toMatchObject({
      error: { code: 'reconfirmation_required' },
    })
  })
})
