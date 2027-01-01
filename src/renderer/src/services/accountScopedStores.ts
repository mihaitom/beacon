/** Wires accountKey.ts's onAccountChange() up for every store that bakes an
 * account-scoped read into a Pinia `state()` factory (or an equivalent
 * module-level singleton cache) — those only ever run once per store
 * instance, and several of the affected stores get created at app boot, via
 * App.vue's created(), before login/restore() has resolved who's actually
 * logged in. Without this, they'd stay stuck on whichever account was (or
 * wasn't) live the moment they were first created, for the rest of the app
 * session — including, for stores/playback.ts, the very common "app
 * restarted, restore the queue I was on" case, not just multi-account
 * sharing.
 *
 * Call initAccountScopedStores() exactly once, from App.vue's created() —
 * after that, no call site anywhere else needs to think about this again.
 * Stores that already read localStorage fresh on every access (e.g.
 * services/streamQuality.ts's own load()/save(), services/library/libraryCache.ts's
 * cache, stores/lyrics.ts's per-song offset corrections) don't need an
 * entry here at all — only ones with their own caching layer do.
 *
 * Also pulls this account's server-synced settings (language,
 * recommendations opt-in, lyrics providers, autoplay batch size — see
 * services/connect/accountSettings.ts and pullAccountSettings() below) on
 * the same trigger, since "the real account is now known" is exactly the
 * right moment for both jobs. Strictly *after* the local reloads, and
 * never the other way around: the local read is what this account already
 * chose on this device, the server pull is what it chose elsewhere, and
 * the server is the one allowed to win. */

import { getAccountKey, onAccountChange } from '@/services/accountKey'
import { isBackingOff } from '@/services/connect/pollGate'
import { useAppearanceStore } from '@/stores/appearance'
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'
import { usePlaybackStore } from '@/stores/playback'
import { reloadLyricsCacheForAccount, useLyricsStore } from '@/stores/lyrics'
import { pullLyricsOffsets } from '@/services/lyrics/lyricsOffsets'
import { useRecommendationsStore } from '@/stores/recommendations'
import { useRadioSettingsStore } from '@/stores/radioSettings'
import { useTransitionsStore, type TransitionSettings } from '@/stores/transitions'
import { useEqualizerStore } from '@/stores/equalizer'
import { useDeviceFormatsStore } from '@/stores/deviceFormats'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useFanartStore } from '@/stores/fanart'
import { useTidyStepsStore } from '@/stores/tidySteps'
import { useMilkdropStore } from '@/stores/milkdrop'
import { useDrawersStore } from '@/stores/drawers'
import {
  useLyricsProvidersStore,
  LYRIC_PROVIDERS,
  type LyricProvider,
} from '@/stores/lyricsProviders'
import { useAutoplayStore } from '@/stores/autoplay'
import { useGroupVolumeStore } from '@/stores/groupVolume'
import { useSongColumnsStore } from '@/stores/songColumns'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { sanitizeFolderIds, useLibraryFoldersStore } from '@/stores/libraryFolders'
import { usePartyStore } from '@/stores/party'
import { sanitizeColumns, useLibraryColumnsStore } from '@/stores/libraryColumns'
import { usePlaylistSummariesStore } from '@/stores/playlistSummaries'
import { useHomeStore } from '@/stores/home'
import { useRadioStationInfoStore } from '@/stores/radioStationInfo'
import { OPTIONAL_SONG_COLUMNS, type SongColumnKey } from '@/services/library/songColumns'
import { parseLocale } from '@/i18n'
import { adoptLocale, reloadLocaleForAccount } from '@/services/localeSetting'
import { fetchAccountSettings } from '@/services/connect/accountSettings'
import { setCoverArtAccount } from '@/services/connect/coverArtBatch'
import { forgetWhatWasReported } from '@/services/playback/nowPlayingReport'
import { useExternalSourceStore } from '@/stores/externalSource'

