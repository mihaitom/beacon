import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { chartCountries, loadChartCountry, saveChartCountry } from '../chartCountries'

describe('the country of the Apple Music chart', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => vi.restoreAllMocks())

  it("starts with the device language's, then stays on the one picked", () => {
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('de-AT')
    expect(loadChartCountry()).toBe('AT')
    saveChartCountry('JP')
    expect(loadChartCountry()).toBe('JP')
  })

  it('passes over a country without a chart', () => {
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('fo-FO')
    localStorage.setItem('beacon.playlist-builder-country', 'nonsense')
    expect(loadChartCountry()).toBe('US')
  })

  it("sorts by the names in the app's language", () => {
    const titles = chartCountries('de', (key) => key).map(({ title }) => title)
    expect(titles).toContain('Österreich')
    expect(titles.indexOf('Österreich')).toBeLessThan(titles.indexOf('Polen'))
  })
})
