import type { LyricLine } from '@/services/lyrics/parseLrc'
import { plainLine } from './lyricChorus'
import { drawingFor, songDrawings, type Strokes } from './lyricDrawings'
import { bareTitle } from './lyricTitle'
import { WITHOUT_SPACES, lettersOnly, wordsOf } from './lyricWords'

/** What sets a line apart when it is lettered (lyricLettering.ts), planned
 * over the whole song so that nothing comes too often. */
export interface LineLook {
  drawings: ReadonlySet<Strokes>
  /** The word written in the accent colour, by its place in the line. */
  coloured: number | null
  /** How many times the line was sung just before: each is lettered anew. */
  take: number
}

// Sung lines until there is a coloured word again, and until the same one is.
const COLOUR_AGAIN_AFTER = 8
const SAME_WORD_AGAIN_AFTER = 16
// Sung lines back to which one counts as being repeated. Further back it is a
// chorus returning, which should look as it did.
const REPEATED_WITHIN = 4

// Words a title is full of too, but that no song is about. In the languages
// the app speaks, as lettersOnly leaves them.
const FILLERS = new Set(
  (
    'the and but for nor not you your yours youre youve youll she her hers his him its our ours they them their this that these those ' +
    'with without from into onto out off over under about like just what when where who why how all any some one ' +
    'are was were been being have has had having does did done dont doesnt didnt cant wont aint isnt can could will would should ' +
    'ive ill gonna wanna gotta got get let lets make made more too than then there here now ' +
    'der die das den dem des ein eine einen einem einer und oder aber nicht kein keine ich mich mir dich dir sie ihn ihm ihr wir uns euch ' +
    'mein meine meinen dein deine deinen sein seine ist sind bin bist war hat hab habe haben wie was wer wenn weil dass mit von vom zum zur ' +
    'für auf aus bei nach über unter durch ohne noch nur auch schon mal so ' +
    'los las una uno unos unas del que qué con sin por para pero como cómo más muy esta este esto está eres soy tus sus nos ' +
    'les des une est pas que qui quoi dans sur pour avec sans mais comme plus tout tous mon mes ton tes son ses nous vous elle ils elles suis ' +
    'gli dei della delle dello nel nella che chi non per tra come più sono sei mia mio tua tuo suo sua noi voi questo questa'
  ).split(' '),
)

function saysSomething(word: string): boolean {
  return word.length >= (WITHOUT_SPACES.test(word) ? 2 : 3) && !FILLERS.has(word)
}

/** The word a line is about: one of the song's title, or one there is a
 * drawing for; null for most lines. */
function keyword(words: string[], named: ReadonlySet<string>): number | null {
  const inTitle = words.findIndex((word) => named.has(lettersOnly(word)))
  const at = inTitle >= 0 ? inTitle : words.findIndex((word) => drawingFor(word) !== null)
  return at >= 0 ? at : null
}

const planned = new WeakMap<readonly LyricLine[], { title: string; looks: LineLook[] }>()

/** The look of each line of a song. */
export function songLooks(lines: readonly LyricLine[], title: string): LineLook[] {
  const before = planned.get(lines)
  if (before?.title === title) return before.looks
  const named = new Set(wordsOf(bareTitle(title)).map(lettersOnly).filter(saysSomething))
  const drawings = songDrawings(lines)
  const lastSung = new Map<string, { at: number; take: number }>()
  const lastColoured = new Map<string, number>()
  let anyColoured = -Infinity
  let drewBefore = false
  let sung = 0
  const looks = lines.map(({ text }, i): LineLook => {
    const look: LineLook = { drawings: drawings[i]!, coloured: null, take: 0 }
    if (!text) return look
    sung++
    const plain = plainLine(text)
    const last = lastSung.get(plain)
    if (last && sung - last.at <= REPEATED_WITHIN) look.take = last.take + 1
    lastSung.set(plain, { at: sung, take: look.take })

    const draws = look.drawings.size > 0
    if (!draws && !drewBefore && sung - anyColoured >= COLOUR_AGAIN_AFTER) {
      const words = wordsOf(text)
      const at = keyword(words, named)
      const word = at === null ? '' : lettersOnly(words[at]!)
      if (word && sung - (lastColoured.get(word) ?? -Infinity) >= SAME_WORD_AGAIN_AFTER) {
        look.coloured = at
        lastColoured.set(word, sung)
        anyColoured = sung
      }
    }
    drewBefore = draws
    return look
  })
  planned.set(lines, { title, looks })
  return looks
}
