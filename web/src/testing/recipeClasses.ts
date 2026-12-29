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

// A class of DaisyUI that the app has or had: a component, alone or with a modifier. Tailwind has utilities that start
// with table- and select- too, so those two are listed with their modifiers.
const daisyComponent =
  /^((btn|alert|fieldset|label|radio|menu|link|input|textarea|file-input|checkbox|toggle|badge|loading|join)(-.+)?|table(-(zebra|pin-rows|pin-cols|xs|sm|md|lg|xl))?|select(-(ghost|neutral|primary|secondary|accent|info|success|warning|error|xs|sm|md|lg|xl))?)$/

// A colour of the theme of DaisyUI (the marked block of style.css) in a utility, or one of its corners.
const daisyName =
  /-(base-(100|200|300|content)|(error|secondary|neutral|tint)(-content)?|(primary|accent|info|success|warning)-content)(\/\d+)?$|^rounded-(box|field|selector)$/

// The class without the variants before it, such as lg: or hover:.
const utilityOf = (name: string) => name.slice(name.lastIndexOf(':') + 1)

// daisyClassesIn gives the classes of DaisyUI that an element or one inside it has.
export const daisyClassesIn = (root: Element) =>
  [root, ...root.querySelectorAll('*')]
    .flatMap((element) => [...element.classList])
    .filter((name) => [daisyComponent, daisyName].some((daisy) => daisy.test(utilityOf(name))))
