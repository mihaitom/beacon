import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { nextTick } from 'vue'
import { initAccountScopedStores, syncWithAccount } from '../accountScopedStores'
import { fetchAccountSettings } from '@/services/connect/accountSettings'
import { useAuthStore } from '@/stores/auth'
import { useRecommendationsStore } from '@/stores/recommendations'
import { useRadioSettingsStore } from '@/stores/radioSettings'
import { useLyricsProvidersStore, LYRIC_PROVIDERS } from '@/stores/lyricsProviders'
import { useAutoplayStore } from '@/stores/autoplay'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { LinkedServer } from '@/services/connect/linkedServers'
import { useHomeStore } from '@/stores/home'
import { useEqualizerStore } from '@/stores/equalizer'
import { useAppearanceStore } from '@/stores/appearance'
import { pullLyricsOffsets } from '@/services/lyrics/lyricsOffsets'
import type { Album } from '@/types/library'
import { browserLocale, getLocale } from '@/i18n'
import { setLocale } from '@/services/localeSetting'
import { forgetWhatWasReported } from '@/services/playback/nowPlayingReport'
import { getExternalSources } from '@/services/connect/externalSource'
import { useExternalSourceStore } from '@/stores/externalSource'
import * as coverArtBatch from '@/services/connect/coverArtBatch'

