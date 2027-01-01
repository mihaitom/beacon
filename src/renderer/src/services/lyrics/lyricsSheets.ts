/** Which lyrics sheet the account sees for a song (connect's
 * core/lyrics_sheets.py), so every device shows the same one. Asked per
 * song as it is shown: unlike the timing corrections there is one for
 * nearly every song ever played. */

import { fetchConnect } from '@/services/connect/http'
import { accountOffsetTaker } from '@/services/lyrics/lyricsOffsets'

export interface SheetRef {
  source: string
  id: string
}

export interface AccountSheet extends SheetRef {
  /** Chosen by hand, which nothing found by itself replaces. */
  picked: boolean
}

/** Null when the account has none yet, undefined when connect could not say.
 * The timing correction comes with it and is stored (lyricsOffsets.ts): one
 * without the other runs off the music. */
export async function fetchAccountSheet(songId: string): Promise<AccountSheet | null | undefined> {
  const takeOffset = accountOffsetTaker(songId)
  try {
    const params = new URLSearchParams({ song_id: songId })
    const answer = await fetchConnect<{
      sheet: AccountSheet | null
      offset?: number | null
      offset_sheet?: SheetRef | null
    }>(`/lyrics-sheets?${params}`)
    takeOffset(answer.offset, answer.offset_sheet)
    return answer.sheet
  } catch (error) {
    console.error('[lyrics] Failed to ask for the account’s sheet:', error)
    return undefined
  }
}

/** Answers with the sheet that stands from now on: one found by itself
 * gives way to what another device reported first, unless that is the very
 * one it comes `insteadOf`. */
export async function reportSheet(
  songId: string,
  sheet: AccountSheet,
  insteadOf?: SheetRef,
): Promise<AccountSheet | null | undefined> {
  try {
    const answer = await fetchConnect<{ sheet: AccountSheet | null }>('/lyrics-sheets', {
      method: 'PUT',
      body: { song_id: songId, ...sheet, ...(insteadOf && { instead_of: insteadOf }) },
    })
    return answer.sheet
  } catch (error) {
    console.error('[lyrics] Failed to save the sheet to the account:', error)
    return undefined
  }
}
