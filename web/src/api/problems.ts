import type { components } from './schema'

export type Problem = components['schemas']['Problem']

// fieldErrors returns the messages of the request fields an invalid_request problem names, by field, the first
// message of a field winning. The server's messages never repeat the submitted value, so they can be shown as
// they are.
export function fieldErrors(problem: Problem | undefined): Record<string, string> {
  const messages: Record<string, string> = {}
  for (const { field, message } of problem?.errors ?? []) {
    messages[field] ??= message
  }

  return messages
}
