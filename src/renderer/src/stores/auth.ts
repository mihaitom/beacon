import { defineStore } from 'pinia'
import { buildSubsonicCredential } from '@/services/subsonic/client'
import { postConfig, getHealth, postSignOut } from '@/services/connect/config'
import {
  signInName,
  signInToOwnLibrary,
  signOutOfOwnLibrary,
  type OwnLibrarySignIn,
} from '@/services/connect/ownLibrary'
import { forgetReplacedLibrary } from '@/services/ownLibraryAccount'
import { useAudioMuseStore } from './audiomuse'
import { loginErrorMessage, loginFailureReason } from '@/services/connect/errorMessage'
import { rememberInternalAddress } from '@/services/internalAddresses'
import { canSendAccess } from '@/services/loginAccess'
import {
  postJellyfinLogin,
  postJellyfinQuickConnectInitiate,
  postJellyfinQuickConnectStatus,
} from '@/services/connect/jellyfin'
import { postPlexPinCheck, postPlexPinInitiate, postPlexResources } from '@/services/connect/plex'
import { clearPersistedPlayback, usePlaybackStore } from './playback'
import { useLibraryStore } from './library'
import { useConnectStore } from './connect'
import { useTaggingStore } from './tagging'
import { useTasksStore } from './tasks'
import { useTurnsStore } from './turns'
import { useSoundCheckStore } from './soundCheck'
import { useArtistSortStore } from './artistSort'
import { useSongAssignStore } from './songAssign'
import { useTagBulkStore } from './tagBulk'
import { useImportingStore } from './importing'
import { useTakeInStore } from './takeIn'
import { capabilitiesFor, type ServerCapabilities } from '@/services/capabilities'
import type {
  ConfigRequest,
  ConfigResponse,
  HealthResponse,
  LoginAccess,
  PlexServer,
} from '@/services/connect/types'

const STORAGE_KEY = 'beacon.auth'

let signingInAgain: Promise<void> | null = null

// window.api (the Electron preload bridge) is absent in the web build — a
// plain, unencrypted localStorage stand-in there is the best a browser
// sandbox can offer anyway, and lines up with how this store already
// handled credentials before Electron's safeStorage-backed secureStorage
// existed (see readStored()'s legacy-migration branch below).
const secureStorage = window.api?.secureStorage ?? {
  async get(key: string): Promise<string | null> {
    return localStorage.getItem(key)
  },
  async set(key: string, value: string): Promise<void> {
    localStorage.setItem(key, value)
  },
  async delete(key: string): Promise<void> {
    localStorage.removeItem(key)
  },
}

interface StoredCredentials {
  serverUrl: string
  username: string
  password: string
  credential: string
  connectUrl: string
  apiUrl: string
  connectToken: string
  serverType: 'subsonic' | 'jellyfin' | 'plex'
  userId: string
  machineIdentifier: string
  accessKey?: string
}

