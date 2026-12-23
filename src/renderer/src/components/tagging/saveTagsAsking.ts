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

type Translate = (key: string, named?: Record<string, unknown>) => string

function question(
  warnings: readonly TagWarning[],
  fitted: readonly TagFitted[],
  t: Translate,
): Question {
  const lines = warnings.map(({ kind, album }) => t(`tagging.warning.${kind}`, { album }))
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
    /** False once the dialog was closed: nothing starts after that. */
    wanted: () => boolean
    started: () => void
    t: Translate
  },
): Promise<TagChange | null | false> {
  const confirmed = new Set<TagWarningKind>()
  // Again when the library finds more to ask than the preview did: another
  // change may have come in between.
  for (let attempt = 1; ; attempt += 1) {
    const { warnings, fitted } = await previewTags(request)
    if (!options.wanted()) return false
    if (warnings.length || fitted.length) {
      if (!(await options.ask(question(warnings, fitted, options.t)))) return false
    }
    warnings.forEach(({ kind }) => confirmed.add(kind))
    options.started()
    try {
      return await useTaggingStore().save({ ...request, confirm: [...confirmed] }, target)
    } catch (error) {
      if (ownLibraryErrorKey(error) !== 'confirm' || attempt > 1) throw error
    }
  }
}
