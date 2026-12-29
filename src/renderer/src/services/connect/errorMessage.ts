import { i18n } from '@/i18n'
import { ConnectApiError, ConnectUnreachableError } from './http'
import {
  isCastForbiddenError,
  isDeliveryFailedError,
  isLoginFailedError,
  type LoginFailedError,
} from './types'

/** What a failed cast should actually say to the person who tried it, and
 * the technical line that belongs under it.
 *
 * Everything the connect backend refuses used to reach the cast overlay's
 * alert as whatever text the underlying library happened to raise. `UPnP
 * Error 800 received:  from 10.2.2.112` is a real example: it names no
 * device the listener recognises, no action they could take, and not even
 * which of the two things they just did produced it.
 *
 * A classified failure (see connect/delivery/errors.py) becomes a real
 * sentence naming the speaker, with the raw text kept as `detail` rather
 * than dropped — a listener needs to know their speaker refused the
 * station, and whoever they ask about it needs to know it said 800.
 * Anything else is passed through as before, which is still the best
 * available text for it. */
export function connectErrorMessage(error: unknown): { message: string; detail: string | null } {
  if (error instanceof ConnectApiError && isDeliveryFailedError(error.body)) {
    const { reason, device, detail } = error.body
    return {
      message: i18n.global.t(`connect.deliveryFailed.${reason}`, { device }),
      detail,
    }
  }
  if (error instanceof ConnectApiError && isCastForbiddenError(error.body)) {
    const key = error.body.outside ? 'connect.castForbiddenOutside' : 'connect.castForbidden'
    return { message: i18n.global.t(key), detail: null }
  }
  return {
    message: error instanceof Error ? error.message : String(error),
    detail: null,
  }
}

/** The `detail` connect refused a request with, where that is a key. */
export function detailOf(error: unknown): unknown {
  if (!(error instanceof ConnectApiError)) return undefined
  return (error.body as { detail?: unknown } | null)?.detail
}

/** Why the address signed in with turned the login away, if connect said so. */
export function loginFailureReason(error: unknown): LoginFailedError['reason'] | null {
  if (!(error instanceof ConnectApiError) || !isLoginFailedError(error.body)) return null
  return error.body.address === 'internal' ? null : error.body.reason
}

/** What the login screen says about a failed sign-in. A server too busy to
 * answer used to read exactly like a wrong password; connect now says which
 * it was (see connect/media/login_errors.py). */
export function loginErrorMessage(error: unknown): string {
  if (error instanceof ConnectUnreachableError) {
    return i18n.global.t('auth.loginFailed.connectUnreachable')
  }
  if (error instanceof ConnectApiError && isLoginFailedError(error.body)) {
    const message = i18n.global.t(`auth.loginFailed.${error.body.reason}`)
    return error.body.address === 'internal'
      ? i18n.global.t('auth.internalUrlFailed', { message })
      : message
  }
  return error instanceof Error ? error.message : String(error)
}
