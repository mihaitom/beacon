import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The fonts' licenses ask for their text to be shipped with them.
describe('font-licenses.txt', () => {
  it('names every font the app ships', () => {
    const { dependencies, devDependencies } = JSON.parse(readFileSync('package.json', 'utf8'))
    const fonts = Object.keys({ ...dependencies, ...devDependencies }).filter((name) =>
      /^@fontsource|^@mdi\/font$/.test(name),
    )
    const licenses = readFileSync('src/renderer/public/font-licenses.txt', 'utf8')
    expect(fonts.length).toBeGreaterThan(0)
    expect(fonts.filter((name) => !licenses.includes(`(${name})`))).toEqual([])
  })
})
