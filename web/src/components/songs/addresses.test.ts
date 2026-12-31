import { describe, expect, it } from 'vitest'

import { siteAddress, webAddress } from './addresses'

// The addresses that lead out of ToneSmith (004/FR-014): a link of the user, and a search site with the words put in.

const sites = {
  guitar: 'https://www.ultimate-guitar.com/search.php?search_type=title&value={query}',
  songsterr: 'https://www.songsterr.com/?pattern={query}',
  google: 'https://www.google.com/search?q={query}+{kind}',
}

describe('the address of a search site', () => {
  it('has the words in it, and what is looked for where the site asks for it', () => {
    expect(siteAddress(sites.guitar, 'Long Road')).toBe(
      'https://www.ultimate-guitar.com/search.php?search_type=title&value=Long%20Road',
    )
    expect(siteAddress(sites.songsterr, 'Long Road', 'track')).toBe(
      'https://www.songsterr.com/?pattern=Long%20Road',
    )
    expect(siteAddress(sites.google, 'Long Road')).toBe(
      'https://www.google.com/search?q=Long%20Road+guitar%20tab',
    )
  })

  it.each([
    ['tab', 'guitar%20tab'],
    ['track', 'backing%20track'],
    ['lesson', 'guitar%20lesson'],
  ] as const)('says that a %s is missing', (kind, words) => {
    expect(siteAddress(sites.google, 'x', kind)).toBe(`https://www.google.com/search?q=x+${words}`)
  })

  it.each([
    'a&b=c#d?e/f+g%20',
    '../../x',
    '"><script>alert(1)</script>',
    '{kind} {query}',
    "$& $1 $' $`",
    'Größe 長い道',
  ])('is changed by nothing that is typed beyond its place: %s', (words) => {
    const found = new URL(siteAddress('https://example.com/a/find?q={query}&k={kind}#top', words)!)

    expect(found.origin + found.pathname + found.hash).toBe('https://example.com/a/find#top')
    expect([...found.searchParams]).toEqual([
      ['q', words],
      ['k', 'guitar tab'],
    ])
  })

  it('has the words in each place of an address, also in its path', () => {
    expect(siteAddress('https://example.com/{query}/x?again={query}', 'a/b')).toBe(
      'https://example.com/a%2Fb/x?again=a%2Fb',
    )
  })

  it.each(['javascript:alert({query})', 'data:text/html,{query}', '{query}'])(
    'is none when it is not one of the web: %s',
    (address) => {
      expect(siteAddress(address, 'https://example.com')).toBeNull()
    },
  )
})

describe('an address of the web', () => {
  it('is one of http or https only', () => {
    expect(webAddress('https://example.com/a')?.host).toBe('example.com')
    expect(webAddress('http://example.com')?.href).toBe('http://example.com/')
    expect(webAddress(' JavaScript:alert(1)')).toBeNull()
    expect(webAddress('example.com')).toBeNull()
  })
})
