import type { Question } from '@/components/AskDialog.vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  previewTags,
  tagFieldLabel,
  type TagChange,
  type TagFitted,
  type TagSaveRequest,
  type TagTarget,
  type TagWarning,
  type TagWarningKind,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import { isCalledOff } from '@/stores/turns'

type Translate = (key: string, named?: Record<string, unknown>) => string

/** So many of the songs left behind are named. */
const NAMED = 3

function question(
  warnings: readonly TagWarning[],
  fitted: readonly TagFitted[],
  staying: readonly string[],
  t: Translate,
): Question {
  const lines = warnings.map(({ kind, album }) => t(`tagging.warning.${kind}`, { album }))
  if (staying.length && warnings.some(({ kind }) => kind === 'split')) {
    const more = staying.length - NAMED
    const songs = staying.slice(0, NAMED).join(', ') + (more > 0 ? ` +${more}` : '')
    lines.push(t('tagging.warning.staying', { songs }))
  }
  const named = (some: readonly TagFitted[]): string =>
    [...new Set(some.map(({ field }) => tagFieldLabel(field, t)))].join(', ')
  const shortened = named(fitted.filter(({ values }) => values?.length))
  const dropped = named(fitted.filter(({ values }) => !values?.length))
  if (shortened) lines.push(t('tagging.warning.shortened', { fields: shortened }))
  if (dropped) lines.push(t('tagging.warning.dropped', { fields: dropped }))
  return {
    title: t(warnings.length ? 'tagging.warning.title' : 'tagging.warning.fittedTitle'),
    lines,
    confirm: t('tagging.warning.confirm'),
    cancel: t('common.cancel'),
  }
}

/** Saves after asking about albums that would fall apart or become one,
 * and about values a file's format cannot hold.
 * `started` is called once nothing more is asked. False when it was called
 * off, null when the save is no longer followed; rejects when it is
 * refused. */
export async function saveTagsAsking(
  request: TagSaveRequest,
  target: TagTarget,
  options: {
    ask: (question: Question) => Promise<boolean>
    /** False once the dialog was closed: nothing starts after that, but what
     * waits for its turn goes on, and asks in a notice. */
    wanted: () => boolean
    started: () => void
    /** The album's songs nothing is written into, by name. */
    staying?: readonly string[]
    t: Translate
  },
): Promise<TagChange | null | false> {
  const confirmed = new Set<TagWarningKind>()
  // Again when the library finds more to ask than the preview did: another
  // change may have come in between.
  for (let attempt = 1; ; attempt += 1) {
    let found: Awaited<ReturnType<typeof previewTags>>
    try {
      found = await previewTags(request)
    } catch (error) {
      if (attempt > 1 && !options.wanted()) useTaggingStore().reportRefused(request.name, error)
      throw error
    }
    const { warnings, fitted } = found
    if (!options.wanted()) {
      if (attempt > 1) {
        const { lines } = question(warnings, fitted, options.staying ?? [], options.t)
        useTaggingStore().saveAfterAsking(request, target, lines)
      }
      return false
    }
    if (warnings.length || fitted.length) {
      const asked = question(warnings, fitted, options.staying ?? [], options.t)
      if (!(await options.ask(asked))) return false
    }
    warnings.forEach(({ kind }) => confirmed.add(kind))
    options.started()
    try {
      return await useTaggingStore().save({ ...request, confirm: [...confirmed] }, target)
    } catch (error) {
      if (isCalledOff(error)) return false
      if (ownLibraryErrorKey(error) === 'confirm' && attempt === 1) continue
      if (!options.wanted()) useTaggingStore().reportRefused(request.name, error)
      throw error
    }
  }
}