vi.mock('@/services/connect/accountSettings', () => ({
  fetchAccountSettings: vi.fn(),
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

vi.mock('@/services/lyrics/lyricsOffsets', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/lyrics/lyricsOffsets')>()),
  pullLyricsOffsets: vi.fn().mockResolvedValue(undefined),
}))

vi.mock('@/services/playback/nowPlayingReport', () => ({ forgetWhatWasReported: vi.fn() }))

vi.mock('@/services/connect/externalSource', () => ({
  getExternalSources: vi.fn().mockResolvedValue({ may_configure: false, sources: [] }),
}))

function signIn(username = 'alice'): void {
  const auth = useAuthStore()
  auth.serverType = 'subsonic'
  auth.serverUrl = 'https://music.example.com'
  auth.username = username
  auth.authenticated = true
}

/** initAccountScopedStores()'s pull-on-login half — see that module's own
 * comment. Applies whatever the server actually has through each
 * setting's real setter, and leaves anything the server has never seen
 * untouched. */
describe('accountScopedStores — pull on account change', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.mocked(fetchAccountSettings).mockReset()
  })

  it('applies every field the server has synced', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({
      locale: 'de',
      recommendationsEnabled: false,
      lyricsProviders: ['lrclib.net'],
      castRadioDirectly: true,
    })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(getLocale()).toBe('de'))

    expect(useRecommendationsStore().enabled).toBe(false)
    expect(useLyricsProvidersStore().enabled).toEqual(['lrclib.net'])
    expect(useRadioSettingsStore().castDirectly).toBe(true)
  })

  it('starts the now-playing report over for the new account', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    vi.mocked(forgetWhatWasReported).mockClear()
    initAccountScopedStores()

    signIn()
    await nextTick()

    expect(forgetWhatWasReported).toHaveBeenCalled()
  })

  // The layout mounts before the session is restored, so loading them
  // there got a refusal and the tabs only appeared after the settings.
  it('loads the external sources once signed in', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    const source = { id: 'a', name: 'Archive', icon: 'mdi-web', ui_path: '/external-ui/x/a/' }
    vi.mocked(getExternalSources).mockResolvedValue({ may_configure: false, sources: [source] })
    initAccountScopedStores()

    signIn()
    await nextTick()

    await vi.waitFor(() => expect(useExternalSourceStore().sources).toEqual([source]))
  })

  // Wiped at every start, they all came over the network again.
  it('keeps the covers on disk when the account is restored', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    const clear = vi.spyOn(coverArtBatch, 'clearCoverArtCache')
    const take = vi.spyOn(coverArtBatch, 'setCoverArtAccount')
    initAccountScopedStores()

    signIn('alice')
    await nextTick()

    expect(take).toHaveBeenCalledWith('subsonic|https://music.example.com|alice')
    expect(clear).not.toHaveBeenCalled()
  })

  it("swaps the self-made themes for the new account's", async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    initAccountScopedStores()
    signIn('alice')
    await nextTick()
    useAppearanceStore().addCustomTheme('Hers')

    signIn('bob')
    await nextTick()

    expect(useAppearanceStore().customThemes).toEqual([])
  })

  it('takes over the settings and the lyrics corrections together', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({ recommendationsEnabled: false })
    vi.mocked(pullLyricsOffsets).mockClear()

    await syncWithAccount()

    expect(useRecommendationsStore().enabled).toBe(false)
    expect(pullLyricsOffsets).toHaveBeenCalledOnce()
  })

  it("takes the speakers' equalizers another device saved", async () => {
    const kitchen = { enabled: true, gains: [6, 5, 4, 2, 0, 0, 0, 0, 0, 0] }
    vi.mocked(fetchAccountSettings).mockResolvedValue({
      speakerEqualizers: { 'sonos:Kitchen': kitchen },
    })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() =>
      expect(useEqualizerStore().speaker({ type: 'sonos', name: 'Kitchen' })).toEqual(kitchen),
    )
  })

  it('takes the equalizer presets another device saved', async () => {
    const presets = [{ name: 'Kitchen radio', gains: [1, 2, 3, 0, 0, 0, 0, 0, 0, 0] }]
    vi.mocked(fetchAccountSettings).mockResolvedValue({ equalizerPresets: presets })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(useEqualizerStore().presets).toEqual(presets))
  })

  it('ignores a non-boolean castRadioDirectly flag', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({
      castRadioDirectly: 'true' as unknown as boolean,
    })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalled())
    await nextTick()

    expect(useRadioSettingsStore().castDirectly).toBe(false)
  })

  it('leaves a field the server has never seen at its current local value', async () => {
    useRecommendationsStore().setEnabled(false)
    vi.mocked(fetchAccountSettings).mockResolvedValue({ locale: 'en' })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(getLocale()).toBe('en'))

    // recommendationsEnabled was absent from the server response — untouched.
    expect(useRecommendationsStore().enabled).toBe(false)
  })

  it('ignores a lyrics provider the server sent that this build does not recognize', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({
      lyricsProviders: ['lrclib.net', 'Genius'],
    })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(useLyricsProvidersStore().enabled).toEqual(['lrclib.net']))
  })

  it('applies a deliberately emptied lyrics provider selection', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({ lyricsProviders: [] })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(useLyricsProvidersStore().enabled).toEqual([]))
  })

  it('ignores a provider list this build recognizes nothing in', async () => {
    // A newer build synced providers that don't exist here yet. Filtering
    // that down to `[]` and applying it would switch every lyrics lookup
    // off *and* push the empty list back up, destroying the other device's
    // selection for good.
    vi.mocked(fetchAccountSettings).mockResolvedValue({ lyricsProviders: ['Genius', 'Musixmatch'] })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalled())
    await nextTick()

    expect(useLyricsProvidersStore().enabled).toEqual([...LYRIC_PROVIDERS])
  })

  it('ignores a non-boolean recommendations flag', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({
      recommendationsEnabled: 'false' as unknown as boolean,
    })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalled())
    await nextTick()

    expect(useRecommendationsStore().enabled).toBe(true)
  })

  it('ignores a locale this build has no messages for', async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({ locale: 'kl' })
    initAccountScopedStores()

    signIn()
    await nextTick()
    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalled())
    await nextTick()

    expect(getLocale()).not.toBe('kl')
  })

  it('does not blow up when connect is unreachable', async () => {
    vi.mocked(fetchAccountSettings).mockRejectedValue(new Error('network down'))
    initAccountScopedStores()

    signIn()
    await nextTick()

    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalled())
  })
})

/** The local half: every synced setting is *also* account-scoped in
 * localStorage, so a second account on the same device starts from its own
 * value (or the default) rather than inheriting the first one's — the
 * server pull can't cover this on its own, since it only ever carries
 * fields the server has actually seen. */
