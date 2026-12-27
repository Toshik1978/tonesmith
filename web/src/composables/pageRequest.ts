import type { Problem } from '../api/problems'

// PageAnswer is what came of a request of a page: the answer of the server, if there is one.
export interface PageAnswer<T> {
  data?: T
  error?: Problem
  response?: Response
}

// ask runs a request of a page. An empty answer says that the server did not answer.
export async function ask<T>(request: () => Promise<PageAnswer<T>>): Promise<PageAnswer<T>> {
  try {
    return await request()
  } catch {
    return {}
  }
}

// whenToRetry says how long the server asks to wait (Retry-After, in whole seconds). Minutes are rounded up, so that
// who waits as told is not refused once more.
function whenToRetry(response: Response): string {
  const seconds = Number(response.headers.get('retry-after'))
  if (Number.isNaN(seconds) || seconds <= 0) {
    return 'later'
  }

  const [count, unit] = seconds < 60 ? [seconds, 'second'] : [Math.ceil(seconds / 60), 'minute']

  return `in ${count} ${unit}${count === 1 ? '' : 's'}`
}

// reasonOf says in words why a request did not work, and what helps. tooMany names what a throttled request was refused
// for doing too often: a user who is signed in and mistypes their password has not failed to sign in.
export function reasonOf({ response, error }: PageAnswer<unknown>, tooMany = 'failed sign-ins') {
  if (!response) {
    return 'The server did not answer. Try again.'
  }

  // The detail of these two cannot say when to try again; the header does.
  if (error?.code === 'throttled') {
    return `Too many ${tooMany}. Try again ${whenToRetry(response)}.`
  }
  if (error?.code === 'busy') {
    return `The service is busy right now. Try again ${whenToRetry(response)}.`
  }

  // A failure of the server has nothing to say to the user.
  return (
    (response.status < 500 && error?.detail) || 'Something went wrong on the server. Try again.'
  )
}
