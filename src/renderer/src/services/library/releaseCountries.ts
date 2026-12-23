/** MusicBrainz' own codes for Europe and for the whole world: many CDs and
 * almost every download are filed under one of them, not under a country. */
const REGIONS = ['XE', 'XW'] as const

/** ISO 3166-1. No browser hands out the list itself, only the names. */
const COUNTRIES = `
  AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS
  BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE
  EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM
  HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC
  LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA
  NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW
  SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO
  TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW`
  .trim()
  .split(/\s+/)

type Translate = (key: string) => string

/** A country's name in the app's language; a code nobody knows as it is. */
export function countryName(code: string, locale: string, t: Translate): string {
  if ((REGIONS as readonly string[]).includes(code)) return t(`tagging.regions.${code}`)
  try {
    return new Intl.DisplayNames([locale], { type: 'region' }).of(code) ?? code
  } catch {
    return code
  }
}

/** Every country to choose from: Europe and the world first, the others by
 * name. */
export function countryChoices(locale: string, t: Translate): { value: string; title: string }[] {
  const named = (value: string) => ({ value, title: countryName(value, locale, t) })
  const { compare } = new Intl.Collator(locale)
  return [...REGIONS.map(named), ...COUNTRIES.map(named).sort((a, b) => compare(a.title, b.title))]
}
