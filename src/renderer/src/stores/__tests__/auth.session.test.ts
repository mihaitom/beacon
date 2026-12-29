import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '../auth'
import { useConnectStore } from '../connect'
import { useTurnsStore } from '../turns'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { usePlaybackStore } from '../playback'
import { getHealth, postConfig, postSignOut } from '@/services/connect/config'
import { ConnectApiError } from '@/services/connect/http'
import { internalAddressOf } from '@/services/internalAddresses'
import { signInToOwnLibrary, signOutOfOwnLibrary } from '@/services/connect/ownLibrary'
import md5 from 'blueimp-md5'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Song } from '@/types/library'

vi.mock('@/services/connect/config', () => ({
  postConfig: vi.fn().mockResolvedValue({ status: 'ok', session: 'key-1' }),
  getHealth: vi.fn(),
  postSignOut: vi.fn(),
}))
vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn(() => ({ stop: vi.fn() })) }))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  signInToOwnLibrary: vi.fn().mockResolvedValue(null),
  signOutOfOwnLibrary: vi.fn().mockResolvedValue({}),
}))

const STORAGE_KEY = 'beacon.auth'

/** In the web build (no window.api) the store's secure storage falls back
 * to plain localStorage, which is what these tests write to. */
function storeCredentials(overrides: Record<string, unknown> = {}): void {
  localStorage.setItem(
    STORAGE_KEY,
    JSON.stringify({
      serverUrl: 'https://music.example',
      username: 'thomas',
      password: 'secret',
      credential: 'stored-credential',
      serverType: 'subsonic',
      userId: '',
      machineIdentifier: '',
      ...overrides,
    }),
  )
}

function stubAdminLookup(): void {
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    isAdmin: vi.fn().mockResolvedValue(false),
  } as unknown as SubsonicClient)
}