/** Pulls whatever this account has synced server-side (see
 * services/connect/accountSettings.ts) and applies it through each
 * setting's own real setter — not a direct state patch — so the
 * sanitization every local change already gets also applies to a value
 * that came off the wire (from an older/newer build, or a hand-edited
 * account_settings.json), and so the resulting pushAccountSettings() call
 * each setter makes sends nothing at all - it leaves out a value the
 * server just sent. Server wins for whichever fields it actually has; a
 * field it's never seen (first sync ever) leaves the local value exactly
 * as it was rather than overwriting it with nothing — see the plan's own
 * "conflict policy" note for why this stays this simple (a single
 * person's own settings, not a multi-writer document). */
async function pullAccountSettings(): Promise<void> {
  lastPullAt = Date.now()
  try {
    const remote = await fetchAccountSettings()

    const locale = parseLocale(remote.locale ?? null)
    // Applied without pushing back: this value *is* the server's.
    if (locale) adoptLocale(locale)

    if (typeof remote.recommendationsEnabled === 'boolean') {
      useRecommendationsStore().setEnabled(remote.recommendationsEnabled)
    }

    if (Array.isArray(remote.lyricsProviders)) {
      const valid = remote.lyricsProviders.filter((p): p is LyricProvider =>
        LYRIC_PROVIDERS.includes(p as LyricProvider),
      )
      // Same distinction stores/lyricsProviders.ts's own loadEnabled()
      // makes: an empty list is a deliberate "no providers at all", but a
      // non-empty one this build recognizes *nothing* in (a newer build
      // synced providers that don't exist here yet) is not — applying it
      // would both switch every lyrics lookup off locally and push the
      // empty list straight back up, permanently destroying the selection
      // the other device made.
      if (valid.length > 0 || remote.lyricsProviders.length === 0) {
        useLyricsProvidersStore().setEnabled(valid)
      }
    }

    if (typeof remote.castRadioDirectly === 'boolean') {
      useRadioSettingsStore().setCastDirectly(remote.castRadioDirectly)
    }

    if (remote.transitions && typeof remote.transitions === 'object') {
      useTransitionsStore().set(remote.transitions as Partial<TransitionSettings>)
    }

    if (remote.replayGain && typeof remote.replayGain === 'object') {
      usePlaybackStore().adoptReplayGain(remote.replayGain)
    }

    if (remote.speakerEqualizers && typeof remote.speakerEqualizers === 'object') {
      useEqualizerStore().setSpeakers(remote.speakerEqualizers)
    }

    if (remote.speakerFormats && typeof remote.speakerFormats === 'object') {
      useDeviceFormatsStore().setAll(remote.speakerFormats)
    }

    if (Array.isArray(remote.equalizerPresets)) {
      useEqualizerStore().setPresets(remote.equalizerPresets)
    }

    if (Array.isArray(remote.customThemes)) {
      useAppearanceStore().adoptCustomThemes(remote.customThemes)
    } else {
      useAppearanceStore().shareCustomThemes()
    }

    if (typeof remote.listenbrainzUsername === 'string') {
      useListenbrainzStore().setUsername(remote.listenbrainzUsername)
    }

    if (typeof remote.fanartEnabled === 'boolean') {
      useFanartStore().setEnabled(remote.fanartEnabled)
    }

    if (typeof remote.tidyStepsAway === 'boolean') {
      useTidyStepsStore().setAway(remote.tidyStepsAway)
    }

    if (remote.milkdrop && typeof remote.milkdrop === 'object') {
      useMilkdropStore().adopt(remote.milkdrop)
    }

    if (Array.isArray(remote.songColumns)) {
      const known = new Set<string>(OPTIONAL_SONG_COLUMNS.map((column) => column.key))
      const valid = remote.songColumns.filter((key): key is SongColumnKey => known.has(key))
      // Same distinction the lyrics providers make above: an empty list is
      // a deliberate "every optional column off", but a non-empty one this
      // build recognizes nothing in (a newer build's columns) is not -
      // applying it would strip the table here and push the empty list
      // straight back up, taking the other device's selection with it.
      if (valid.length > 0 || remote.songColumns.length === 0) {
        useSongColumnsStore().setColumns(valid)
      }
    }

    const libraryFolders = sanitizeFolderIds(remote.libraryFolders)
    if (libraryFolders) useLibraryFoldersStore().adopt(libraryFolders)
    const partyFolders = sanitizeFolderIds(remote.partyLibraryFolders)
    if (partyFolders) usePartyStore().adoptLibraryFolders(partyFolders)

    for (const [list, remoteColumns] of [
      ['album', remote.albumColumns],
      ['artist', remote.artistColumns],
    ] as const) {
      const valid = sanitizeColumns(list, remoteColumns)
      // The song columns' rule above: an empty list is a choice, a list of
      // nothing this build knows is not.
      if (valid && (valid.length > 0 || remoteColumns?.length === 0)) {
        useLibraryColumnsStore().setColumns(list, valid)
      }
    }
  } catch (error) {
    // Best-effort — connect being briefly unreachable shouldn't block using
    // the app with whatever's already local.
    console.error('[accountScopedStores] Failed to pull account settings:', error)
  }
}

