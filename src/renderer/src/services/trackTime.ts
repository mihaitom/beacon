/** A position or a track length as "m:ss" - the seek bar, the queue, the
 * lyrics candidates. Minutes are not split into hours: a track is never
 * long enough for that to read better. */
export function formatTrackTime(seconds: number): string {
  const total = Math.max(0, Math.round(seconds))
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`
}
