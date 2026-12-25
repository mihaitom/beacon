// Finding the release: by the files, by words, by a link, by ear.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  fitRelease,
  getAcoustId,
  listenToSongs,
  matchReleases,
  type EditionFit,
  type MatchFile,
  type ReleaseCandidate,
  type TagFile,
} from '@/services/connect/tagging'
import { forgetSounds, rememberSounds } from '@/services/library/heardSounds'
import TagAcoustId from '../TagAcoustId.vue'
import TagMatchSearch from '../TagMatchSearch.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  fitRelease: vi.fn(),
  getAcoustId: vi.fn(),
  listenToSongs: vi.fn(),
  matchReleases: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const ID = '0b7a9f2e-1c4d-4e5f-8a6b-7c8d9e0f1a2b'
const files = [
  { id: 'a', duration: 200 },
  { id: 'b', duration: 200 },
] as MatchFile[]
const sounds = {
  a: { id: 'x', sure: true, songs: [{ id: 'rec', title: 'Song', artists: [] }] },
  b: { id: '', sure: false, songs: [] },
}

function candidate(id: string): ReleaseCandidate {
  return {
    id,
    title: `Release ${id}`,
    artist: 'Band',
    date: '1999-01-01',
    country: 'DE',
    countries: ['DE'],
    types: ['Album'],
    trackCount: 2,
    score: 90,
  } as ReleaseCandidate
}

