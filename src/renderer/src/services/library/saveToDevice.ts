import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useTakeInStore } from '@/stores/takeIn'
import { downloadUrl, prepareDownload, type DownloadTarget } from '@/services/connect/downloads'
import { EXTERNAL_ID_PREFIX } from '@/services/connect/externalSource'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { openDownload } from '@/services/download'
import { serverOf } from '@/services/serverIds'

/** Refusals worded in the app; anything else is shown as it came. */
const REFUSALS = [
  'downloads_not_allowed',
  'unknown_server',
  'nothing_found',
  'server_unreadable',
  'too_many_songs',
]

/** A large artist takes a while to look up, and until then the browser shows
 * nothing. */
const SAY_SO_AFTER_MS = 800

/** Whether every one of these items is on a server that hands this account
 * its files. */
export function canSaveToDevice(ids: readonly string[]): boolean {
  const { sources } = useTakeInStore()
  return (
    ids.length > 0 &&
    ids.every((id) => !id.startsWith(EXTERNAL_ID_PREFIX) && sources[serverOf(id)] === true)
  )
}

/** Hands the music to the browser's own download: one song as its file,
 * several as a ZIP. */
export async function saveToDevice(target: DownloadTarget): Promise<void> {
  const t = i18n.global.t
  const slow = setTimeout(
    () => emitter.emit('toast', ['information', t('library.saveToDevice.preparing'), target.name]),
    SAY_SO_AFTER_MS,
  )
  try {
    openDownload(downloadUrl(await prepareDownload(target)))
  } catch (error) {
    const key = ownLibraryErrorKey(error)
    emitter.emit('toast', [
      'error',
      t('library.saveToDevice.failed'),
      key && REFUSALS.includes(key) ? t(`library.takeIn.refused.${key}`) : String(error),
    ])
  } finally {
    clearTimeout(slow)
  }
}
