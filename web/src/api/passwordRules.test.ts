import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

import { minPasswordLength, passwordHint } from './passwordRules'

// Vitest runs from the web directory.
const source = readFileSync(resolve('../internal/auth/password.go'), 'utf8')

describe('the password rule that the pages name', () => {
  it('has the minimum length of the server', () => {
    const minimum = /^\s*MinPasswordLength\s*=\s*(\d+)$/m.exec(source)?.[1]

    expect(minPasswordLength).toBe(Number(minimum))
    expect(passwordHint).toContain(`At least ${minimum} characters.`)
  })
})
