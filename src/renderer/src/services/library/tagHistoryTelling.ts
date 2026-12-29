import type { TagChangeSummary } from '@/services/connect/tagging'

type Translate = (key: string, named?: Record<string, unknown>, plural?: number) => string
type Count = (n: number) => string

/** When a change was made and to how much; of many albums at once, from when
 * to when. */
export function tagChangeLine(
  change: TagChangeSummary,
  locale: string,
  t: Translate,
  n: Count,
  style: Intl.DateTimeFormatOptions = { timeStyle: 'short' },
): string {
  const { batch, createdAt, state, total, what } = change
  const times = new Intl.DateTimeFormat(locale, style)
  if (batch) {
    return [
      times.formatRange(batch.since * 1000, createdAt * 1000),
      t('tools.tags.albums', { n: n(batch.albums) }, batch.albums),
    ].join(' · ')
  }
  const parts = [times.format(createdAt * 1000)]
  // "0 files" would look as if there had been none to write.
  if (total || state === 'done')
    parts.push(t(`tools.tags.${what === 'paths' ? 'renamed' : 'files'}`, { n: n(total) }, total))
  return parts.join(' · ')
}

/** What sets it apart from a change that was simply made. */
export function tagChangeState(change: TagChangeSummary, t: Translate, n: Count): string {
  const { batch, kind, state, undoable, undone } = change
  const parts: string[] = []
  if (kind === 'undo') parts.push(t('tools.tags.wasUndo'))
  if (batch?.failed) parts.push(t('tools.tags.failures', { n: n(batch.failed) }, batch.failed))
  // Of many albums, how many failed says it already.
  if (batch ? state === 'running' : state !== 'done') parts.push(t(`tools.tags.state.${state}`))
  // What was changed since stayed, and can still be undone.
  if (undone) parts.push(t(undoable ? 'tools.tags.partlyUndone' : 'tools.tags.undone'))
  return parts.join(' · ')
}

/** The album a change was made to, '' where there is none to name. Its cover
 * names the album as it is now: al-<id>, or al-<id>_<version>. */
export function albumOfTagChange({ coverArt }: TagChangeSummary): string {
  return coverArt?.match(/^al-([^_]+)/)?.[1] ?? ''
}
