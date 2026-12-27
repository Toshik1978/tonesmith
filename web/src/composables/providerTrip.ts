// What the tab remembers while the user is away at an identity provider. The server sends the browser back with no word
// of what it left for, so the page that sends it away keeps that in the session storage, which belongs to one tab, and
// the page that receives it takes it out. Storage that is not available costs only the words that depend on it.
const linkingKey = 'tonesmith.linking'
const joiningKey = 'tonesmith.joining'

function keep(key: string, value: string) {
  try {
    window.sessionStorage.setItem(key, value)
  } catch {
    // see above
  }
}

function take(key: string): string | null {
  try {
    const value = window.sessionStorage.getItem(key)
    window.sessionStorage.removeItem(key)

    return value
  } catch {
    return null
  }
}

// rememberLinking keeps that the user with this id left to link an identity of the provider with this slug.
export function rememberLinking(slug: string, user: string) {
  keep(linkingKey, JSON.stringify({ slug, user }))
}

// takeLinking returns the slug that was kept for the user with this id, or '', and forgets whatever was kept: an
// attempt that was given up says nothing to the next user of the tab.
export function takeLinking(user: string): string {
  try {
    const kept = JSON.parse(take(linkingKey) ?? 'null') as { slug: string; user: string } | null

    return kept?.user === user ? kept.slug : ''
  } catch {
    return ''
  }
}

// rememberJoining keeps that the visitor left to join with an invite.
export function rememberJoining() {
  keep(joiningKey, '1')
}

// takeJoining says whether the visitor left to join with an invite, and forgets it.
export function takeJoining(): boolean {
  return take(joiningKey) !== null
}