async function syncLyricsOffsets(): Promise<void> {
  try {
    await pullLyricsOffsets()
    useLyricsStore().refreshOffset()
  } catch (error) {
    // Best-effort, like the settings above: this device's own stay in use.
    console.error('[accountScopedStores] Failed to pull lyrics corrections:', error)
  }
}

/** Takes over what the account has elsewhere. Besides every account change,
 * for a desktop that has just been paired with a server. */
export async function syncWithAccount(): Promise<void> {
  await Promise.all([pullAccountSettings(), syncLyricsOffsets()])
}

// Settings changed on another device arrive when this window is looked at
// again, not only at the next start - a browser tab or a desktop window
// stays open for days. Spaced out so switching back and forth between two
// windows is not a request per switch.
const REFRESH_MIN_INTERVAL_MS = 10_000
let lastPullAt = 0

function refreshOnReturn(): void {
  if (!useAuthStore().authenticated || isBackingOff()) return
  if (Date.now() - lastPullAt < REFRESH_MIN_INTERVAL_MS) return
  void pullAccountSettings()
}

export function initAccountScopedStores(): void {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') refreshOnReturn()
  })
  // A desktop window left open never stops being visible - coming back to
  // it is a focus.
  window.addEventListener('focus', refreshOnReturn)
  onAccountChange(() => {
    // Cover ids are only unique within one media server, so the artwork
    // this account is about to ask for must not be answered out of the
    // previous one's cache. Also fires for the same account at every start,
    // which keeps what it has on disk.
    void setCoverArtAccount(getAccountKey())
    forgetWhatWasReported()
    usePlaylistSummariesStore().reset()
    useHomeStore().reset()
    useRadioStationInfoStore().reset()
    useUpdateStore().reload()
    useAppearanceStore().reloadForAccount()
    usePlaybackStore().reloadAccountScoped()
    reloadLyricsCacheForAccount()
    reloadLocaleForAccount()
    useRecommendationsStore().reloadForAccount()
    useLyricsProvidersStore().reloadForAccount()
    useAutoplayStore().reloadForAccount()
    useRadioSettingsStore().reloadForAccount()
    useTransitionsStore().reloadForAccount()
    useEqualizerStore().reloadForAccount()
    useDeviceFormatsStore().reloadForAccount()
    useDrawersStore().reloadForAccount()
    useSongColumnsStore().reloadForAccount()
    useLinkedServersStore().reloadForAccount()
    useLibraryFoldersStore().reloadForAccount()
    useLibraryColumnsStore().reloadForAccount()
    useListenbrainzStore().reloadForAccount()
    useFanartStore().reloadForAccount()
    useTidyStepsStore().reloadForAccount()
    useMilkdropStore().reloadForAccount()
    useGroupVolumeStore().reloadForAccount()
    // Needs the signed-in session, and which ones this session may
    // configure differs per account.
    void useExternalSourceStore().load()
    void syncWithAccount()
  })
}
