import type { Middleware } from 'openapi-fetch'

import type { Problem } from './problems'
import type { components, operations } from './schema'

// A tab of one user can stay open while the session ends and another user signs in in the same browser. What that tab
// saves would then be written into the account of the other user, and what it downloads of the user's data would be
// kept as its own. Every request but a read therefore names the user the page was loaded
// for, and the server refuses it when another one is signed in (docs/API.md, "Requests").

// expectedUserHeader is the header that names the user a request is meant for, as the contract declares it
// (components/parameters/ExpectedUser): the type check fails when the contract names it otherwise.
export const expectedUserHeader = 'ToneSmith-Expected-User' satisfies keyof NonNullable<
  operations['signOut']['parameters']['header']
>

// ExpectedUser is the id of the user that the header names, a UUID.
type ExpectedUser = components['parameters']['ExpectedUser']

// otherUserCode is the code of the problem with which the server refuses a request meant for another user.
export const otherUserCode = 'other_user_signed_in' satisfies Problem['code']

// otherUserNote is what the page says after the reload.
export const otherUserNote =
  'Another account is signed in in this browser now, so what you asked for was not done, and the page was reloaded for that account. To go on with your own account, sign in with it again.'

const otherUserNoteKey = 'tonesmith.other-user-signed-in'

// expectedUser is the middleware of the API client that names the user of expected in every request that changes
// something, while a user is signed in on the page, and calls otherUser when the server answers that
// another one is signed in now. The answer still goes to the page that asked, which says that nothing was done.
export function expectedUser(
  expected: () => ExpectedUser | undefined,
  otherUser: () => void,
): Middleware {
  return {
    onRequest({ request }) {
      const id = expected()
      if (id !== undefined && !['GET', 'HEAD', 'OPTIONS'].includes(request.method)) {
        request.headers.set(expectedUserHeader, id)
      }

      return request
    },
    async onResponse({ response }) {
      if (response.status === 409 && (await codeOf(response)) === otherUserCode) {
        otherUser()
      }

      return response
    },
  }
}

// codeOf returns the code of the problem that response carries, if it is one.
async function codeOf(response: Response): Promise<string | undefined> {
  try {
    const problem = (await response.clone().json()) as Partial<Problem>

    return problem.code
  } catch {
    return undefined
  }
}

// otherUserSignedIn keeps the note for the page after the reload, in this tab, and reloads the page, which is then the
// page of the user who is signed in. Storage that is not available costs only the note.
export function otherUserSignedIn(reload = () => window.location.reload()) {
  try {
    window.sessionStorage.setItem(otherUserNoteKey, otherUserNote)
  } catch {
    // see above
  }
  reload()
}

// takeOtherUserNote returns the note that a reload for another account left, once, or null.
export function takeOtherUserNote(): string | null {
  try {
    const note = window.sessionStorage.getItem(otherUserNoteKey)
    window.sessionStorage.removeItem(otherUserNoteKey)

    return note
  } catch {
    return null
  }
}