interface AuthState {
  serverUrl: string
  username: string
  password: string
  // 'subsonic' (covers Navidrome), 'jellyfin', or 'plex' — picked on
  // ServerLoginView's tile grid (or filled from server_lock for a locked
  // deployment). Drives both the login flow below and
  // services/capabilities.ts's UI gating.
  serverType: 'subsonic' | 'jellyfin' | 'plex'
  // Jellyfin user GUID, returned by postJellyfinLogin() — required for
  // Jellyfin's own item-lookup endpoints (see connect/media/jellyfin.py).
  // Unused/empty for Subsonic and Plex.
  userId: string
  // Plex only — the *server's* clientIdentifier (PlexServer.machine_identifier),
  // needed for playlist writes (see connect/media/plex_bridge.py's
  // _playlist_item_uri()). Unused/empty for Subsonic and Jellyfin.
  machineIdentifier: string
  // Opens the account's access through a login page in front of the media
  // server, which connect keeps sealed (connect/core/login_access.py).
  accessKey: string
  // connect's root for the routes that stand on their own credentials and
  // get no injected token: the external sources' /external-ui/ pages. Equal
  // to apiUrl in Electron; the web build's nginx serves them unprefixed.
  connectUrl: string
  // Base for every call that carries connect's token, the Subsonic proxy's
  // /rest/ included (services/connect/http.ts, services/subsonic/client.ts).
  // In the web build nginx's prefix-stripped "/api" location, which keeps the
  // bare /rest/ free for the own library's public API.
  apiUrl: string
  connectToken: string
  credential: string
  // The key to this account's session on connect, from /config. It opens
  // everything the account may do there and goes into the addresses of
  // covers and streams, so it stays out of what others get to see.
  sessionId: string
  authenticated: boolean
  /** Whether this account may run the things a server keeps for its
   * admins (a library scan — see services/capabilities.ts's libraryScan).
   * Null until asked, or where the server gave no answer; re-resolved on
   * every _authenticate(), so it is never persisted. */
  isAdmin: boolean | null
  health: HealthResponse | null
  loginError: string | null
}

