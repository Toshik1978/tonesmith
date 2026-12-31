import type { components } from '../../api/schema'

export type Missing = components['schemas']['Song']['missing'][number]

// searchedFor is what a search site is asked for, by the kind that is missing.
export const searchedFor: Record<Missing, string> = {
  tab: 'guitar tab',
  track: 'backing track',
  lesson: 'guitar lesson',
}

// webAddress returns text as an address when it is one of the web, else null: a script in any other would run here.
export function webAddress(text: string): URL | null {
  const url = URL.canParse(text) ? new URL(text) : null

  return url && ['http:', 'https:'].includes(url.protocol) ? url : null
}

// nameOfLink is what a link is called: its name, else its host, as what the address says beyond that can be long.
export function nameOfLink({ name, url }: { name: string; url: string }) {
  return name || webAddress(url)?.host || url
}

// siteAddress is the address of a search site with the words of the search in the place of {query}, and what is missing
// in that of {kind}. Both are encoded, so that nothing typed changes the address beyond its place. It is null for one
// that is not of the web.
export function siteAddress(address: string, words: string, missing: Missing = 'tab') {
  const filled = address.replace(/\{(query|kind)\}/g, (_, place) =>
    encodeURIComponent(place === 'query' ? words : searchedFor[missing]),
  )

  return webAddress(filled)?.href ?? null
}
