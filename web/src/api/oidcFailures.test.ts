import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

import { oidcFailureMessage } from './oidcFailures'

// A sign-in through a provider that fails comes back with a code, which the page puts into words (001/FR-031).

// Vitest runs from the web directory.
const source = (file: string) => readFileSync(resolve(`../internal/httpapi/${file}`), 'utf8')

// The codes of the server: those that only the way through a provider has, and the problem codes that it uses too.
const own = [...source('oidc.go').matchAll(/^\s*failure\w+\s*=\s*"(\w+)"/gm)].map((m) => m[1]!)
const shared = [
  'codeCrossSiteRequest',
  'codeEmailTaken',
  'codeLinkGone',
  'codeOtherUserSignedIn',
  'codeReconfirmation',
  'codeThrottled',
].map((name) => new RegExp(`^\\s*${name}\\s*=\\s*"(\\w+)"`, 'm').exec(source('problem.go'))?.[1])

const general = 'Signing in with the provider failed. Try again.'

describe('the words for a failed sign-in through a provider', () => {
  it('knows the codes of the server', () => {
    expect(own.length).toBeGreaterThanOrEqual(10)
    expect(shared).not.toContain(undefined)
  })

  it('has a sentence of its own for every code of the server', () => {
    const sentences = [...own, ...shared].map((code) => oidcFailureMessage(code!))

    expect(sentences).not.toContain(general)
    expect(new Set(sentences).size).toBe(sentences.length)
  })

  it.each([
    ['flow_gone', 'expired'],
    ['session_required', 'Sign in first'],
    ['reconfirmation_required', 'recent sign-in'],
    ['provider_denied', 'did not let you in'],
    ['provider_unavailable', 'could not be reached'],
    ['provider_not_found', 'not available'],
    ['not_verified', 'could not be verified'],
    ['sign_in_refused', 'not linked to an account'],
    ['identity_linked_elsewhere', 'another account'],
    ['provider_already_linked', 'already linked'],
    ['link_gone', 'expired or has already been used'],
    ['email_taken', 'already exists'],
    ['signed_in', 'Sign out first'],
    ['throttled', 'Too many sign-ins'],
    ['cross_site_request', 'only from the page Linked identities'],
    ['other_user_signed_in', 'Another account is signed in'],
  ])('explains %s', (code, words) => {
    expect(oidcFailureMessage(code)).toContain(words)
  })

  // Password sign-in may be off, so no sentence sends the reader to it.
  it('offers no password', () => {
    for (const code of [...own, ...shared]) {
      expect(oidcFailureMessage(code!)).not.toMatch(/password/i)
    }
  })

  it.each(['internal_error', 'something_new', '', 'constructor'])(
    'falls back to a general sentence for %s',
    (code) => {
      expect(oidcFailureMessage(code)).toBe(general)
    },
  )
})

describe('the words for a failed join', () => {
  it('knows the same codes and offers no password', () => {
    for (const code of [...own, ...shared]) {
      expect(oidcFailureMessage(code!, { joining: true })).not.toMatch(/password/i)
    }
  })

  it('leaves the codes that say the invite is used up as they are', () => {
    for (const code of ['link_gone', 'email_taken', 'signed_in']) {
      expect(oidcFailureMessage(code, { joining: true })).toBe(oidcFailureMessage(code))
    }
  })

  it('falls back to a sentence about the invite link', () => {
    expect(oidcFailureMessage('constructor', { joining: true })).toContain('invite link again')
  })
})
