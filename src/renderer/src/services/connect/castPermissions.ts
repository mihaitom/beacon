import { fetchConnect } from './http'

export type CastPermissionMode = 'allowlist' | 'blocklist'

/** What applies from outside the home network, on top of the rule above:
 * the same as at home, only `outside_accounts`, only admins, or nobody. It
 * can only narrow the home rule. */
export type OutsideCastMode = 'same' | 'listed' | 'admins' | 'nobody'

/** The server-wide cast policy (see connect/core/cast_permissions.py and
 * docs/plans/cast-permissions.md).
 *
 * `mode` says what the listed accounts get: `allowlist` means they may
 * cast, `blocklist` means they may not. `default_allow` says what accounts
 * *not* on the list get, which is also what a brand-new account gets. With
 * no list and `default_allow` true, everyone may cast.
 *
 * `suggested_accounts` are the names to offer in the picker, and
 * `lists_users` says whether they are the server's full account list
 * (Jellyfin) or only the accounts that have signed in to this Beacon
 * (Navidrome, whose Subsonic API never lists its other users) — the UI
 * words itself differently for the two so a partial list is never mistaken
 * for the whole server.
 *
 * `home_networks` are networks the admin added to what counts as home (any
 * private address already does). `client_address`/`client_is_home` are the
 * admin's own address as connect sees it, and `proxy_untrusted` says a proxy
 * in front of Beacon is missing from TRUSTED_PROXIES, so every request looks
 * like it comes from home. */
export interface CastPermissionsUpdate {
  accounts: string[]
  mode: CastPermissionMode
  default_allow: boolean
  outside_mode: OutsideCastMode
  outside_accounts: string[]
  home_networks: string[]
}

export interface CastPermissionsSaved extends CastPermissionsUpdate {
  client_address: string
  client_is_home: boolean
  proxy_untrusted: boolean
}

export interface CastPermissions extends CastPermissionsSaved {
  suggested_accounts: string[]
  lists_users: boolean
}

export async function getCastPermissions(): Promise<CastPermissions> {
  return await fetchConnect<CastPermissions>('/cast-permissions')
}

export async function setCastPermissions(
  update: CastPermissionsUpdate,
): Promise<CastPermissionsSaved> {
  return await fetchConnect<CastPermissionsSaved>('/cast-permissions', {
    method: 'PUT',
    body: update,
  })
}
