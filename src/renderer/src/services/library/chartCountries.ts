import { storeCountry } from '@/services/connect/previews'
import { countryName } from './releaseCountries'

/** The countries Apple Music has a chart for, asked one by one on
 * 2026-12-27: there is no list of them to fetch. */
const CHART_COUNTRIES = `
  AE AG AI AL AM AO AR AT AU AZ BA BB BE BF BG BH BJ BM BN BO BR BS BT BW BY BZ CA CD CG CH CI CL
  CM CN CO CR CV CY CZ DE DK DM DO DZ EC EE EG ES FI FJ FM FR GA GB GD GE GH GM GR GT GW GY HK HN
  HR HU ID IE IL IN IQ IS IT JM JO JP KE KG KH KN KR KW KY KZ LA LB LC LK LR LT LU LV LY MA MD ME
  MG MK ML MM MN MO MR MS MT MU MV MW MX MY MZ NA NE NG NI NL NO NP NZ OM PA PE PG PH PK PL PT PY
  QA RO RS RU RW SA SB SC SE SG SI SK SL SN SR ST SV SZ TC TD TH TJ TM TN TO TR TT TW TZ UA UG US
  UY UZ VC VE VG VN VU XK YE ZA ZM ZW`
  .trim()
  .split(/\s+/)

// The country picked last. A per-device convenience, like the builder's
// service.
const COUNTRY_KEY = 'beacon.playlist-builder-country'

/** Every country with a chart, by its name in the app's language. */
export function chartCountries(
  locale: string,
  t: (key: string) => string,
): { value: string; title: string }[] {
  const { compare } = new Intl.Collator(locale)
  return CHART_COUNTRIES.map((value) => ({ value, title: countryName(value, locale, t) })).sort(
    (a, b) => compare(a.title, b.title),
  )
}

/** The country picked last, else the one of the device's language. */
export function loadChartCountry(): string {
  let stored: string | null = null
  try {
    stored = localStorage.getItem(COUNTRY_KEY)
  } catch {
    // Falls back to the language's.
  }
  const wanted = [stored, storeCountry().toUpperCase()]
  return wanted.find((code) => !!code && CHART_COUNTRIES.includes(code)) ?? 'US'
}

export function saveChartCountry(code: string): void {
  try {
    localStorage.setItem(COUNTRY_KEY, code)
  } catch {
    // Only costs picking it again.
  }
}
