/** Which lyrics sheet the account sees for a song (connect's
 * core/lyrics_sheets.py), so every device shows the same one. Asked per
 * song as it is shown: unlike the timing corrections there is one for
 * nearly every song ever played. */

import { fetchConnect } from '@/services/connect/http'

export interface AccountSheet {
  source: string
  id: string
  /** Chosen by hand, which nothing found by itself replaces. */
  picked: boolean
}

/** Null when the account has none yet, undefined when connect could not say. */
export async function fetchAccountSheet(songId: string): Promise<AccountSheet | null | undefined> {
  try {
    const params = new URLSearchParams({ song_id: songId })
    const answer = await fetchConnect<{ sheet: AccountSheet | null }>(`/lyrics-sheets?${params}`)
    return answer.sheet
  } catch (error) {
    console.error('[lyrics] Failed to ask for the account’s sheet:', error)
    return undefined
  }
}

/** Answers with the sheet that stands from now on: one found by itself
 * gives way to what another device reported first. */
export async function reportSheet(
  songId: string,
  sheet: AccountSheet,
): Promise<AccountSheet | null | undefined> {
  try {
    const answer = await fetchConnect<{ sheet: AccountSheet | null }>('/lyrics-sheets', {
      method: 'PUT',
      body: { song_id: songId, ...sheet },
    })
    return answer.sheet
  } catch (error) {
    console.error('[lyrics] Failed to save the sheet to the account:', error)
    return undefined
  }
}
