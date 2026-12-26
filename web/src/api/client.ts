import createClient, { type ClientOptions } from 'openapi-fetch'
import { inject, type InjectionKey } from 'vue'

import type { paths } from './schema'

// createApiClient returns a client typed by the API contract (api/openapi.yaml). Requests go to the page origin
// through relative URLs and carry the session cookie of that origin only; options let tests substitute fetch. They say
// that a script sends them, so that Cloudflare Access, when it stands in front of the service, answers a request whose
// login has ended with 401 instead of a redirect to its login page, which a script could not follow.
export function createApiClient(options: ClientOptions = {}) {
  return createClient<paths>({
    baseUrl: '',
    credentials: 'same-origin',
    headers: { 'X-Requested-With': 'XMLHttpRequest' },
    ...options,
  })
}

// api is the client the application uses.
export const api = createApiClient()

// ApiClient is the type of the typed client, for code that takes one as a dependency.
export type ApiClient = ReturnType<typeof createApiClient>

export const apiKey: InjectionKey<ApiClient> = Symbol('api')

// useApi returns the API client provided to the application, or the application's own when none is provided; a
// component asks for it here so that tests can give it a client with a fake fetch.
export function useApi(): ApiClient {
  return inject(apiKey, api)
}
