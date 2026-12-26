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

// reasonOf says in words why a request did not work, and what helps.
export function reasonOf({ response, error }: PageAnswer<unknown>) {
  if (!response) {
    return 'The server did not answer. Try again.'
  }

  // A failure of the server has nothing to say to the user.
  return (
    (response.status < 500 && error?.detail) || 'Something went wrong on the server. Try again.'
  )
}
