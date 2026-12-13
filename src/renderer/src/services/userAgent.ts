/** The browser and the system from the user agent, by name: no more than
 * any web page it visits already sees. Free of the app's stores, so the
 * login can use it as well as the bug report. */

export const BROWSERS: [string, RegExp][] = [
  ['Beacon desktop app', /Electron\/(\d+)/],
  ['Edge', /Edg\w*\/(\d+)/],
  ['Firefox', /(?:Firefox|FxiOS)\/(\d+)/],
  ['Chrome', /(?:Chrome|CriOS)\/(\d+)/],
  ['Safari', /Version\/(\d+)[\d.]*.*Safari/],
]

/** The operating system's name from the user agent, without its version. */
export function systemName(userAgent: string, touch: boolean): string | null {
  if (/iPhone/.test(userAgent)) return 'iPhone'
  if (/iPad/.test(userAgent) || (/Macintosh/.test(userAgent) && touch)) return 'iPad'
  if (/Android/.test(userAgent)) return 'Android'
  if (/Windows/.test(userAgent)) return 'Windows'
  if (/Mac OS X|Macintosh/.test(userAgent)) return 'macOS'
  if (/Linux|X11/.test(userAgent)) return 'Linux'
  return null
}

/** The browser's name from the user agent, without its version. */
export function browserName(userAgent: string): string | null {
  return BROWSERS.find(([, pattern]) => pattern.test(userAgent))?.[0] ?? null
}