export const useAuthStore = defineStore('auth', {
  state: (): AuthState => ({
    serverUrl: '',
    username: '',
    password: '',
    serverType: 'subsonic',
    userId: '',
    machineIdentifier: '',
    accessKey: '',
    connectUrl: 'http://localhost:7071',
    apiUrl: 'http://localhost:7071',
    connectToken: '',
    credential: '',
    sessionId: '',
    authenticated: false,
    health: null,
    isAdmin: null,
    loginError: null,
  }),

  getters: {
    /** What the connected server can actually do — see
     * services/capabilities.ts. Views should check this instead of
     * comparing serverType directly. */
    capabilities(state): ServerCapabilities {
      return capabilitiesFor(
        state.serverType,
        state.isAdmin,
        state.health?.session_server_software ?? null,
      )
    },
    /** Signed in to Beacon's own library (library/), whose accounts and
     * passwords are managed in Beacon's settings. */
    isOwnLibrary(state): boolean {
      return state.health?.session_server_software === 'beacon'
    },
    /** Signed in to the own library beside this connect, at 127.0.0.1.
     * Signed in to another Beacon's library instead (the desktop app always
     * is), this one is a player: it leaves the account's settings in the
     * library (passwords, sign-ins, scrobbling) to the browser there. */
    ownLibraryBeside(state): boolean {
      return state.health?.session_library_beside === true
    },
    /** Signed in to another Beacon's library: this Beacon, or the desktop
     * app, is a player of it, and Settings says where the rest is. */
    libraryElsewhere(state): boolean {
      return (
        state.health?.session_server_software === 'beacon' &&
        // false, not absent: an older connect does not say.
        state.health?.session_library_beside === false
      )
    },
    /** An administrator of Beacon's own library, signed in beside it. The
     * library lets its administration and tools in only through the connect
     * next to it (library/internal/api, fromOutside): the desktop app has
     * its account and smart playlists, not those, and neither has another
     * Beacon signed in to it. Rescanning and radio stations are Subsonic's
     * and stay, as with a Navidrome. */
    administersOwnLibrary(state): boolean {
      return state.health?.session_library_beside === true && state.isAdmin === true
    },
    /** Whether this session may change what is shared by everyone using
     * this Beacon: the API keys, AudioMuse, forgetting an AirPlay pairing. On the
     * web/Docker build that is a server administrator's; the desktop app
     * runs its own single-user backend, so there it is always yes, whatever
     * the media account's own admin flag says. */
    managesInstallation(state): boolean {
      return !!window.api || state.isAdmin === true
    },
  },

  actions: {
    /** Runs the ping → /config → /health sequence using whatever's already
     * in `this.credential` — the caller is responsible for setting it first
     * (login() builds a fresh one, restore() reuses the persisted one).
     * Does not persist anything itself. Reusing the
     * same salt/token across app restarts, instead of regenerating a fresh
     * one every time, keeps every cover-art/artist-image URL stable so the
     * browser's own HTTP cache (Navidrome sends far-future max-age) actually
     * gets used instead of invalidating on every login.
     *
     * `plexAccountToken` is passed only by selectPlexServer(), right after a
     * PIN login: connect confirms the account name with it once and
     * remembers it (for cast permissions), so it is never kept here.
     *
     * `internalUrl` comes only from the login form. Everything else leaves
     * it out, which keeps what the account has chosen. So does `access`,
     * entered there for a login page in front of the server. */
    async _authenticate(
      plexAccountToken = '',
      internalUrl?: string,
      access: Pick<ConfigRequest, 'access' | 'password'> = {},
    ): Promise<void> {
      // Guards against services/connect/http.ts's 401-retry path firing
      // this before the router guard's restore() has populated serverUrl/
      // credential (e.g. a Remote-Control status poll racing ahead of
      // restore() at cold boot) — without this, that race POSTs /config
      // with an empty url, which connect logs as a scary-looking (but
      // harmless) "ping failed" + "Rejected" pair on every single launch.
      if (!this.serverUrl || !this.credential) {
        throw new Error('_authenticate() called before serverUrl/credential are set')
      }
      const { credential } = this

      // No separate client-side ping.view pre-flight here for Subsonic —
      // /config's own server-side media.ping() (see routes/devices.py)
      // already verifies the credential against exactly the URL just
      // submitted, and its failure reaches loginError with the real reason
      // (see services/connect/errorMessage.ts's loginErrorMessage()). A
      // client-side pre-flight through routes/proxy.py's /rest/ping.view
      // used to run before any session existed, which meant it could only
      // ever reach a fixed address — not necessarily the server the user
      // just typed in.
      const configured = await this._configure({
        credential: this.credential,
        url: this.serverUrl,
        server_type: this.serverType,
        user_id: this.userId,
        machine_identifier: this.machineIdentifier,
        username: this.username,
        ...(plexAccountToken ? { plex_account_token: plexAccountToken } : {}),
        ...(internalUrl === undefined ? {} : { internal_url: internalUrl }),
        ...(this.accessKey && !access.access ? { access_key: this.accessKey } : {}),
        ...access,
      })
      // Signed out, or in as somebody else, while connect was asking.
      if (this.credential !== credential) throw new Error('The login changed meanwhile')
      this.sessionId = configured?.session ?? ''
      if (configured?.access_key) this.accessKey = configured.access_key
      rememberInternalAddress(this.serverUrl, configured?.internal_url ?? '')

      this.health = await getHealth()
      this.authenticated = true
      // Asked now rather than when a song menu first opens, so its
      // AudioMuse entry is there from the start instead of appearing in an
      // open menu. Not awaited: nothing about logging in depends on it.
      useAudioMuseStore().reset()
      void useAudioMuseStore().ensure()
      await this.resolveAdminRole()
    },

    /** For a session connect no longer has: after a restart, or half an
     * hour without a request. Once for everybody who notices at a time. */
    signInAgain(): Promise<void> {
      signingInAgain ??= this._authenticate().finally(() => (signingInAgain = null))
      return signingInAgain
    },

    /** /config, and once more with the password if a login page answered or
     * the server wants a certificate: it opens the access the account may have stored from another device. Only
     * then, so that connect never sees the password of anybody else. */
    async _configure(request: ConfigRequest): Promise<ConfigResponse> {
      try {
        return await postConfig(request)
      } catch (error) {
        const reason = loginFailureReason(error)
        const opens =
          (reason === 'login_page' || reason === 'certificate_required') &&
          this.serverType === 'subsonic' &&
          !!this.password &&
          !request.access &&
          canSendAccess()
        if (!opens) throw error
        return await postConfig({ ...request, password: this.password })
      }
    },

    /** Asks the server whether this account is an administrator, which
     * decides whether Settings offers a library rescan at all (see
     * services/capabilities.ts's libraryScan — the scan is admin-only on
     * every server Beacon speaks to, so a non-admin pressing it would only
     * ever get an error back).
     *
     * Asked the same way for all three server types: getUser.view is
     * Subsonic's own call, and the Jellyfin and Plex bridges answer it by
     * translating it into whatever their server calls the same thing
     * (Jellyfin's user policy, Plex's owner-only settings endpoint) — so
     * nothing here needs to know which backend it is talking to.
     *
     * Awaited rather than left running in the background, so Settings
     * renders the right thing the first time instead of briefly showing a
     * button that then disappears.
     *
     * connect has asked at sign-in already and says so in /health. Only a
     * connect without that field is asked through /rest, which goes to the
     * internal address - a server the account may have picked itself.
     *
     * Never throws: isAdmin() answers null for a server that doesn't
     * support the question, and null deliberately changes nothing. */
    async resolveAdminRole(): Promise<void> {
      if (this.health?.session_is_admin !== undefined) {
        this.isAdmin = this.health.session_is_admin
        return
      }
      this.isAdmin = await useLibraryStore().client().isAdmin(this.username)
    },

    /** Electron: reads CONNECT_TOKEN/connectUrl from the same connect/.env
     * the Python backend uses (dev) or from the token generated for the
     * bundled backend it just spawned (packaged build), via the main
     * process (see src/main/index.ts). Web/Docker build (no window.api):
     * reads the equivalent values injected by nginx via settings.js (see
     * settings.js.template) instead — the same trust-boundary idea as the
     * Electron path, just delivered differently: a layer the user never
     * sees knows the token, instead of the login form asking for it. */
    async loadConnectDefaults(): Promise<void> {
      if (window.api) {
        const defaults = await window.api.appConfig.getConnectDefaults()
        this.connectUrl = defaults.connectUrl
        this.apiUrl = defaults.connectUrl
        this.connectToken = defaults.connectToken
        return
      }
      this.connectUrl = window.__CONNECT_URL_BASE__ ?? ''
      this.apiUrl = window.__CONNECT_URL__ ?? '/api'
      // Deliberately not read from anywhere client-side — nginx injects
      // X-Connect-Token itself on every proxied request (see
      // ng.conf.template), so the browser never needs to know it.
      this.connectToken = ''
    },

    async login(params: {
      serverUrl: string
      username: string
      password: string
      serverType?: 'subsonic' | 'jellyfin'
      internalUrl?: string
      access?: LoginAccess
      /** A sign-in the own library already handed out, at its setup. */
      signedIn?: OwnLibrarySignIn
    }): Promise<void> {
      this.loginError = null
      await this.loadConnectDefaults()
      this.serverUrl = params.serverUrl.replace(/\/+$/, '')
      this.username = params.username
      this.password = params.password
      this.serverType = params.serverType ?? 'subsonic'
      this.machineIdentifier = ''
      this.accessKey = ''
      const { access } = params
      try {
        // A genuinely new login (form submission with a password) is the
        // only place the credential should be rebuilt — see
        // _authenticate()'s comment.
        if (this.serverType === 'jellyfin') {
          const login = await postJellyfinLogin({
            url: this.serverUrl,
            username: this.username,
            password: this.password,
            ...(access ? { access } : {}),
          })
          this.credential = login.token
          this.userId = login.user_id
          this.accessKey = login.access_key ?? ''
        } else {
          // Beacon's own library takes the account password only once, for
          // a password of this sign-in's own.
          const own =
            params.signedIn ??
            (await signInToOwnLibrary({
              url: this.serverUrl,
              username: this.username,
              password: this.password,
              name: signInName(navigator.userAgent, navigator.maxTouchPoints > 1),
              internalUrl: params.internalUrl,
              access,
            }))
          if (own) {
            this.username = own.username
            this.password = own.password
            this.accessKey = own.access_key ?? ''
            forgetReplacedLibrary(own.id)
          }
          this.credential = buildSubsonicCredential(this.username, this.password)
          this.userId = ''
        }

        // With a key, connect has kept the access already.
        const entered =
          access && this.serverType === 'subsonic' && !this.accessKey
            ? { access, password: params.password }
            : {}
        await this._authenticate('', params.internalUrl, entered)
        await this.persist()
      } catch (error) {
        this.authenticated = false
        this.loginError = loginErrorMessage(error)
        throw error
      }
    },

    /** Starts a Jellyfin Quick Connect login — sets up serverUrl/connectUrl
     * exactly like login() does, then requests a code the user approves on
     * another already-authenticated device (or Jellyfin's own web UI).
     * Returns the code to show and the secret to poll with (see
     * pollJellyfinQuickConnect()) — doesn't touch `authenticated`/persist
     * anything itself, since nothing is actually logged in yet at this
     * point. */
    async startJellyfinQuickConnect(params: {
      serverUrl: string
      access?: LoginAccess
    }): Promise<{ code: string; secret: string }> {
      this.loginError = null
      await this.loadConnectDefaults()
      this.serverUrl = params.serverUrl.replace(/\/+$/, '')
      this.serverType = 'jellyfin'
      this.machineIdentifier = ''
      this.accessKey = ''
      const { code, secret } = await postJellyfinQuickConnectInitiate({
        url: this.serverUrl,
        ...(params.access ? { access: params.access } : {}),
      })
      return { code, secret }
    },

    /** Polled every couple of seconds by ServerLoginView.vue while a Quick
     * Connect code is showing. Returns false while the user hasn't
     * approved it elsewhere yet; once approved, finishes the login the
     * same way login() does (credential/userId/username, _authenticate(),
     * persist()) and returns true. Throws only on a real error (server
     * unreachable, secret expired/rejected) — a plain "not yet approved"
     * is a normal false, not an error, so the caller's polling loop can
     * keep going without special-casing it. */
    async pollJellyfinQuickConnect(
      secret: string,
      internalUrl?: string,
      access?: LoginAccess,
    ): Promise<boolean> {
      const status = await postJellyfinQuickConnectStatus({
        url: this.serverUrl,
        secret,
        ...(access ? { access } : {}),
      })
      if (!status.authenticated || !status.token || !status.user_id) return false

      this.credential = status.token
      this.userId = status.user_id
      this.username = status.username ?? ''
      this.accessKey = status.access_key ?? ''

      try {
        await this._authenticate('', internalUrl)
        await this.persist()
      } catch (error) {
        this.authenticated = false
        this.loginError = loginErrorMessage(error)
        throw error
      }
      return true
    },

    /** Starts a Plex PIN-linking login — unlike Jellyfin's Quick Connect,
     * there's no server URL to set yet at this point: Plex authenticates
     * an *account* via plex.tv, not a specific server, and which servers
     * that account can reach is only known afterwards. Returns the
     * code/link to show (ServerLoginView.vue
     * opens authUrl in the system browser) and the PIN id to poll with
     * (see pollPlexAuth()). */
    async startPlexAuth(): Promise<{ code: string; authUrl: string; pinId: number }> {
      this.loginError = null
      await this.loadConnectDefaults()
      this.serverType = 'plex'
      const { id, code, auth_url: authUrl } = await postPlexPinInitiate()
      return { code, authUrl, pinId: id }
    },

    /** Polled every couple of seconds while the "waiting for approval"
     * screen shows. Returns null while the user hasn't approved the PIN in
     * the browser tab yet; once approved, returns the Plex *account*
     * token (plus a display name, best-effort — see
     * connect/routes/plex_auth.py) — not a finished login by itself, a
     * server still needs picking (see
     * fetchPlexServers()/selectPlexServer()). */
    async pollPlexAuth(pinId: number): Promise<{ accountToken: string; username: string } | null> {
      const status = await postPlexPinCheck({ id: pinId })
      if (!status.authenticated || !status.account_token) return null
      return { accountToken: status.account_token, username: status.username ?? '' }
    },

    /** Lists the Plex Media Servers the just-linked account can reach. */
    async fetchPlexServers(accountToken: string): Promise<PlexServer[]> {
      const { servers } = await postPlexResources({ account_token: accountToken })
      return servers
    },

    /** Finishes the Plex login once a server's been picked (by the user,
     * or automatically when fetchPlexServers() found exactly one) — sets
     * serverUrl/credential and authenticates exactly like every other
     * server type, same tail as pollJellyfinQuickConnect(). `username`
     * comes from pollPlexAuth()'s best-effort lookup — may be an empty
     * string if that lookup failed, same as Jellyfin already tolerates. */
    async selectPlexServer(server: PlexServer, username = '', accountToken = ''): Promise<void> {
      this.serverUrl = server.url.replace(/\/+$/, '')
      this.credential = server.token
      this.userId = ''
      this.machineIdentifier = server.machine_identifier
      this.accessKey = ''
      this.username = username
      try {
        await this._authenticate(accountToken)
        await this.persist()
      } catch (error) {
        this.authenticated = false
        this.loginError = loginErrorMessage(error)
        throw error
      }
    },

    /** Silent re-auth on app boot using saved credentials. Returns false
     * (without throwing) when there's nothing saved or re-auth fails, so
     * the router guard can fall back to /login without an unhandled error.
     * Always re-resolves connectUrl/apiUrl/connectToken fresh via
     * loadConnectDefaults() rather than reusing whatever was persisted at
     * the last login — a packaged Electron build's bundled backend gets a
     * new random port *and* token on every single launch (see main/index.ts's
     * findFreePort()/packagedConnectToken), so the persisted values are
     * already stale by the very next start. Reusing them meant every restore
     * on a packaged build tried to reach last session's now-dead port before
     * failing over to a full re-login. */
    async restore(): Promise<boolean> {
      const stored = await this.readStored()
      if (!stored) return false

      this.serverUrl = stored.serverUrl
      this.username = stored.username
      this.password = stored.password
      // Falls back to 'subsonic' for data saved before this field existed.
      this.serverType = stored.serverType || 'subsonic'
      this.userId = stored.userId || ''
      this.machineIdentifier = stored.machineIdentifier || ''
      this.accessKey = stored.accessKey || ''
      const storedAccessKey = this.accessKey
      await this.loadConnectDefaults()
      // Reuse the persisted credential as-is (see _authenticate()'s comment
      // on why — this replays the previously-issued Jellyfin AccessToken
      // through /config rather than re-doing username/password login on
      // every boot, same as Subsonic) — except for data saved before this
      // field existed, where falling back to a freshly built one is the
      // only option (Subsonic-only, since Jellyfin has no client-side way
      // to derive a token from a stored password).
      this.credential =
        stored.credential ||
        (this.serverType === 'subsonic'
          ? buildSubsonicCredential(stored.username, stored.password)
          : '')

      try {
        await this._authenticate()
        // Opened with the password just now, so the next start has the key.
        if (this.accessKey !== storedAccessKey) await this.persist()
        // Only here, not in App.vue's `authStore.authenticated` watcher —
        // that watcher also fires after a genuine fresh login (typing
        // credentials, Quick Connect, Plex), and blasting out whatever
        // localStorage snapshot happened to be sitting there (possibly from
        // a different account/server, since it isn't scoped to one — see
        // PERSIST_KEY's comment) the instant that login succeeds is
        // surprising, not helpful. This restore() path is specifically "the
        // app reloaded/restarted mid-session," the one case "load the queue
        // and position back up" is always wanted — whether it also resumes
        // making sound depends on which of the two this boot actually is
        // (see resumeLocalPlayback()'s own comment): a reload picks back up
        // exactly where it was, including audio, but a genuine restart
        // leaves that decision to the user instead of assuming it.
        usePlaybackStore().attemptLocalResumeAfterAuth()
        return true
      } catch (error) {
        console.error('[auth] Silent restore failed:', error)
        this.authenticated = false
        this.loginError = loginErrorMessage(error)
        return false
      }
    },

    async refreshHealth(): Promise<void> {
      this.health = await getHealth()
    },

    /** Reads saved credentials from the encrypted store — falling back to,
     * and migrating away from, an older plaintext localStorage entry from
     * before secure storage existed, so upgrading doesn't force a re-login. */
    async readStored(): Promise<StoredCredentials | null> {
      let encrypted: string | null
      try {
        encrypted = await secureStorage.get(STORAGE_KEY)
      } catch (error) {
        // A transient read/decrypt failure (e.g. the OS keyring not being
        // ready yet) isn't proof the data is corrupt — unlike the JSON.parse
        // failure below, this must NOT delete the stored entry, or a
        // one-off glitch would force a real re-login instead of just
        // failing this one restore attempt (the router guard tries again
        // on the next navigation, see router/index.ts).
        console.error('[auth] Failed to read stored credentials:', error)
        return null
      }
      if (encrypted) {
        try {
          return JSON.parse(encrypted)
        } catch {
          await secureStorage.delete(STORAGE_KEY)
          return null
        }
      }

      // Only reachable in Electron (in the web build, secureStorage.get()
      // above already IS this same localStorage key) — migrates a plaintext
      // entry from before safeStorage-backed secureStorage existed.
      const legacyRaw = localStorage.getItem(STORAGE_KEY)
      if (!legacyRaw) return null
      localStorage.removeItem(STORAGE_KEY)
      try {
        const legacy: StoredCredentials = JSON.parse(legacyRaw)
        await secureStorage.set(STORAGE_KEY, JSON.stringify(legacy))
        return legacy
      } catch {
        return null
      }
    },

    async persist(): Promise<void> {
      const stored: StoredCredentials = {
        serverUrl: this.serverUrl,
        username: this.username,
        password: this.password,
        credential: this.credential,
        connectUrl: this.connectUrl,
        apiUrl: this.apiUrl,
        connectToken: this.connectToken,
        serverType: this.serverType,
        userId: this.userId,
        machineIdentifier: this.machineIdentifier,
        accessKey: this.accessKey,
      }
      await secureStorage.set(STORAGE_KEY, JSON.stringify(stored))
    },

    async logout(): Promise<void> {
      await useTurnsStore().resetForLogout()
      if (this.isOwnLibrary) {
        // Its password would otherwise stay valid, listed until revoked by
        // hand. Signing out must not hang on a library that is gone.
        await signOutOfOwnLibrary().catch((error) =>
          console.warn('[auth] The own library sign-in was not revoked:', error),
        )
      }
      await secureStorage.delete(STORAGE_KEY)
      clearPersistedPlayback()
      useLibraryStore().resetForLogout()
      usePlaybackStore().resetForLogout()
      useConnectStore().resetForLogout()
      useTakeInStore().resetForLogout()
      useTaggingStore().resetForLogout()
      useImportingStore().resetForLogout()
      useTagBulkStore().resetForLogout()
      useSoundCheckStore().resetForLogout()
      useArtistSortStore().resetForLogout()
      useSongAssignStore().resetForLogout()
      useTasksStore().resetForLogout()
      // Not waited for: signing out must work without connect.
      if (this.sessionId) {
        void postSignOut().catch((error) => console.warn('[auth] connect was not told:', error))
      }
      this.authenticated = false
      this.password = ''
      this.userId = ''
      this.machineIdentifier = ''
      this.accessKey = ''
      this.credential = ''
      this.sessionId = ''
      this.health = null
    },
  },
})
