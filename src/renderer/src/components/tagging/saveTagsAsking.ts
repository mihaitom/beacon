import type { Question } from '@/components/AskDialog.vue'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import {
  previewTags,
  tagFieldLabel,
  type TagChange,
  type TagFitted,
  type TagSaveRequest,
  type TagTarget,
  type TagWarning,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import { isCalledOff } from '@/stores/turns'

type Found = Awaited<ReturnType<typeof previewTags>>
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

/** Asks in a notice, the dialog being closed. What is answered is what was
 * shown: when yet more came up by the time it is saved, that is asked too. */
function askInNotice(
  request: TagSaveRequest,
  target: TagTarget,
  found: Found,
  staying: readonly string[],
  t: Translate,
): void {
  const { title, lines, confirm } = question(found.warnings, found.fitted, staying, t)
  const save = async (): Promise<void> => {
    const tagging = useTaggingStore()
    const agreed = found.warnings.map(({ kind }) => kind)
    try {
      await tagging.save({ ...request, confirm: agreed }, target)
      return
    } catch (error) {
      if (isCalledOff(error)) return
      if (isOutcomeUnknown(error)) return tagging.reportUnknown(request.name)
      if (ownLibraryErrorKey(error) !== 'confirm') return tagging.reportRefused(request.name, error)
    }
    try {
      askInNotice(request, target, await previewTags(request), staying, t)
    } catch (error) {
      tagging.reportRefused(request.name, error)
    }
  }
  emitter.emit('toast', {
    level: 'information',
    title,
    message: [request.name, ...lines].join(' · '),
    sticky: true,
    action: { label: confirm, onClick: () => void save() },
  })
}

/** Saves after asking about albums that would fall apart or become one,
 * and about values a file's format cannot hold.
 * `started` is called once nothing more is asked. False when it was called
 * off, null when it is not known how it went, which a notice says; rejects
 * when it is refused. */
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
    /** See newTurn(). */
    turn?: number
    t: Translate
  },
): Promise<TagChange | null | false> {
  // Again when the library finds more to ask than the preview did: another
  // change may have come in between.
  for (let attempt = 1; ; attempt += 1) {
    let found: Found
    try {
      found = await previewTags(request)
    } catch (error) {
      if (attempt > 1 && !options.wanted()) useTaggingStore().reportRefused(request.name, error)
      throw error
    }
    const { warnings, fitted } = found
    if (!options.wanted()) {
      if (attempt > 1) askInNotice(request, target, found, options.staying ?? [], options.t)
      return false
    }
    if (warnings.length || fitted.length) {
      const asked = question(warnings, fitted, options.staying ?? [], options.t)
      if (!(await options.ask(asked))) return false
    }
    const confirm = warnings.map(({ kind }) => kind)
    options.started()
    try {
      return await useTaggingStore().save({ ...request, confirm }, target, { turn: options.turn })
    } catch (error) {
      if (isCalledOff(error)) return false
      if (isOutcomeUnknown(error)) {
        useTaggingStore().reportUnknown(request.name)
        return null
      }
      if (ownLibraryErrorKey(error) === 'confirm' && attempt === 1) continue
      if (!options.wanted()) useTaggingStore().reportRefused(request.name, error)
      throw error
    }
  }
}