describe('accountScopedStores — local reload on account change', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.mocked(fetchAccountSettings).mockReset()
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
  })

  it('does not let a second account inherit the first one settings', async () => {
    signIn('alice')
    useRecommendationsStore().setEnabled(false)
    useLyricsProvidersStore().setEnabled([])
    useAutoplayStore().setEnabled(true)
    useRadioSettingsStore().setCastDirectly(true)

    initAccountScopedStores()
    useAuthStore().username = 'bob'
    await nextTick()

    expect(useRecommendationsStore().enabled).toBe(true)
    expect(useLyricsProvidersStore().enabled).toEqual([...LYRIC_PROVIDERS])
    expect(useAutoplayStore().enabled).toBe(false)
    expect(useRadioSettingsStore().castDirectly).toBe(false)
  })

  it("does not show the second account the first one's Home", async () => {
    signIn('alice')
    useHomeStore().albums.recent = [{ id: 'alice-album' } as Album]
    useHomeStore().discoverSource = 'similar'

    initAccountScopedStores()
    useAuthStore().username = 'bob'
    await nextTick()

    expect(useHomeStore().albums.recent).toBeNull()
    expect(useHomeStore().discoverSource).toBeNull()
  })

  it("does not show the second account the first one's linked servers", async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    initAccountScopedStores()
    signIn('alice')
    await nextTick()
    const linked = useLinkedServersStore()
    const attic = { key: 'k3f9', name: 'Attic', server_type: 'jellyfin' } as LinkedServer
    linked.adopt({ allowed: true, account_confirmed: true, servers: [attic], offered: [] })

    signIn('bob')
    await nextTick()
    expect(linked.servers).toEqual([])

    signIn('alice')
    await nextTick()
    expect(linked.servers).toEqual([attic])
  })

  it('does not let a second account inherit the first one language', async () => {
    signIn('alice')
    setLocale('de')

    initAccountScopedStores()
    useAuthStore().username = 'bob'
    await nextTick()

    // Bob has never picked a language, so he gets the browser's — not
    // Alice's. The server pull can't cover this: it returned {}.
    expect(getLocale()).toBe(browserLocale())
  })

  it('gives each account its own language back when switching between them', async () => {
    signIn('alice')
    setLocale('de')

    initAccountScopedStores()
    const auth = useAuthStore()
    auth.username = 'bob'
    await nextTick()
    setLocale('fr')

    auth.username = 'alice'
    await nextTick()

    expect(getLocale()).toBe('de')
  })

  it('gives each account its own value back when switching between them', async () => {
    signIn('alice')
    useRadioSettingsStore().setCastDirectly(true)

    initAccountScopedStores()
    const auth = useAuthStore()
    auth.username = 'bob'
    await nextTick()
    useRadioSettingsStore().setCastDirectly(false)

    auth.username = 'alice'
    await nextTick()

    expect(useRadioSettingsStore().castDirectly).toBe(true)
  })
})

describe('accountScopedStores - pull on coming back to the window', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.mocked(fetchAccountSettings).mockReset()
    vi.useFakeTimers({ toFake: ['Date'] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it("takes over another device's changes on focus, not more often than every few seconds", async () => {
    vi.mocked(fetchAccountSettings).mockResolvedValue({})
    initAccountScopedStores()
    signIn()
    await vi.waitFor(() => expect(fetchAccountSettings).toHaveBeenCalledTimes(1))

    vi.mocked(fetchAccountSettings).mockResolvedValue({ recommendationsEnabled: false })
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    // Right after the pull at sign-in: nothing new yet.
    expect(fetchAccountSettings).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(60_000)
    window.dispatchEvent(new Event('focus'))
    await vi.waitFor(() => expect(useRecommendationsStore().enabled).toBe(false))
  })

  it('asks nothing while signed out', async () => {
    initAccountScopedStores()
    // Well past the spacing left by the test before.
    vi.advanceTimersByTime(600_000)
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(fetchAccountSettings).not.toHaveBeenCalled()
  })
})
