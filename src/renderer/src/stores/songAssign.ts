import { defineStore } from 'pinia'
import { markRaw } from 'vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { assignSongs, type Assigned, type SongChoice } from '@/services/library/songAssigning'

/** Songs being given the tags of their albums, and how that went. */
export interface SongSave {
  saving: boolean
  stopping: boolean
  /** The library is busy with something else. */
  held: boolean
  /** The songs of the save under way, and how many are through. */
  writing: string[]
  done: number
  /** Also those of the saves before, as long as the page was not left. */
  written: string[]
  dropped: string[]
  failed: Assigned['failed']
  /** Of the save under way, or else the last one. */
  choices: Record<string, SongChoice>
}

// Outside the state: no business of a component.
const watched = new Set<string>()

function counted(key: string, n: number): string {
  return i18n.global.t(key, { n: i18n.global.n(n) }, n)
}

/** The saves of TagSongsView.vue, by the page: they go on when it is left,
 * and whoever comes back is to find them, to stop them or to see what failed. */
export const useSongAssignStore = defineStore('songAssign', {
  state: () => ({ saves: {} as Record<string, SongSave> }),

  actions: {
    watch(page: string): void {
      watched.add(page)
    },

    /** The page is left: what is through has been seen. */
    unwatch(page: string): void {
      watched.delete(page)
      if (!this.saves[page]?.saving) delete this.saves[page]
    },

    async save(page: string, what: Parameters<typeof assignSongs>[0]): Promise<void> {
      const before = this.saves[page]
      if (before?.saving) return
      const { written: earlier = [], dropped: gone = [] } = before ?? {}
      this.saves[page] = {
        saving: true,
        stopping: false,
        held: false,
        writing: what.files.map(({ id }) => id),
        done: 0,
        written: earlier,
        dropped: gone,
        failed: {},
        choices: what.choices,
      }
      const mine = this.saves[page]!
      const show = ({ written, dropped, failed }: Assigned): void => {
        mine.written = [...earlier, ...written]
        mine.dropped = [...gone, ...dropped]
        mine.failed = markRaw({ ...failed })
      }
      try {
        const assigned = await assignSongs(
          what,
          (done, so) => {
            mine.done = done
            show(so)
          },
          () => !mine.stopping,
          (held) => (mine.held = held),
        )
        show(assigned)
        if (this.saves[page] === mine && !watched.has(page)) this.report(assigned)
      } finally {
        mine.held = false
        mine.writing = []
        mine.saving = false
      }
    },

    /** After the album at hand. */
    stop(page: string): void {
      const save = this.saves[page]
      if (save) save.stopping = true
    },

    /** Nobody was there to see it. */
    report({ written, dropped, failed }: Assigned): void {
      const words = [
        ...(written.length ? [counted('tagging.single.saved', written.length)] : []),
        ...(dropped.length ? [counted('tagging.single.droppedN', dropped.length)] : []),
        ...(Object.keys(failed).length
          ? [counted('tools.sort.notWritten', Object.keys(failed).length)]
          : []),
      ]
      if (!words.length) return
      const level = !Object.keys(failed).length
        ? 'success'
        : written.length + dropped.length
          ? 'information'
          : 'error'
      emitter.emit('toast', [level, words[0]!, words.slice(1).join(' ')])
    },

    resetForLogout(): void {
      for (const save of Object.values(this.saves)) save.stopping = true
      this.saves = {}
      watched.clear()
    },
  },
})
