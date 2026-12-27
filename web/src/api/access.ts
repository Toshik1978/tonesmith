import type { Middleware } from 'openapi-fetch'

import type { Problem } from './problems'

// A login in front of the service, Cloudflare Access, can replace the built-in one (docs/AUTHENTICATION.md). There is
// no sign-in page then: a page that is loaded anew leads to the login of Access and back. What a page that is open
// already can do is to notice that its access ended, and to say so.

// Access is what the last answers said: open; ended, when a login is needed again; refused, when the person is signed
// in at Access but may not use the instance.
export type Access = 'open' | 'ended' | 'refused'

// codes are the problems of the service that change the access. A page that was loaded with the built-in login, before
// the other one replaced it, has to be loaded anew as well.
const codes: Partial<Record<Problem['code'], Access>> = {
  external_sign_in_required: 'ended',
  external_sign_in: 'ended',
  no_access: 'refused',
}

// reportAccess is the middleware of the API client that reports what an answer says of the access, if it says anything.
export function reportAccess(report: (access: Access) => void): Middleware {
  return {
    async onResponse({ response }) {
      const access = await accessOf(response)
      if (access) {
        report(access)
      }

      return response
    },
  }
}

async function accessOf(response: Response): Promise<Access | undefined> {
  if (response.ok) {
    return 'open'
  }
  if (![401, 403, 409].includes(response.status)) {
    return undefined
  }

  // The service answers every refusal with a problem, so a 401 that is none comes from Access itself.
  if (!response.headers.get('content-type')?.startsWith('application/problem+json')) {
    return response.status === 401 ? 'ended' : undefined
  }

  const problem = (await response.clone().json()) as Problem

  return codes[problem.code]
}
