import { fetchEditionCover } from '@/services/connect/tagging'

/** A browser opens about six connections to a host, and archive.org can
 * take seconds: a list of editions must leave most of them to playback and
 * to saving. */
const AT_ONCE = 2

let running = 0
const waiting: (() => void)[] = []

/** An edition's small cover, once it is its turn. Rejects when aborted,
 * without asking for it if its turn had not come. */
export async function editionCover(release: string, signal: AbortSignal): Promise<string> {
  // Whoever ends hands its place on, so the count stays the same.
  if (running >= AT_ONCE) await new Promise<void>((resolve) => waiting.push(resolve))
  else running += 1
  try {
    signal.throwIfAborted()
    return await fetchEditionCover(release, signal)
  } finally {
    const next = waiting.shift()
    if (next) next()
    else running -= 1
  }
}
