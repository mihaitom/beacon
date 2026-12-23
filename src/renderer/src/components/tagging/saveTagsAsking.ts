import type { Question } from '@/components/AskDialog.vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  previewTags,
  type TagChange,
  type TagSaveRequest,
  type TagTarget,
  type TagWarning,
  type TagWarningKind,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'

type Translate = (key: string, named?: Record<string, unknown>) => string

function question(warnings: readonly TagWarning[], t: Translate): Question {
  return {
    title: t('tagging.warning.title'),
    lines: warnings.map(({ kind, album }) => t(`tagging.warning.${kind}`, { album })),
    confirm: t('tagging.warning.confirm'),
    cancel: t('common.cancel'),
  }
}

/** Saves after asking about albums that would fall apart or become one.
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
    const { warnings } = await previewTags(request)
    if (!options.wanted()) return false
    if (warnings.length && !(await options.ask(question(warnings, options.t)))) return false
    warnings.forEach(({ kind }) => confirmed.add(kind))
    options.started()
    try {
      return await useTaggingStore().save({ ...request, confirm: [...confirmed] }, target)
    } catch (error) {
      if (ownLibraryErrorKey(error) !== 'confirm' || attempt > 1) throw error
    }
  }
}
