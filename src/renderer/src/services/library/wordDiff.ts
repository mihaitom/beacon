export interface DiffPart {
  text: string
  kind: 'same' | 'gone' | 'new'
}

/** Longer texts are shown whole: comparing is quadratic, and nobody reads
 * a comment word by word. */
const WORDS_MAX = 60

/** What changed from one text to the other, word by word. A word that only
 * changed its case is just the new one: struck out beside itself it says
 * nothing. With `every` the old one is there too, for showing the texts
 * apart. */
export function wordDiff(before: string, after: string, every = false): DiffPart[] {
  const a = before.split(/\s+/).filter(Boolean)
  const b = after.split(/\s+/).filter(Boolean)
  if (a.length > WORDS_MAX || b.length > WORDS_MAX) {
    return [
      { text: before, kind: 'gone' },
      { text: after, kind: 'new' },
    ]
  }
  // The longest run of words both have, from each pair of places on.
  const common = Array.from({ length: a.length + 1 }, () =>
    Array.from({ length: b.length + 1 }, () => 0),
  )
  for (let i = a.length - 1; i >= 0; i -= 1) {
    for (let j = b.length - 1; j >= 0; j -= 1) {
      common[i]![j] =
        a[i] === b[j]
          ? common[i + 1]![j + 1]! + 1
          : Math.max(common[i + 1]![j]!, common[i]![j + 1]!)
    }
  }

  const parts: DiffPart[] = []
  let gone: string[] = []
  let added: string[] = []
  const add = (words: string[], kind: DiffPart['kind']): void => {
    const last = parts.at(-1)
    if (!words.length) return
    if (last?.kind === kind) last.text += ` ${words.join(' ')}`
    else parts.push({ text: words.join(' '), kind })
  }
  const flush = (): void => {
    const lower = (words: string[]): string => words.join(' ').toLowerCase()
    if (every || lower(gone) !== lower(added)) add(gone, 'gone')
    add(added, 'new')
    gone = []
    added = []
  }
  let i = 0
  let j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      flush()
      add([a[i]!], 'same')
      i += 1
      j += 1
    } else if (j >= b.length || (i < a.length && common[i + 1]![j]! >= common[i]![j + 1]!)) {
      gone.push(a[i]!)
      i += 1
    } else {
      added.push(b[j]!)
      j += 1
    }
  }
  flush()
  return parts
}
