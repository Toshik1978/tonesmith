import type { Router } from 'vue-router'

const home = '/'

// A browser drops tabs and line breaks from an address and reads a backslash as a slash, so two "slashes" at the start,
// which make it name a host, can be written in several ways.
const namesHost = /^\/[\t\n\r]*[/\\]/

// returnPath is where a visitor goes after signing in: wanted, the return address in the address of the sign-in page,
// when it is a page the router knows, and the home page otherwise. Anybody can write that address into a link, so it is
// the one rule for a path that comes from outside and becomes a navigation of the router:
//
//   - It is a path, not an address: it starts with one slash and names no host, not even this one. The value is then
//     parsed the way the browser would parse it. Dot segments are removed while parsing, so a path that did not start
//     with two slashes can resolve to one that does (/.//host becomes //host), and a browser reads that as another
//     host; the resolved path is checked for it, not only the text that was given.
//   - It is a page of the application, never an address of the service: the router would put any path into the
//     history, and a reload then requests it from this site.
export function returnPath(router: Router, wanted: unknown): string {
  if (typeof wanted !== 'string' || !wanted.startsWith('/') || namesHost.test(wanted)) {
    return home
  }

  const { pathname, search, hash } = new URL(wanted, window.location.origin)
  if (pathname.startsWith('//')) {
    return home
  }

  const path = pathname + search + hash

  // The router has a page for every other address too, which says that there is no such page.
  const { matched, name } = router.resolve(path)

  return matched.length > 0 && name !== 'not-found' ? path : home
}

// keptReturnPathKey is where the return address waits in the session storage, which belongs to one tab, while the
// visitor is at an identity provider.
const keptReturnPathKey = 'tonesmith.return_path'

// A sign-in through a provider leaves the application and always comes back to the start page, and the server takes no
// return address, so that of the sign-in page would be lost on the way. The sign-in page keeps it with keepReturnPath,
// and the router goes on to it from the start page. What is kept is the address as it was given: it goes through
// returnPath like any other. Storage that is not available costs only the way back.

// keepReturnPath keeps wanted for this tab; anything but a path, such as undefined, forgets the one that was kept.
export function keepReturnPath(wanted: unknown) {
  try {
    if (typeof wanted === 'string') {
      window.sessionStorage.setItem(keptReturnPathKey, wanted)
    } else {
      window.sessionStorage.removeItem(keptReturnPathKey)
    }
  } catch {
    // see above
  }
}

// keptReturnPath returns the address that is kept for this tab, or null.
export function keptReturnPath(): string | null {
  try {
    return window.sessionStorage.getItem(keptReturnPathKey)
  } catch {
    return null
  }
}
