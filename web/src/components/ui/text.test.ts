import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Vitest runs from the web directory.
const stylesheet = readFileSync(resolve('src/style.css'), 'utf8')

// The text styles and radii of "Shapes and type" in the data model of the design system.
function utility(name: string): string {
  return new RegExp(`^@utility ${name} \\{([\\s\\S]*?)^\\}`, 'm').exec(stylesheet)?.[1] ?? ''
}

const titles = [
  { name: 'title-page', size: '2rem', weight: 800, tracking: '-0.02em' },
  { name: 'title-section', size: '1.25rem', weight: 800, tracking: '-0.02em' },
  { name: 'title-sub', size: '1rem', weight: 600, tracking: undefined },
]

describe('the title classes', () => {
  it.each(titles)('$name has its size and weight', ({ name, size, weight, tracking }) => {
    const rules = utility(name)

    expect(rules).toMatch(new RegExp(`^  font-size: ${size};`, 'm'))
    expect(rules).toMatch(new RegExp(`^  font-weight: ${weight};`, 'm'))
    expect(/letter-spacing: ([^;]+);/.exec(rules)?.[1]).toBe(tracking)
  })

  it.each(titles)('$name breaks long words and keeps the colour of its place', ({ name }) => {
    expect(utility(name)).toMatch(/^ {2}line-height: [\d.]+;/m)
    expect(utility(name)).toMatch(/^ {2}overflow-wrap: anywhere;/m)
    expect(utility(name)).not.toMatch(/(^|\s)color:/)
  })

  it('make the page title larger from md on', () => {
    expect(utility('title-page')).toMatch(/@variant md \{\s*font-size: 2\.5rem;\s*\}/)
  })
})

describe('the radii', () => {
  it.each([
    ['lg', '0.625rem'],
    ['md', '0.375rem'],
  ])('radius-%s is %s', (name, value) => {
    expect(stylesheet).toMatch(new RegExp(`^  --radius-${name}: ${value};`, 'm'))
  })
})
