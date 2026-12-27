// alternatives names the items as one of which applies, such as "a passkey, a code or your password". last joins the
// final one to those before it.
export function alternatives(items: string[], last = ' or '): string {
  if (items.length < 2) {
    return items.join('')
  }

  return `${items.slice(0, -1).join(', ')}${last}${items.at(-1)}`
}
