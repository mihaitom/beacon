// Finding the release: by the files, by words, by a link, by ear.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  getAcoustId,
  listenToSongs,
  matchReleases,
  type MatchFile,
  type ReleaseCandidate,
} from '@/services/connect/tagging'
import TagAcoustId from '../TagAcoustId.vue'
import TagMatchSearch from '../TagMatchSearch.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  getAcoustId: vi.fn(),
  listenToSongs: vi.fn(),
  matchReleases: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const ID = '0b7a9f2e-1c4d-4e5f-8a6b-7c8d9e0f1a2b'
const files = [{ id: 'a' }, { id: 'b' }] as MatchFile[]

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
  vi.mocked(listenToSongs)
    .mockReset()
    .mockResolvedValue({ recordings: { a: ['rec'], b: [] }, releases: [] })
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
    // The open one is only paired better by it.
    await wrapper.setProps({ picked: 'r1' })
    await listen(wrapper)!.trigger('click')
    await flushPromises()
    expect(picks()).toBe(before + 1)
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
    expect(listenToSongs).toHaveBeenCalledWith(['a', 'b'])
    const recordings = { a: ['rec'], b: [] }
    expect(matchReleases).toHaveBeenLastCalledWith({ files, recordings })
    await wrapper.find('li button').trigger('click')
    expect(wrapper.emitted('pick')!.at(-1)![1]).toEqual(recordings)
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
