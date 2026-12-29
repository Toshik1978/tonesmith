// What the tests of the recipes of components/ui share: reading a class string.
import { readFileSync } from 'node:fs'

// The colours that a utility can name: the tokens of style.css and the two keywords.
const stylesheet = readFileSync('src/style.css', 'utf8')
const colours = new Set([
  'transparent',
  'current',
  ...[...stylesheet.matchAll(/--color-([a-z0-9-]+):/g)].map((match) => match[1]),
])

// property names what a utility sets, for those where a recipe could ask for two values at once.
const property = (utility: string) => {
  if (utility === 'underline' || utility === 'no-underline') {
    return 'underline'
  }
  const colour = /^(bg|text|border|outline)-(.+)$/.exec(utility)
  return colour && colours.has(colour[2]!) ? `${colour[1]} colour` : undefined
}

// settings gives the state and property of each class that sets one, such as "hover: bg colour".
const settings = (all: string[]) =>
  all.flatMap((name) => {
    const at = name.lastIndexOf(':') + 1
    const sets = property(name.slice(at))
    return sets ? [`${name.slice(0, at)} ${sets}`] : []
  })

// setTwice gives each property that a class string asks for again in the same state. Of two utilities for one property,
// the order in the built stylesheet wins, not the order in the class string.
export const setTwice = (classString: string) => {
  const all = settings(classString.split(/\s+/))
  return all.filter((setting, index) => all.indexOf(setting) !== index)
}