async function mountIt() {
  const wrapper = mount(TagMatchSearch, {
    props: { files, initialArtist: 'Band', initialAlbum: 'Album' },
    global: { plugins: [vuetify, i18n] },
  })
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mountIt>>

const listen = (wrapper: Wrapper) =>
  wrapper.findAll('button').find((b) => b.text() === t('tagging.match.listen'))
const link = (wrapper: Wrapper) => wrapper.find('input[placeholder*="musicbrainz"]')

beforeEach(() => {
  vi.mocked(getAcoustId).mockReset().mockResolvedValue({ state: 'linked' })
  forgetSounds()
  vi.mocked(fitRelease).mockReset().mockResolvedValue({ files: 2, fits: 2, off: 0 })
  vi.mocked(listenToSongs).mockReset().mockResolvedValue(sounds)
  vi.mocked(matchReleases)
    .mockReset()
    .mockResolvedValue([candidate('r1')])
})

describe('TagMatchSearch', () => {
  it('names the types and countries an order can go by', async () => {
    const countries = ['DE', 'XE', 'CH', 'AT', 'FR']
    vi.mocked(matchReleases).mockResolvedValue([
      { ...candidate('r1'), types: ['Album', 'Audio drama', 'Unheard of'], countries },
    ])
    const text = (await mountIt()).find('li').text()
    expect(text).toContain(`Album + ${t('library.releaseTypes.audiodrama')} + Unheard of`)
    expect(text).toContain(`Germany, ${t('tagging.regions.XE')}, Switzerland +2`)
  })

  it('opens the edition all the files name before the search is through', async () => {
    let answer: (found: ReleaseCandidate[]) => void = () => {}
    vi.mocked(matchReleases).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const named = files.map((file) => ({ ...file, mb_release: ID }))
    const open = (props: object) =>
      mount(TagMatchSearch, {
        props: { files: named, ...props },
        global: { plugins: [vuetify, i18n] },
      })
    const wrapper = open({})
    await flushPromises()
    expect(wrapper.emitted('pick')).toEqual([[{ id: ID }, {}]])
    expect(wrapper.emitted('searching')).toEqual([[true]])
    await wrapper.setProps({ picking: ID })
    answer([{ ...candidate(ID), own: true }])
    await flushPromises()
    // Not once more.
    expect(wrapper.emitted('pick')).toHaveLength(1)
    expect(wrapper.emitted('searching')).toEqual([[true], [false]])

    const already = open({ picking: 'r2' })
    const several = open({ files: [named[0]!, { ...named[1]!, mb_release: '' }] })
    await flushPromises()
    expect(already.emitted('pick')).toBeUndefined()
    expect(several.emitted('pick')?.[0]).not.toEqual([{ id: ID }, {}])
  })

  it('says whose album it is where another artist has one of that name', async () => {
    vi.mocked(matchReleases).mockResolvedValue([
      { ...candidate('own'), title: 'Album' },
      { ...candidate('other'), title: 'Album', artist: 'Somebody Else' },
    ])
    const [own, other] = (await mountIt()).findAll('li')
    expect(own!.text()).toContain('Band')
    expect(other!.text()).toContain('Somebody Else')
  })

  it('puts an album the files would complete before others that fit alike', async () => {
    const there = (songs: number, completes: boolean) => ({ there: { songs, completes } })
    vi.mocked(matchReleases).mockResolvedValue([
      candidate('r1'),
      { ...candidate('r2'), ...there(8, false), trackCount: 8 },
      { ...candidate('r3'), ...there(6, true), trackCount: 8 },
      { ...candidate('r4'), ...there(1, true), trackCount: 8 },
    ])
    vi.mocked(fitRelease).mockImplementation(async ({ release }) => ({
      files: 2,
      fits: release === 'r4' ? 0 : 2,
      off: 0,
    }))
    const rows = (await mountIt()).findAll('li')
    const names = rows.map((row) => /Release (r\d)/.exec(row.text())![1])
    expect(names).toEqual(['r3', 'r1', 'r2', 'r4'])
    expect(rows[0]!.text()).toContain(t('tagging.match.completes', { n: 6, total: 8 }))
    expect(rows[2]!.text()).toContain(t('tagging.match.there', { n: 8, total: 8 }))
  })

  it('starts by itself with what the files say, and hands on the pick', async () => {
    const wrapper = await mountIt()
    expect(matchReleases).toHaveBeenCalledWith({ files })
    await wrapper.find('li button').trigger('click')
    expect(wrapper.emitted('pick')!.at(-1)).toEqual([candidate('r1'), {}])
  })

  it('opens the first one by itself only when it surely fits', async () => {
    const picked = async (change: Partial<ReleaseCandidate>) => {
      vi.mocked(matchReleases).mockResolvedValue([{ ...candidate('r1'), ...change }])
      return !!(await mountIt()).emitted('pick')
    }
    expect(await picked({})).toBe(true)
    expect(await picked({ trackCount: 3 })).toBe(false)
    expect(await picked({ score: 60 })).toBe(false)
    expect(await picked({ score: 60, trackCount: 3, own: true })).toBe(true)
  })

  it('opens the one a link names, however badly it fits', async () => {
    const wrapper = await mountIt()
    vi.mocked(matchReleases).mockResolvedValue([{ ...candidate(ID), score: 10 }])
    await link(wrapper).setValue(`https://musicbrainz.org/release/${ID}`)
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.emitted('pick')!.at(-1)![0]).toMatchObject({ id: ID })
  })

  it('does not take the place of an edition opened while it listened', async () => {
    const wrapper = await mountIt()
    const picks = () => wrapper.emitted('pick')!.length
    const before = picks()
    await wrapper.setProps({ picked: 'other' })
    await listen(wrapper)!.trigger('click')
    await flushPromises()
    expect(picks()).toBe(before)
    // It is only compared better by it.
    expect(wrapper.emitted('heard')).toEqual([[sounds]])
  })

  it('searches with changed words', async () => {
    const wrapper = await mountIt()
    await wrapper.findAll('input')[1]!.setValue('Other')
    await wrapper.find('form').trigger('submit')
    expect(matchReleases).toHaveBeenLastCalledWith({ files, artist: 'Band', album: 'Other' })
  })

  it('opens a pasted link, and says when it is none', async () => {
    const wrapper = await mountIt()
    await link(wrapper).setValue('https://example.org/')
    await wrapper.find('form').trigger('submit')
    expect(matchReleases).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain(t('tagging.match.linkWrong'))

    await link(wrapper).setValue(`https://musicbrainz.org/release/${ID}`)
    await wrapper.find('form').trigger('submit')
    expect(matchReleases).toHaveBeenLastCalledWith({ files, release: ID })
  })

  it('shows only the answer to the last search', async () => {
    let first!: (found: ReleaseCandidate[]) => void
    vi.mocked(matchReleases)
      .mockReturnValueOnce(new Promise((resolve) => (first = resolve)))
      .mockResolvedValueOnce([candidate('r2')])
    const wrapper = await mountIt()
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    first([candidate('r1')])
    await flushPromises()
    expect(wrapper.text()).toContain('Release r2')
    expect(wrapper.text()).not.toContain('Release r1')
  })

  it('tells nothing found from MusicBrainz being away', async () => {
    vi.mocked(matchReleases).mockResolvedValue([])
    expect((await mountIt()).text()).toContain(t('tagging.match.none'))
    vi.mocked(matchReleases).mockRejectedValue(
      new ConnectApiError('x', { detail: 'musicbrainz_unreachable' }),
    )
    const wrapper = await mountIt()
    expect(wrapper.text()).toContain(t('tagging.refused.musicbrainz_unreachable'))
    expect(wrapper.text()).not.toContain(t('tagging.match.none'))
  })

  it('searches again with what was heard, which goes with the pick', async () => {
    const wrapper = await mountIt()
    await listen(wrapper)!.trigger('click')
    await flushPromises()
    expect(listenToSongs).toHaveBeenCalledWith(['a', 'b'], expect.any(Function))
    expect(matchReleases).toHaveBeenLastCalledWith({ files, sounds })
    await wrapper.find('li button').trigger('click')
    expect(wrapper.emitted('pick')!.at(-1)![1]).toEqual(sounds)
  })

  it('hears nothing twice', async () => {
    await listen(await mountIt())!.trigger('click')
    await flushPromises()
    const again = await mountIt()
    expect(matchReleases).toHaveBeenLastCalledWith({ files, sounds })
    await listen(again)!.trigger('click')
    await flushPromises()
    expect(listenToSongs).toHaveBeenCalledOnce()
  })

  it('starts with what the library kept, and listens only for the rest', async () => {
    const read = (id: string) => ({ id, duration: 200, sound: sounds.a }) as unknown as TagFile
    rememberSounds([read('a')])
    const wrapper = await mountIt()
    expect(matchReleases).toHaveBeenLastCalledWith({ files, sounds: { a: sounds.a } })
    await listen(wrapper)!.trigger('click')
    await flushPromises()
    expect(listenToSongs).toHaveBeenCalledWith(['b'], expect.any(Function))

    rememberSounds([read('b')])
    expect(listen(await mountIt())).toBeUndefined()
  })

  it('says of every edition how many files it fits, one after another', async () => {
    const ids = ['r1', 'r2', 'r3', 'r4', 'r5', 'r6', 'r7']
    vi.mocked(matchReleases).mockResolvedValue(ids.map(candidate))
    let answer!: (fit: EditionFit) => void
    vi.mocked(fitRelease)
      .mockResolvedValueOnce({ files: 2, fits: 1, off: 1 })
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
    const wrapper = await mountIt()
    const cards = () => wrapper.findAll('li').map((card) => card.text())
    expect(cards()).toHaveLength(ids.length)
    const card = (id: string) => cards().find((text) => text.includes(`Release ${id}`))
    expect(card('r1')).toContain(t('tagging.fit.files', { n: 1, total: 2 }))
    expect(card('r2')).toContain(t('tagging.fit.comparing'))
    expect(fitRelease).toHaveBeenCalledTimes(2)
    answer({ files: 2, fits: 0, off: 2 })
    await flushPromises()
    expect(card('r2')).toContain(t('tagging.fit.files', { n: 0, total: 2 }))
    expect(fitRelease).toHaveBeenCalledTimes(ids.length)
  })

  it('lists what fits most first, once all are compared and the mouse is away', async () => {
    const compareAll = async (between: (wrapper: Wrapper) => Promise<void>) => {
      vi.mocked(matchReleases).mockResolvedValue(['r1', 'r2', 'r3', 'r4'].map(candidate))
      let answer!: (fit: EditionFit) => void
      vi.mocked(fitRelease).mockImplementation(() => new Promise((resolve) => (answer = resolve)))
      const wrapper = await mountIt()
      for (const fits of [0, 1, 2]) {
        answer({ files: 2, fits, off: 0 })
        await flushPromises()
      }
      expect(order(wrapper)).toEqual(['r1', 'r2', 'r3', 'r4'])
      await between(wrapper)
      // As many as another: the likelier one by its name stays ahead.
      answer({ files: 2, fits: 1, off: 0 })
      await flushPromises()
      return wrapper
    }
    const order = (wrapper: Wrapper) =>
      wrapper.findAll('li').map((card) => card.text().match(/Release (r\d)/)![1])
    const sorted = ['r3', 'r2', 'r4', 'r1']
    expect(order(await compareAll(async () => {}))).toEqual(sorted)

    const list = (wrapper: Wrapper) => wrapper.find('.tag-search__list')
    const pointed = await compareAll(async (wrapper) => {
      // Leaving it before the end does not sort it either.
      await list(wrapper).trigger('mouseenter')
      await list(wrapper).trigger('mouseleave')
      expect(order(wrapper)).toEqual(['r1', 'r2', 'r3', 'r4'])
      await list(wrapper).trigger('mouseenter')
    })
    expect(order(pointed)).toEqual(['r1', 'r2', 'r3', 'r4'])
    await list(pointed).trigger('mouseleave')
    expect(order(pointed)).toEqual(sorted)
  })

  it('stops comparing once it is left, or MusicBrainz stays away', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(matchReleases).mockResolvedValue(['r1', 'r2', 'r3', 'r4', 'r5', 'r6'].map(candidate))
    vi.mocked(fitRelease).mockRejectedValue(new Error('away'))
    const wrapper = await mountIt()
    expect(vi.mocked(fitRelease).mock.calls.length).toBeLessThan(6)
    expect(wrapper.text()).toContain(t('tagging.fit.notCompared'))

    let answer!: (fit: EditionFit) => void
    vi.mocked(fitRelease)
      .mockReset()
      .mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const left = await mountIt()
    left.unmount()
    answer({ files: 2, fits: 2, off: 0 })
    await flushPromises()
    expect(fitRelease).toHaveBeenCalledOnce()
  })

  it('does not offer to listen where it cannot', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unavailable' })
    expect(listen(await mountIt())).toBeUndefined()
  })

  it('has a key entered first, then goes on listening', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    const wrapper = await mountIt()
    await listen(wrapper)!.trigger('click')
    expect(listenToSongs).not.toHaveBeenCalled()
    wrapper.findComponent(TagAcoustId).vm.$emit('update:link', { state: 'linked' })
    await flushPromises()
    expect(listenToSongs).toHaveBeenCalledOnce()
    expect(wrapper.findComponent(TagAcoustId).exists()).toBe(false)
  })

  it('asks for a key again when the one there is no longer good', async () => {
    vi.mocked(listenToSongs).mockRejectedValue(
      new ConnectApiError('x', { detail: 'acoustid_key_needed' }),
    )
    const wrapper = await mountIt()
    await listen(wrapper)!.trigger('click')
    await flushPromises()
    expect(wrapper.findComponent(TagAcoustId).exists()).toBe(true)
  })
})
