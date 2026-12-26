import { defineStore } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { startRename, type RenameTarget } from '@/services/connect/filePaths'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import {
  describeTagError,
  describeTagRefusal,
  followTagChange,
  saveTags,
  undoTagChange,
  type TagChange,
  type TagSaveRequest,
  type TagTarget,
  type TagWarningKind,
} from '@/services/connect/tagging'
import { useLibraryStore } from './library'
import { isCalledOff, useTurnsStore } from './turns'

const ALL_WARNINGS: TagWarningKind[] = ['split', 'merge']

/** Undoing is offered for longer than a notice is usually up: the result
 * is looked at first. */
const UNDO_OFFER_MS = 20_000

function t(key: string, named: Record<string, unknown> = {}): string {
  return i18n.global.t(key, named)
}

function counted(key: string, n: number): string {
  return i18n.global.t(key, { n: i18n.global.n(n) }, n)
}

/** A change being written. */
export interface RunningTagChange {
  id: string
  name: string
  done: number
  total: number
}

// Outside the state: what stops the asking is no business of a component.
const following = new Set<AbortController>()

/**
 * Saving tags, renaming files and taking either back
 * (docs/plans/tagging.md).
 *
 * A save runs in the library whether or not anybody watches, so it is
 * followed here and not by the dialog it was started from: closing that
 * must not cost the lists their update or the user the word on how it went.
 */
export const useTaggingStore = defineStore('tagging', {
  state: () => ({
    /** Those followed, the first begun first: the library writes one at a
     * time, but the next can begin before the end of one is known here. */
    changes: [] as RunningTagChange[],
  }),

  getters: {
    running: ({ changes }): RunningTagChange | null => changes[0] ?? null,
  },

  actions: {
    /** Starts a save and follows it. Rejects when it is refused, before
     * anything was written; null when it is no longer followed. `quiet`:
     * one of several, and who starts them tells the rest of the app, and
     * tries again itself when it is refused as busy. `turn`: see newTurn(). */
    async save(
      request: TagSaveRequest,
      target: TagTarget,
      { quiet = false, turn: key }: { quiet?: boolean; turn?: number } = {},
    ): Promise<TagChange | null> {
      const { id } = quiet
        ? await saveTags(request)
        : await useTurnsStore().take(request.name, (turn) => saveTags(request, turn), { key })
      return this.follow(id, request.name, target, quiet)
    },

    /** Starts moving files to where the library's pattern puts them, and
     * follows it as a save. */
    async rename(
      request: RenameTarget & { name: string; token: string },
      started: () => void = () => {},
      options: { signal?: AbortSignal; key?: number } = {},
    ): Promise<TagChange | null> {
      const { id } = await useTurnsStore().take(
        request.name,
        (turn) => startRename(request, turn),
        options,
      )
      started()
      return this.follow(id, request.name, { albums: request.albums })
    },

    /** Takes a change back, or an undo. Rejects when refused. Which songs
     * it reaches is not known here, hence the empty target. */
    async undo(
      change: { id: string; name: string },
      options: { confirmed?: boolean; target?: TagTarget } = {},
    ): Promise<TagChange | null> {
      const { id } = await useTurnsStore().take(change.name, (turn) =>
        undoTagChange(change.id, options.confirmed ? ALL_WARNINGS : [], turn),
      )
      return this.follow(id, change.name, options.target ?? {})
    },

    /** Undo from a notice, where a refusal can only be another notice. */
    async undoFromToast(
      change: { id: string; name: string },
      target: TagTarget,
      confirmed = false,
    ): Promise<void> {
      try {
        await this.undo(change, { confirmed, target })
      } catch (error) {
        if (isCalledOff(error)) return
        if (!confirmed && ownLibraryErrorKey(error) === 'confirm') {
          emitter.emit('toast', {
            level: 'information',
            title: t('tagging.undoRegroupsTitle'),
            message: t('tagging.undoRegroups'),
            timeoutMs: UNDO_OFFER_MS,
            action: {
              label: t('tagging.undoAnyway'),
              onClick: () => void this.undoFromToast(change, target, true),
            },
          })
          return
        }
        const why = isOutcomeUnknown(error) ? t('tagging.noAnswer') : describeTagError(error, t)
        emitter.emit('toast', ['error', change.name, why])
      }
    },

    /** A save sent off that may be made or not. */
    reportUnknown(name: string): void {
      emitter.emit('toast', ['error', name, t('tagging.noAnswer')])
    },

    /** For whoever closed what they asked in. */
    reportRefused(name: string, error: unknown): void {
      emitter.emit('toast', ['error', t('tagging.notSaved', { name }), describeTagError(error, t)])
    },

    async follow(
      id: string,
      name: string,
      target: TagTarget,
      quiet = false,
    ): Promise<TagChange | null> {
      const mine = new AbortController()
      following.add(mine)
      this.changes.push({ id, name, done: 0, total: 0 })
      let change: TagChange | null = null
      try {
        change = await followTagChange(id, {
          signal: mine.signal,
          onProgress: ({ done, total }) => {
            const one = this.changes.find((change) => change.id === id)
            if (one) Object.assign(one, { done, total })
          },
        })
      } catch (error) {
        console.error('[tagging] lost track of a change:', error)
        emitter.emit('toast', ['error', name, t('tagging.lostTrack')])
      } finally {
        following.delete(mine)
        this.changes = this.changes.filter((change) => change.id !== id)
      }
      if (mine.signal.aborted) return null
      if (quiet) return change
      // Also when it failed or was lost: files may have been written by then.
      this.refresh(target)
      if (change) this.report(change, target)
      return change
    },

    /** Everything showing the songs reads them again. */
    refresh(target: TagTarget): void {
      const library = useLibraryStore()
      // reloadAfterScan() empties these only after its first await, by
      // which time a page answering the event has read the old album.
      library.albumCache = {}
      library.artistCache = {}
      emitter.emit('tagsChanged', { songs: target.songs ?? [], albums: target.albums ?? [] })
      void library.reloadAfterScan()
    },

    report(change: TagChange, target: TagTarget): void {
      const why = change.error ? describeTagRefusal(change.error, change.detail ?? '', t) : ''
      // Moved files are worded apart: nothing in them was written.
      const words = change.what === 'paths' ? 'tagging.rename' : 'tagging'
      if (change.state === 'failed') {
        emitter.emit('toast', ['error', t(`${words}.notSaved`, { name: change.name }), why])
        return
      }
      const undo = change.kind === 'undo'
      const { skipped } = change
      const messages = [counted(`${words}.filesWritten`, change.done)]
      if (skipped) messages.push(counted(`${words}.filesSkipped`, skipped))
      if (why) messages.push(t(`${words}.partial`, { why }))
      emitter.emit('toast', {
        level: change.state === 'partial' ? 'information' : 'success',
        title: t(undo ? 'tagging.undone' : `${words}.saved`, { name: change.name }),
        message: messages.join(' '),
        ...(change.undoable && !undo
          ? {
              timeoutMs: UNDO_OFFER_MS,
              action: {
                label: t('common.undo'),
                onClick: () => void this.undoFromToast(change, target),
              },
            }
          : {}),
      })
    },

    /** The library goes on writing; nobody here is left to be told. */
    resetForLogout(): void {
      following.forEach((one) => one.abort())
      following.clear()
      this.changes = []
    },
  },
})
