import { i18n } from '@/i18n'
import type { AccessKind } from '@/services/loginAccess'

export type ConnectionOptionName = 'internal' | 'access' | 'certificate'

/** One row of ConnectionOptions.vue. */
export interface ConnectionOption {
  name: ConnectionOptionName
  icon: string
  title: string
  /** What it is for, or why it cannot be set here. Shown until it is. */
  purpose: string
  value: string
  unavailable: boolean
}

export function accessKindOptions(): { title: string; value: AccessKind }[] {
  const { t } = i18n.global
  return [
    { title: t('auth.accessNone'), value: 'none' },
    { title: t('auth.accessBasic'), value: 'basic' },
    { title: t('auth.accessCloudflare'), value: 'cloudflare' },
    { title: t('auth.accessHeaders'), value: 'headers' },
  ]
}

/** `possible`: whether this page may send secrets, see canSendAccess(). */
export function accessOption(kind: AccessKind, possible: boolean): ConnectionOption {
  const { t } = i18n.global
  const chosen = accessKindOptions().find(({ value }) => value === kind)
  return {
    name: 'access',
    icon: 'mdi-shield-account-outline',
    title: t('auth.access'),
    purpose: t(possible ? 'auth.accessFor' : 'auth.accessNeedsHttps'),
    value: kind === 'none' ? '' : (chosen?.title ?? ''),
    unavailable: !possible,
  }
}

export function certificateOption(files: readonly File[], possible: boolean): ConnectionOption {
  const { t } = i18n.global
  return {
    name: 'certificate',
    icon: 'mdi-certificate-outline',
    title: t('auth.certificate'),
    purpose: t(possible ? 'auth.certificateFor' : 'auth.accessNeedsHttps'),
    value: files.map((file) => file.name).join(', '),
    unavailable: !possible,
  }
}