describe('auth session handling', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    vi.restoreAllMocks()
    vi.mocked(postConfig).mockResolvedValue({ status: 'ok', session: 'key-1' })
    vi.mocked(signInToOwnLibrary).mockResolvedValue(null)
    vi.mocked(signOutOfOwnLibrary).mockResolvedValue({})
    vi.mocked(postSignOut).mockResolvedValue()
    vi.mocked(getHealth).mockResolvedValue({
      ffmpeg: true,
      navidrome_configured: true,
    } as Awaited<ReturnType<typeof getHealth>>)
  })

  describe('restore', () => {
    it('replays the credential that was issued, rather than deriving a new one', async () => {
      // Jellyfin's AccessToken cannot be rebuilt from a stored password at
      // all — re-deriving here would silently break every Jellyfin restore.
      const auth = useAuthStore()
      stubAdminLookup()
      storeCredentials({ serverType: 'jellyfin', credential: 'jellyfin-access-token' })

      await expect(auth.restore()).resolves.toBe(true)

      expect(auth.credential).toBe('jellyfin-access-token')
      expect(postConfig).toHaveBeenCalledWith(
        expect.objectContaining({ credential: 'jellyfin-access-token', server_type: 'jellyfin' }),
      )
    })

    it('treats an entry saved before server types existed as Subsonic', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      storeCredentials({ serverType: undefined, credential: '' })

      await auth.restore()

      expect(auth.serverType).toBe('subsonic')
      // Nothing was stored to replay, so a fresh credential is built.
      expect(auth.credential).not.toBe('')
    })

    it('reports a failed silent restore instead of throwing at the router guard', async () => {
      const auth = useAuthStore()
      vi.spyOn(console, 'error').mockImplementation(() => {})
      storeCredentials()
      vi.mocked(postConfig).mockRejectedValue(new Error('Media server rejected the credential'))

      await expect(auth.restore()).resolves.toBe(false)

      expect(auth.authenticated).toBe(false)
      expect(auth.loginError).toBe('Media server rejected the credential')
    })

    it('has nothing to restore when nothing was ever stored', async () => {
      const auth = useAuthStore()

      await expect(auth.restore()).resolves.toBe(false)
      expect(postConfig).not.toHaveBeenCalled()
    })
  })

  describe('readStored', () => {
    it('keeps the stored credentials after a transient read failure', async () => {
      // A keyring that is not ready yet is not proof the data is corrupt —
      // deleting here would turn a one-off glitch into a forced re-login.
      const auth = useAuthStore()
      vi.spyOn(console, 'error').mockImplementation(() => {})
      storeCredentials()
      const remove = vi.spyOn(Storage.prototype, 'removeItem')
      vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
        throw new Error('keyring unavailable')
      })

      await expect(auth.readStored()).resolves.toBeNull()

      expect(remove).not.toHaveBeenCalled()
    })

    it('drops an entry that is genuinely unreadable', async () => {
      const auth = useAuthStore()
      localStorage.setItem(STORAGE_KEY, '{not json')

      await expect(auth.readStored()).resolves.toBeNull()

      expect(localStorage.getItem(STORAGE_KEY)).toBeNull()
    })
  })

  describe('selectPlexServer', () => {
    it('hands connect the account token once, and never stores it', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      const server = {
        name: 'Plex',
        machine_identifier: 'machine-abc',
        url: 'http://10.0.0.5:32400',
        token: 'server-token',
      }

      await auth.selectPlexServer(server, 'alice', 'account-token')

      expect(postConfig).toHaveBeenCalledWith(
        expect.objectContaining({
          credential: 'server-token',
          plex_account_token: 'account-token',
        }),
      )
      expect(localStorage.getItem(STORAGE_KEY)).not.toContain('account-token')

      vi.mocked(postConfig).mockClear()
      await auth.restore()
      expect(postConfig).toHaveBeenCalledWith(
        expect.not.objectContaining({ plex_account_token: expect.anything() }),
      )
    })
  })

  describe('_authenticate', () => {
    it('refuses to run before there is anything to authenticate with', async () => {
      // A Remote-Control status poll racing ahead of restore() used to POST
      // /config with an empty URL on every cold boot.
      const auth = useAuthStore()
      auth.serverUrl = ''
      auth.credential = ''

      await expect(auth._authenticate()).rejects.toThrow()
      expect(postConfig).not.toHaveBeenCalled()
    })
  })

  describe('the session', () => {
    const form = { serverUrl: 'https://music.example', username: 'thomas', password: 'secret' }

    it('is what connect hands out, and is not kept on this device', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      await auth.login(form)
      expect(auth.sessionId).toBe('key-1')
      expect(localStorage.getItem(STORAGE_KEY)).not.toContain('key-1')
    })

    it('is asked for once by everybody who finds it gone', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      await auth.login(form)
      vi.mocked(postConfig).mockClear()
      await Promise.all([auth.signInAgain(), auth.signInAgain()])
      expect(postConfig).toHaveBeenCalledOnce()
      await auth.signInAgain()
      expect(postConfig).toHaveBeenCalledTimes(2)
    })

    it('stays gone for somebody who signed out meanwhile', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      await auth.login(form)
      let answer!: () => void
      vi.mocked(postConfig).mockReturnValueOnce(
        new Promise((resolve) => (answer = () => resolve({ status: 'ok', session: 'key-2' }))),
      )
      const again = auth.signInAgain()
      await auth.logout()
      answer()
      await expect(again).rejects.toThrow()
      expect(auth.sessionId).toBe('')
      expect(auth.authenticated).toBe(false)
    })
  })

  describe('access through a login page', () => {
    const form = { serverUrl: 'https://music.example', username: 'thomas', password: 'secret' }
    const access = { kind: 'basic' as const, username: 'me', password: 'app' }
    const failed = (reason: 'login_page' | 'certificate_required') =>
      new ConnectApiError(reason, { error: 'login_failed', reason, detail: '' })
    const loginPage = failed('login_page')
    const sent = (call = 0) => vi.mocked(postConfig).mock.calls[call]![0]

    beforeEach(() => {
      stubAdminLookup()
      vi.stubGlobal('isSecureContext', true)
    })
    afterEach(() => vi.unstubAllGlobals())

    it('keeps the password to itself while no login page is in the way', async () => {
      await useAuthStore().login(form)
      expect(sent()).not.toHaveProperty('password')
    })

    it("opens the account's certificate with the password too", async () => {
      vi.mocked(postConfig).mockRejectedValueOnce(failed('certificate_required'))
      await useAuthStore().login(form)
      expect(sent(1)).toMatchObject({ password: 'secret' })
    })

    it("opens the account's access with the password, and the next start with the key", async () => {
      vi.mocked(postConfig)
        .mockRejectedValueOnce(loginPage)
        .mockResolvedValue({ status: 'ok', session: 'key-1', access_key: 'key' })
      await useAuthStore().login(form)
      expect(sent(1)).toMatchObject({ password: 'secret' })

      setActivePinia(createPinia())
      stubAdminLookup()
      await useAuthStore().restore()
      expect(sent(2)).toMatchObject({ access_key: 'key' })
      expect(sent(2)).not.toHaveProperty('password')
    })

    it('never sends the password from an insecure page', async () => {
      vi.stubGlobal('isSecureContext', false)
      vi.mocked(postConfig).mockRejectedValue(loginPage)
      await expect(useAuthStore().login(form)).rejects.toThrow()
      expect(postConfig).toHaveBeenCalledTimes(1)
    })

    it('sends what was entered together with the password that seals it', async () => {
      await useAuthStore().login({ ...form, access })
      expect(sent()).toMatchObject({ access, password: 'secret' })
    })

    it('forgets the key on logout and on signing in to another server', async () => {
      const auth = useAuthStore()
      vi.mocked(postConfig).mockResolvedValueOnce({
        status: 'ok',
        session: 'key-1',
        access_key: 'key',
      })
      await auth.login({ ...form, access })
      await auth.login({ ...form, serverUrl: 'https://other.example' })
      expect(sent(1)).not.toHaveProperty('access_key')

      auth.accessKey = 'key'
      await auth.logout()
      expect(auth.accessKey).toBe('')
    })
  })

  describe('internal address', () => {
    const form = { serverUrl: 'https://music.example/', username: 'thomas', password: 'secret' }

    it('sends what the form says and remembers what connect made of it', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      vi.mocked(postConfig).mockResolvedValue({
        status: 'ok',
        session: 'key-1',
        internal_url: 'http://nd:4533',
      })

      await auth.login({ ...form, internalUrl: 'http://nd:4533/' })

      expect(postConfig).toHaveBeenCalledWith(
        expect.objectContaining({ internal_url: 'http://nd:4533/' }),
      )
      expect(internalAddressOf('https://music.example')).toBe('http://nd:4533')

      vi.mocked(postConfig).mockResolvedValue({ status: 'ok', session: 'key-1' })
      await auth.login({ ...form, internalUrl: '' })
      expect(postConfig).toHaveBeenLastCalledWith(expect.objectContaining({ internal_url: '' }))
      expect(internalAddressOf('https://music.example')).toBe('')
    })

    it('leaves the choice alone on a restart', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      storeCredentials()
      await auth.restore()
      expect(vi.mocked(postConfig).mock.calls[0]![0]).not.toHaveProperty('internal_url')
    })

    it.each([true, false, null])('takes the admin role (%s) from connect', async (role) => {
      const auth = useAuthStore()
      const isAdmin = vi.fn().mockResolvedValue(true)
      vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
        isAdmin,
      } as unknown as SubsonicClient)
      vi.mocked(getHealth).mockResolvedValue({ session_is_admin: role } as Awaited<
        ReturnType<typeof getHealth>
      >)

      await auth.login(form)

      expect(auth.isAdmin).toBe(role)
      expect(isAdmin).not.toHaveBeenCalled()
    })
  })

  describe('logout', () => {
    it('leaves nothing of the previous account behind', async () => {
      const auth = useAuthStore()
      const library = vi.spyOn(useLibraryStore(), 'resetForLogout').mockImplementation(() => {})
      const playback = vi.spyOn(usePlaybackStore(), 'resetForLogout').mockImplementation(() => {})
      const connect = vi.spyOn(useConnectStore(), 'resetForLogout').mockImplementation(() => {})
      storeCredentials()
      auth.authenticated = true
      auth.password = 'secret'
      auth.credential = 'stored-credential'
      auth.sessionId = 'session-abc'
      auth.userId = 'user-1'

      // While the key is still there to be named, and without waiting.
      let named = ''
      vi.mocked(postSignOut).mockImplementation(() => {
        named = auth.sessionId
        return new Promise(() => {})
      })

      await auth.logout()

      expect(named).toBe('session-abc')
      expect(localStorage.getItem(STORAGE_KEY)).toBeNull()
      expect(auth.authenticated).toBe(false)
      expect(auth.password).toBe('')
      expect(auth.credential).toBe('')
      expect(auth.sessionId).toBe('')
      expect(auth.userId).toBe('')
      // The other stores hold the queue, the library and the cast session —
      // all of it account-specific.
      expect(library).toHaveBeenCalledOnce()
      expect(playback).toHaveBeenCalledOnce()
      expect(connect).toHaveBeenCalledOnce()
    })
  })

  describe("Beacon's own library", () => {
    const form = { serverUrl: 'https://music.example', username: 'thomas', password: 'account-pw' }

    /** Whether a Subsonic credential was built from this password. */
    function builtFrom(credential: string, password: string): boolean {
      const query = new URLSearchParams(credential)
      return md5(password + query.get('s')) === query.get('t')
    }

    it('signs in with a password of its own and never keeps the account password', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      vi.mocked(signInToOwnLibrary).mockResolvedValue({
        username: 'Thomas',
        password: 'gen-pw',
        admin: true,
      })

      await auth.login(form)

      expect(signInToOwnLibrary).toHaveBeenCalledWith(
        expect.objectContaining({ url: 'https://music.example', password: 'account-pw' }),
      )
      expect(builtFrom(auth.credential, 'gen-pw')).toBe(true)
      expect(new URLSearchParams(auth.credential).get('u')).toBe('Thomas')
      expect(localStorage.getItem(STORAGE_KEY)).not.toContain('account-pw')
    })

    it('opens the access connect kept at the sign-in by its key', async () => {
      vi.stubGlobal('isSecureContext', true)
      const auth = useAuthStore()
      stubAdminLookup()
      vi.mocked(signInToOwnLibrary).mockResolvedValue({
        username: 'Thomas',
        password: 'gen-pw',
        admin: true,
        access_key: 'key',
      })
      const access = { kind: 'basic' as const, username: 'me', password: 'app' }

      await auth.login({ ...form, access })

      expect(signInToOwnLibrary).toHaveBeenCalledWith(expect.objectContaining({ access }))
      const request = vi.mocked(postConfig).mock.lastCall![0]
      expect(request.access_key).toBe('key')
      expect(request).not.toHaveProperty('access')
      expect(request).not.toHaveProperty('password')
      vi.unstubAllGlobals()
    })

    it('takes the sign-in a setup already made, without signing in again', async () => {
      const auth = useAuthStore()
      stubAdminLookup()

      await auth.login({
        serverUrl: 'https://music.example',
        username: 'Thomas',
        password: '',
        signedIn: { username: 'Thomas', password: 'from-setup', admin: true },
      })

      expect(signInToOwnLibrary).not.toHaveBeenCalled()
      expect(builtFrom(auth.credential, 'from-setup')).toBe(true)
    })

    it('drops what was kept of a library set up anew under the same name', async () => {
      const auth = useAuthStore()
      stubAdminLookup()
      const signIn = (id: string) =>
        auth.login({
          ...form,
          username: 'Thomas',
          signedIn: { id, username: 'Thomas', password: 'gen-pw', admin: true },
        })
      const snapshotKey = 'beacon.playback::subsonic|https://music.example|Thomas'
      const keep = () => {
        localStorage.setItem(snapshotKey, '{"queue": [{"id": "old-song"}]}')
        usePlaybackStore().queue = [{ id: 'old-song' } as Song]
        useLibraryStore().albums = [{ id: 'old-album' } as Album]
        useLibraryFoldersStore().adopt(['2'])
      }
      await signIn('account-1')

      keep()
      await signIn('account-1')
      expect(localStorage.getItem(snapshotKey)).toContain('old-song')
      expect(usePlaybackStore().queue).toHaveLength(1)

      await signIn('account-2')
      expect(localStorage.getItem(snapshotKey)).toBeNull()
      expect(usePlaybackStore().queue).toEqual([])
      expect(useLibraryStore().albums).toEqual([])
      expect(useLibraryFoldersStore().selected).toEqual([])
    })

    it('signs in to any other server as before', async () => {
      const auth = useAuthStore()
      stubAdminLookup()

      await auth.login(form)

      expect(builtFrom(auth.credential, 'account-pw')).toBe(true)
    })

    it('calls off what waits in the library while the sign-in still holds', async () => {
      const auth = useAuthStore()
      for (const store of [useLibraryStore(), usePlaybackStore(), useConnectStore()])
        vi.spyOn(store as { resetForLogout: () => void }, 'resetForLogout').mockImplementation(
          () => {},
        )
      const order: string[] = []
      vi.spyOn(useTurnsStore(), 'resetForLogout').mockImplementation(async () => {
        await Promise.resolve()
        order.push('called off')
      })
      vi.mocked(signOutOfOwnLibrary).mockImplementation(async () => order.push('signed out'))
      storeCredentials()
      auth.health = { session_server_software: 'beacon' } as typeof auth.health
      await auth.logout()
      expect(order).toEqual(['called off', 'signed out'])
    })

    it("revokes the sign-in's password on logout, and logs out even when that fails", async () => {
      const auth = useAuthStore()
      vi.spyOn(useLibraryStore(), 'resetForLogout').mockImplementation(() => {})
      vi.spyOn(usePlaybackStore(), 'resetForLogout').mockImplementation(() => {})
      vi.spyOn(useConnectStore(), 'resetForLogout').mockImplementation(() => {})
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      auth.health = { session_server_software: 'navidrome' } as typeof auth.health
      await auth.logout()
      expect(signOutOfOwnLibrary).not.toHaveBeenCalled()

      storeCredentials()
      auth.health = { session_server_software: 'beacon' } as typeof auth.health
      vi.mocked(signOutOfOwnLibrary).mockRejectedValue(new Error('gone'))
      await auth.logout()

      expect(signOutOfOwnLibrary).toHaveBeenCalledOnce()
      expect(localStorage.getItem(STORAGE_KEY)).toBeNull()
    })
  })

  it('offers the smart playlist editor once connect says the server is Navidrome', () => {
    const auth = useAuthStore()
    auth.serverType = 'subsonic'
    expect(auth.capabilities.smartPlaylistEditor).toBe(false)

    auth.health = {
      ffmpeg: true,
      navidrome_configured: true,
      server_lock: null,
      session_server_type: 'subsonic',
      session_server_software: 'navidrome',
    }

    expect(auth.capabilities.smartPlaylistEditor).toBe(true)
  })
})
