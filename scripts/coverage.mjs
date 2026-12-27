#!/usr/bin/env node
// Reads the reports of `task cover` and `task web:cover`, prints the number of tests and the statement coverage of the
// Go side and of the web app, one `name=value` per line, and fails when a coverage is below its floor. In GitHub
// Actions the lines also become the outputs of the step, and a table goes to the job summary.
// Statements are the measure on both sides, because Go has no other.
// Usage: coverage.mjs --go-profile FILE --go-tests FILE --web-summary FILE --web-tests FILE --go-floor N --web-floor N
import { appendFileSync, readFileSync } from 'node:fs'
import { parseArgs } from 'node:util'

// Generated code and the support code of the tests say nothing about how well the service is tested.
const uncounted = [
  '/internal/store/dbq/',
  '/internal/httpapi/gen/',
  '/internal/httpapi/httpapimock/',
  '/internal/secrets/secretsmock/',
  '/internal/testutil/',
]

// A line of a Go profile after its first: FILE:START,END STATEMENTS COUNT
const profileLine = /^(.+):[\d.]+,[\d.]+ (\d+) (\d+)$/

const nonEmptyLines = (text) => text.split('\n').filter((line) => line !== '')

function goStatements(text) {
  const statements = { covered: 0, total: 0 }
  for (const line of nonEmptyLines(text).slice(1)) {
    const match = profileLine.exec(line)
    if (!match) throw new Error(`not a line of a Go coverage profile: ${line}`)
    const [, file, count, hits] = match
    if (uncounted.some((path) => file.includes(path))) continue
    statements.total += Number(count)
    if (Number(hits) > 0) statements.covered += Number(count)
  }
  return statements
}

// A test that only groups subtests is not counted next to them.
function goTests(text) {
  const passed = new Set()
  const groups = new Set()
  for (const line of nonEmptyLines(text)) {
    const event = JSON.parse(line)
    if (event.Action !== 'pass' || !event.Test) continue
    const name = `${event.Package} ${event.Test}`
    passed.add(name)
    for (let end = name.lastIndexOf('/'); end > event.Package.length; end = name.lastIndexOf('/', end - 1)) {
      groups.add(name.slice(0, end))
    }
  }
  return [...passed].filter((name) => !groups.has(name)).length
}

const webStatements = (text) => JSON.parse(text).total.statements

function webTests(text) {
  const passed = JSON.parse(text).numPassedTests
  if (!Number.isInteger(passed)) throw new Error('numPassedTests is not a whole number')
  return passed
}

// read parses one report; an error names the file, whether it is missing or not what it should be.
function read(file, parse) {
  try {
    return parse(readFileSync(file, 'utf8'))
  } catch (error) {
    throw new Error(`cannot read the report ${file}: ${error.message}`, { cause: error })
  }
}

// The coverage in percent with one decimal, rounded down: a number never claims more than was measured.
function percent({ covered, total }, side) {
  if (!(total > 0)) throw new Error(`the ${side} coverage report has no statements`)
  return (Math.floor((covered * 1000) / total) / 10).toFixed(1)
}

function main() {
  const string = { type: 'string' }
  const { values: options } = parseArgs({
    options: {
      'go-profile': string,
      'go-tests': string,
      'web-summary': string,
      'web-tests': string,
      'go-floor': string,
      'web-floor': string,
    },
  })

  const sides = [
    {
      key: 'go',
      name: 'Go',
      title: 'Go',
      tests: read(options['go-tests'], goTests),
      coverage: percent(read(options['go-profile'], goStatements), 'Go'),
      floor: options['go-floor'],
    },
    {
      key: 'web',
      name: 'web',
      title: 'Web',
      tests: read(options['web-tests'], webTests),
      coverage: percent(read(options['web-summary'], webStatements), 'web'),
      floor: options['web-floor'],
    },
  ]

  const lines = sides.map(({ key, tests, coverage }) => `${key}-tests=${tests}\n${key}-coverage=${coverage}\n`).join('')
  process.stdout.write(lines)
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, lines)
  if (process.env.GITHUB_STEP_SUMMARY) {
    const rows = sides.map(
      ({ title, tests, coverage, floor }) => `| ${title} | ${tests} | ${coverage}% | ${floor}% |\n`,
    )
    appendFileSync(
      process.env.GITHUB_STEP_SUMMARY,
      `| | Tests | Statement coverage | Floor |\n|---|---|---|---|\n${rows.join('')}`,
    )
  }

  for (const { name, coverage, floor } of sides) {
    // Written so that a floor that is missing or no number fails too.
    if (Number(coverage) >= Number.parseFloat(floor)) continue
    console.error(`${name} coverage ${coverage}% is below the floor of ${floor}%`)
    process.exitCode = 1
  }
}

try {
  main()
} catch (error) {
  console.error(`coverage.mjs: ${error.message}`)
  process.exitCode = 1
}
