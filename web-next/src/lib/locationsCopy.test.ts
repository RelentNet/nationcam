import { readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// A place without cameras reads "Planned", never "Coming soon": decided in
// DAN-489, put back by a redesign, fixed again in DAN-632. This keeps the
// phrase out of the locations pages for good.
const ROUTES = resolve(__dirname, '../routes/locations')

describe('locations pages copy', () => {
  const files = readdirSync(ROUTES).filter((name) => /\.tsx?$/.test(name))

  it('finds the locations route files', () => {
    expect(files).toContain('index.tsx')
    expect(files).toContain('$slug.index.tsx')
  })

  it.each(files)('%s never says "Coming soon"', (name) => {
    // Matched over the whole file, so a phrase wrapped onto two lines by the
    // formatter is caught too.
    const source = readFileSync(resolve(ROUTES, name), 'utf8')
    const found = Array.from(source.matchAll(/coming\s+soon/gi), (match) => {
      const line = source.slice(0, match.index).split('\n').length
      return `${name}:${line}`
    })
    expect(found).toEqual([])
  })
})
