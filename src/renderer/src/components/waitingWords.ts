import type { Waiting } from '@/services/connect/patiently'
import { useTurnsStore } from '@/stores/turns'

type Words = {
  $t: (key: string, named?: Record<string, unknown>, plural?: number) => string
  $n: (value: number) => string
}

/** What an action waits for, how far that is, and who goes first. */
export function waitingWords({ for: what, done, total, ahead }: Waiting, i18n: Words): string {
  const { $t, $n } = i18n
  const words = [$t(`turns.for.${what}`)]
  if (total) words.push($t('turns.progress', { done: $n(done), total: $n(total) }))
  if (ahead) words.push($t('turns.ahead', { n: $n(ahead) }, ahead))
  return words.join(' · ')
}

/** The same for one action (newTurn()), '' when it does not wait. */
export function waitingFor(turn: number, i18n: Words): string {
  const action = useTurnsStore().actions.find((one) => one.key === turn)
  return action ? waitingWords(action.waiting, i18n) : ''
}
