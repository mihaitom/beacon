/** The hint that a preset is best seen with lyrics (Ink & Paper) comes once
 * on each device: said at every change of preset it would only annoy. */
const SEEN_KEY = 'beacon.milkdropLyricsHint'

export function lyricsHintSeen(): boolean {
  return localStorage.getItem(SEEN_KEY) !== null
}

export function rememberLyricsHint(): void {
  localStorage.setItem(SEEN_KEY, 'seen')
}
