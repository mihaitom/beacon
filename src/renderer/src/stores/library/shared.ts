/** Module-level state the library store's action groups share. */
import type { LibraryCacheField } from '@/services/library/libraryCache'

/** The lists that exist once per server. Which of them have been asked for
 * at all, so that a server linked later brings the same ones. */
export const wantedFields = new Set<LibraryCacheField>()
/** A linked server's lists on their way, and those that have arrived (by
 * fieldKey()). A failed one is neither, and tried again on the next visit. */
export const linkedLoads = new Map<string, { shown: Promise<void>; done: Promise<void> }>()
export const linkedLoaded = new Set<string>()
/** Whatever currently needs every linked server's catalogue in memory, the
 * ones switched off included (see holdCatalogue()). */
export const catalogueHolds = new Set<symbol>()
