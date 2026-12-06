import { emitter } from '@/emitter'
import { i18n } from '@/i18n'

/** Copies `text`, and says why when it can't: browsers only offer the
 * clipboard over https and on localhost, so a Beacon opened over plain http
 * by its network address has none. Resolves true once copied. */
export async function copyToClipboard(text: string): Promise<boolean> {
  if (!navigator.clipboard) {
    emitter.emit('toast', {
      level: 'information',
      title: i18n.global.t('common.copyUnavailable'),
      message: i18n.global.t('common.copyNeedsHttps'),
    })
    return false
  }
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch (error) {
    console.error('[clipboard] Failed to copy:', error)
    return false
  }
}
