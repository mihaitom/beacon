import type { Question } from '@/components/AskDialog.vue'
import type {
  AlbumLack,
  ReleaseCandidate,
  TagFile,
  TagSaveRequest,
} from '@/services/connect/tagging'

/** `partly`: some files were not written, and can be tried again. */
export interface Saved {
  state: 'saved'
  written: string[]
  say: string
  partly?: boolean
}

/** How saving ended. `failed`: nothing was written; `lost`: nobody knows,
 * so the files have to be read again after either. */
export type BenchOutcome = Saved | { state: 'failed' | 'lost' | 'called-off' }

export interface BenchSaving {
  /** Every song it is about, those that stay as they are too. */
  songs: string[]
  /** Those nothing is written into, by name. */
  staying: string[]
  ask: (question: Question) => Promise<boolean>
  /** False once the page was left: nothing starts after that. */
  wanted: () => boolean
  /** Nothing more is asked from here on. */
  started: () => void
  /** Shown while it waits, see newTurn(). */
  turn: number
}

/** Where the songs on the bench (TagBench.vue) come from, and what becomes
 * of them. */
export interface BenchSource {
  title: string
  saveLabel: string
  /** Songs nothing changes in are worth saving too. */
  unchangedToo: boolean
  /** They wait in the import folder: no server knows them yet. */
  waiting?: boolean
  /** The library they go to then. */
  library?: number
  /** Something the songs are saved with is being looked up. */
  busy?: boolean
  /** What saving does to so many songs. */
  willDo: (songs: number) => string
  read: () => Promise<TagFile[]>
  /** The same songs as they are after a save, to go on with. Without it
   * nothing can be changed any more then. */
  again?: (songs: string[]) => Promise<TagFile[]>
  /** The edition opened at first, where one was found before. */
  found?: () => ReleaseCandidate | null
  /** Whether it begins with values there are staying. */
  onlyMissing?: boolean
  /** The songs are to become one album: what makes them one replaces values
   * all the same. */
  joins?: boolean
  save: (request: TagSaveRequest, saving: BenchSaving) => Promise<BenchOutcome>
  /** After the page shows that it is saved. */
  saved?: () => Promise<void>
  /** What the album lacks in the library. */
  lacks?: AlbumLack[]
  /** Leaves it as it is, where that is still to be decided. */
  leave?: () => Promise<void>
  /** Goes back, where that takes more than the browser's own step. */
  back?: () => void
  /** Where back leads when there is nothing to go back to. */
  home: () => void
  /** An error in words, and its key. */
  describe: (error: unknown) => string
  refusal: (error: unknown) => string | null
}
