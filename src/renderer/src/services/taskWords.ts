// What the list of tasks and its notices call a job and how it went.
import type { RouteLocationNormalizedLoaded, RouteLocationRaw } from 'vue-router'
import { i18n } from '@/i18n'
import { describeImportRefusal } from './connect/importing'
import { describeTagRefusal } from './connect/tagging'
import type { FailedTask, FinishedTask, Task, TaskKind } from './connect/tasks'

const { t, te, n: number } = i18n.global

interface Page {
  name: string
  params?: { tool?: string; tab?: string }
}

/** Where each job is at home. A download has no page. */
const PAGES: Partial<Record<TaskKind, Page>> = {
  scan: { name: 'settings', params: { tab: 'library' } },
  measure: { name: 'tools', params: { tool: 'measure' } },
  duplicates: { name: 'tools', params: { tool: 'duplicates' } },
  sound: { name: 'sound-check' },
  import: { name: 'tools', params: { tool: 'import' } },
  bulk: { name: 'tag-bulk' },
  sorting: { name: 'sort-artist' },
  change: { name: 'tools', params: { tool: 'tags' } },
}

export function taskPage(kind: TaskKind): RouteLocationRaw | undefined {
  return PAGES[kind] as RouteLocationRaw | undefined
}

/** Whether somebody is on the page of this job. */
export function isOnTaskPage(
  kind: TaskKind,
  route: Pick<RouteLocationNormalizedLoaded, 'name' | 'params'>,
): boolean {
  const page = PAGES[kind]
  return (
    !!page && page.name === route.name && page.params?.tool === (route.params.tool || undefined)
  )
}

/** Reasons no refused call knows. */
const REASONS: Record<string, string> = {
  acoustid_key: 'tagging.refused.acoustid_key_needed',
  no_answer: 'tasks.noAnswer',
}
const SOUND_REASONS: Record<string, string> = {
  failed: 'tools.sound.failure.failed',
  no_fingerprints: 'tools.sound.failure.no_fingerprints',
}

export function hasWord(key: string): boolean {
  return te(key) || te(key, 'en')
}

export function taskTitle({ kind, phase }: Pick<Task, 'kind' | 'phase'>): string {
  const key = `tasks.kind.${phase ? `${kind}_${phase}` : kind}`
  // A newer library may have jobs without a word here.
  return t(hasWord(key) ? key : 'tasks.kind.other')
}

/** What a finished job was about, and how much of it. */
export function whatFinished({ name, total, unit }: FinishedTask): string {
  const many = total ? t(`tasks.${unit}.done`, { n: number(total) }, total) : ''
  return [name, many].filter(Boolean).join(' · ')
}

/** How many, and why where that is known. */
export function whatFailed({ kind, failed, total, unit, error }: FailedTask): string[] {
  const why = reason(kind, error)
  if (!failed || (total === 1 && why)) return [why || t('tasks.failed')]
  const n = total || failed
  const values = { failed: number(failed), n: number(n) }
  const many = t(`tasks.${unit}.${total ? 'failed' : 'failedSome'}`, values, n)
  return why ? [many, why] : [many]
}

function reason(kind: TaskKind, error: string): string {
  if (kind === 'sound' && error in SOUND_REASONS) return t(SOUND_REASONS[error]!)
  if (error in REASONS) return t(REASONS[error]!)
  if (!error || error === 'failed') return ''
  return kind === 'import' ? describeImportRefusal(error, '', t) : describeTagRefusal(error, '', t)
}
