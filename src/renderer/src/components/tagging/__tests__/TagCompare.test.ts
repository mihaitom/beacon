// The files beside an edition: which song each one is, what speaks against
// it, and what is missing.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { HeardSounds, ReleaseMatch, TagFile, TrackFit } from '@/services/connect/tagging'
import TagCompare from '../TagCompare.vue'
import TagVerdict from '../TagVerdict.vue'

const t = i18n.global.t

const fileOf = (id: string, duration = 200) =>
  ({ id, path: `Album/${id}`, duration, fields: {}, locked: '' }) as unknown as TagFile

function matchOf(
  tracks: number,
  pairs: Record<string, [track: string | null, fit: TrackFit, given?: string]>,
): ReleaseMatch {
  return {
    release: { id: 'r', title: 'Album', artist: 'Band' },
    tracks: Array.from({ length: tracks }, (_, i) => ({
      id: `t${i + 1}`,
      disc: 1,
      position: i + 1,
      number: '',
      title: `Song ${i + 1}`,
      artist: '',
      length: 200,
    })),
    pairs: Object.fromEntries(
      Object.entries(pairs).map(([id, [track, fit, given]]) => [
        id,
        { track, fit, given, confidence: 'high', notes: [] },
      ]),
    ),
  } as unknown as ReleaseMatch
}

function mountIt(files: TagFile[], match: ReleaseMatch, sounds: HeardSounds = {}) {
  return mount(TagCompare, {
    props: { files, match, sounds, changes: [] },
    global: {
      plugins: [createVuetify({ components, directives }), i18n, createPinia()],
      stubs: {
        ListenButton: true,
        CoverArt: true,
        VVirtualScroll: {
          props: ['items'],
          template: '<div><slot v-for="item in items" :item="item" /></div>',
        },
      },
    },
  })
}

const rowsOf = (wrapper: ReturnType<typeof mountIt>) =>
  wrapper.findAll('[role="listitem"]').map((row) => row.text())
/** What is said beside the list about the song in this row. */
async function detailOf(wrapper: ReturnType<typeof mountIt>, row: number) {
  await wrapper.findAll('[data-list-row]')[row]!.trigger('click')
  return wrapper.get('.tag-file')
}

describe('TagCompare', () => {
  it('goes by the edition, with what is missing in its place', () => {
    const files = [fileOf('two.mp3', 114), fileOf('one.mp3')]
    const match = matchOf(3, { 'one.mp3': ['t3', 'fits'], 'two.mp3': ['t1', 'length'] })
    const [first, second, third] = rowsOf(mountIt(files, match))
    expect(first).toContain('two.mp3')
    expect(first).toContain(t('tagging.fit.say.shorter', { time: '1:26' }))
    expect(second).toContain('Song 2')
    expect(second).toContain(t('tagging.fit.say.missing'))
    expect(third).toContain('one.mp3')
    expect(third).toContain(t('tagging.fit.say.fits'))
  })

  it('shows the songs the album has already, and which would be there twice', () => {
    const there = (title: string) => ({
      id: title,
      title,
      path: `Old/${title}.flac`,
      duration: 200,
    })
    const files = [fileOf('one.mp3')]
    const match = {
      ...matchOf(3, { 'one.mp3': ['t1', 'fits'] }),
      there: { t1: there('Twice'), t2: there('Mine') },
    }
    const wrapper = mountIt(files, match)
    const [first, second, third] = rowsOf(wrapper)
    expect(first).toContain(t('tagging.fit.thereToo', { file: 'Twice.flac' }))
    expect(second).toContain('Mine.flac')
    expect(second).toContain(t('tagging.fit.say.there'))
    expect(second).not.toContain(t('tagging.fit.say.missing'))
    expect(third).toContain(t('tagging.fit.say.missing'))

    const verdict = mount(TagVerdict, { props: { files, match }, global: { plugins: [i18n] } })
    expect(verdict.text()).toContain(t('tagging.fit.facts.there', { n: 1 }, 1))
    expect(verdict.text()).toContain(t('tagging.fit.facts.missing', { n: 1 }, 1))
  })

  it('says what is doubtful about a song that is as long as its track', async () => {
    const files = [fileOf('a.mp3'), fileOf('b.mp3')]
    const match = matchOf(2, { 'a.mp3': ['t1', 'fits'], 'b.mp3': ['t2', 'fits'] })
    match.pairs['a.mp3']!.notes = ['title']
    const wrapper = mountIt(files, match)
    expect(rowsOf(wrapper)[0]).toContain(t('tagging.fit.say.title'))
    expect(rowsOf(wrapper)[1]).toContain(t('tagging.fit.say.fits'))
    const verdict = mount(TagVerdict, { props: { files, match }, global: { plugins: [i18n] } })
    const fact = t('tagging.fit.facts.title', { n: 1 }, 1)
    expect(verdict.text()).toContain(fact)

    // Whoever chose the track has seen its title.
    await wrapper.setProps({ chosen: ['a.mp3'] })
    expect(rowsOf(wrapper)[0]).toContain(t('tagging.fit.say.fits'))
    await verdict.setProps({ chosen: ['a.mp3'] })
    expect(verdict.text()).not.toContain(fact)
  })

  it('offers no tick for a song nothing would be written into', async () => {
    const files = [fileOf('a.mp3'), fileOf('b.mp3')]
    const wrapper = mountIt(files, matchOf(1, { 'a.mp3': ['t1', 'fits'], 'b.mp3': [null, 'none'] }))
    const ticks = () => wrapper.findAll('input[type="checkbox"]').length
    expect(ticks()).toBe(1)
    expect(wrapper.text()).toContain(t('tagging.fit.outsideHint'))
    // An import takes it in with the others.
    await wrapper.setProps({ waiting: true })
    expect(ticks()).toBe(2)
    expect(wrapper.text()).not.toContain(t('tagging.fit.outsideHint'))
  })

  it('has a trash for a second file of a song, but not in the import folder', async () => {
    const files = [fileOf('a.mp3'), fileOf('b.mp3'), fileOf('c.mp3')]
    const match = matchOf(1, {
      'a.mp3': ['t1', 'fits'],
      'b.mp3': [null, 'double', 't1'],
      'c.mp3': [null, 'none'],
    })
    const wrapper = mountIt(files, match)
    const trash = () =>
      wrapper.findAll('button').filter((b) => b.text() === t('tagging.single.toTrash'))
    await detailOf(wrapper, 1)
    expect(trash()).toHaveLength(1)
    await trash()[0]!.trigger('click')
    expect(wrapper.emitted('trash')).toEqual([[files[1]]])
    await wrapper.setProps({ waiting: true })
    expect(trash()).toHaveLength(0)
  })

  it('sets apart what is no song of it: another file has the track, or none fits', () => {
    const files = ['a.wav', 'a.mp3', 'b.mp3'].map((id) => fileOf(id))
    const match = matchOf(1, {
      'a.wav': ['t1', 'fits'],
      'a.mp3': [null, 'double', 't1'],
      'b.mp3': [null, 'none'],
    })
    const wrapper = mountIt(files, match)
    expect(wrapper.text()).toContain(t('tagging.fit.outside'))
    const [, double, none] = rowsOf(wrapper)
    expect(double).toContain(t('tagging.pair.given', { file: 'a.wav' }))
    expect(double).toContain(t('tagging.fit.say.double'))
    expect(none).toContain(t('tagging.pair.none'))
  })

  it('says what a song sounds like, and that nobody knows it only where it does not fit', async () => {
    const song = { id: 'r', title: 'Satisfy You', artists: [{ id: '', name: 'Puff Daddy' }] }
    const sounds = {
      a: { id: 'x', sure: true, songs: [{ id: 'q', title: '', artists: [] }, song] },
      b: { id: '', sure: false, songs: [] },
      c: { id: 'x', sure: true, songs: [song] },
      d: { id: '', sure: false, songs: [] },
    }
    const match = matchOf(4, {
      a: ['t1', 'other'],
      b: ['t2', 'length'],
      c: ['t3', 'fits'],
      d: ['t4', 'fits'],
    })
    const files = ['a', 'b', 'c', 'd'].map((id) => fileOf(id))
    const wrapper = mountIt(files, match, sounds)
    const said: string[] = []
    for (const row of files.keys()) said.push((await detailOf(wrapper, row)).text())
    const [other, unknown, fits, rare] = said
    expect(other).toContain(t('tagging.fit.soundsLike', { song: 'Puff Daddy - Satisfy You' }))
    expect(unknown).toContain(t('tagging.fit.soundUnknown'))
    // Not gone once the right release is picked.
    expect(fits).toContain(t('tagging.fit.soundsLike', { song: 'Puff Daddy - Satisfy You' }))
    expect(rare).not.toContain(t('tagging.fit.soundUnknown'))
  })

  it('names the song it is where AcoustID files another one with it', () => {
    const named = (title: string) => ({ id: title, title, artists: [] })
    const sounds = { a: { id: 'x', sure: true, songs: [named('Stray'), named('Song 1')] } }
    const match = matchOf(1, { a: ['t1', 'fits'] })
    match.pairs.a!.heard = 'Band - Song 1'
    const row = mountIt([fileOf('a')], match, sounds)
      .get('.tag-file')
      .text()
    expect(row).toContain(t('tagging.fit.soundsLike', { song: 'Band - Song 1' }))
    expect(row).not.toContain('Stray')
  })

  it('names the likeliest song where the sound is none of the edition', () => {
    const songs = ['The Hangovers', 'Madonna'].map((name) => ({
      id: name,
      title: 'Sorry',
      artists: [{ id: '', name }],
    }))
    const match = matchOf(1, { a: ['t1', 'other'] })
    match.pairs.a!.sounds = [
      { song: 'Madonna - Sorry', entries: 3 },
      { song: 'The Hangovers - Sorry', entries: 1 },
    ]
    const wrapper = mountIt([fileOf('a')], match, { a: { id: 'x', sure: true, songs } })
    const row = wrapper.get('.tag-file').text()
    expect(row).toContain(t('tagging.fit.soundsLike', { song: 'Madonna - Sorry' }))
    expect(row).toContain('The Hangovers - Sorry')
  })

  it('doubts a song the sound is hardly ever filed as, and says what else it could be', () => {
    const sounds = {
      a: { id: 'x', sure: true, songs: [{ id: 'q', title: 'Song 1', artists: [] }] },
    }
    const match = matchOf(1, { a: ['t1', 'length'] })
    Object.assign(match.pairs.a!, {
      heard: 'Band - Likely',
      stray: true,
      sounds: [
        { song: 'Band - Likely', entries: 6 },
        { song: 'Band - Song 1', entries: 1 },
      ],
    })
    const wrapper = mountIt([fileOf('a')], match, sounds)
    const says = wrapper.find('.sound-says')
    expect(says.text()).toContain(t('tagging.fit.soundsRather', { song: 'Band - Likely' }))
    expect(says.find('.text-success').exists()).toBe(false)
    expect(says.text()).toContain('Band - Song 1')
    expect(says.text()).toContain(t('tagging.fit.soundEntries', { n: 6 }, 6))
  })

  it('names the artist in the list only where that is not the one of the album', () => {
    const by = (id: string, artist: string) =>
      ({ ...fileOf(id), fields: { artist: [artist] } }) as unknown as TagFile
    const files = [by('a', 'Band'), by('b', 'Guest')]
    const wrapper = mountIt(files, matchOf(2, { a: ['t1', 'fits'], b: ['t2', 'fits'] }))
    const [own, guest] = rowsOf(wrapper)
    expect(own).not.toContain('Band')
    expect(guest).toContain('Guest')
    expect(wrapper.get('.tag-file h2').text()).toContain('Band')
  })

  it('stays with the file when that gets another track, and has it chosen once', async () => {
    const files = [fileOf('a'), fileOf('b')]
    const wrapper = mountIt(files, matchOf(3, { a: ['t1', 'fits'], b: ['t2', 'other'] }))
    const detail = await detailOf(wrapper, 1)
    await detail.get(`[aria-label="${t('tagging.pair.other')}: b"]`).trigger('click')
    const pick = async (title: string) => {
      const items = [...document.querySelectorAll<HTMLElement>('[role="listbox"] .v-list-item')]
      items.find((item) => item.textContent!.includes(title))!.click()
    }
    // The one it has already is no change.
    await pick('Song 2')
    expect(wrapper.emitted('pair')).toBeUndefined()
    await pick('Song 3')
    expect(wrapper.emitted('pair')).toEqual([['b', 't3']])
    await wrapper.setProps({ match: matchOf(3, { a: ['t1', 'fits'], b: ['t3', 'fits'] }) })
    expect(wrapper.get('.tag-file h2').text()).toBe('b')
    expect(wrapper.findAll('[data-list-row]')[2]!.attributes('aria-current')).toBe('true')
    wrapper.unmount()
  })

  it('has nothing to play, choose or delete for a song that is missing', async () => {
    const wrapper = mountIt([fileOf('a')], matchOf(2, { a: ['t1', 'fits'] }))
    const buttons = async (row: number) => {
      const detail = await detailOf(wrapper, row)
      return detail.findAll('button, listen-button-stub').length
    }
    expect(await buttons(0)).toBe(4)
    expect(await buttons(1)).toBe(0)
    expect(wrapper.findAll('[role="listitem"]')[1]!.find('listen-button-stub').exists()).toBe(false)
  })

  it('says what would be written, but not into a song left out or locked', async () => {
    const files = [fileOf('a')]
    const wrapper = mountIt(files, matchOf(1, { a: ['t1', 'fits'] }))
    const change = { name: 'title', before: ['Old'], after: ['New'] }
    await wrapper.setProps({ changes: [{ file: files[0]!, fields: [change], loose: [] }] })
    const text = () => wrapper.get('.tag-file').text()
    expect(text()).toContain('New')
    await wrapper.setProps({ leftOut: ['a'] })
    expect(text()).not.toContain('New')
    const locked = { ...files[0]!, locked: 'read_only' } as TagFile
    await wrapper.setProps({ leftOut: [], files: [locked] })
    expect(text()).not.toContain('New')
    expect(text()).toContain(t('tagging.locked.read_only'))
    const clear = wrapper.findAll('button').find((b) => b.text() === t('tagging.single.toClear'))!
    expect(clear.attributes('disabled')).toBeDefined()
  })

  it('opens the menu of a file from its row and from beside it', async () => {
    const files = [fileOf('a')]
    const wrapper = mountIt(files, matchOf(2, { a: ['t1', 'fits'] }))
    const [row, missing] = wrapper.findAll('[role="listitem"]')
    await missing!.trigger('contextmenu')
    expect(wrapper.emitted('menu')).toBeUndefined()
    await row!.trigger('contextmenu')
    await wrapper.get('.tag-file').trigger('contextmenu')
    expect(wrapper.emitted('menu')!.map(([, file]) => file)).toEqual([files[0], files[0]])
  })

  it('does not bury a few files under a box set', async () => {
    const wrapper = mountIt([fileOf('a')], matchOf(100, { a: ['t50', 'fits'] }))
    expect(rowsOf(wrapper)).toHaveLength(1)
    const more = wrapper.findAll('button').find((b) => b.text().includes('99'))!
    await more.trigger('click')
    expect(rowsOf(wrapper)).toHaveLength(100)
    // Nor is there no way to them where none of the files is on it.
    const none = mountIt([fileOf('a')], matchOf(100, { a: [null, 'none'] }))
    expect(none.findAll('button').some((b) => b.text().includes('100'))).toBe(true)
  })
})

describe('TagVerdict', () => {
  it('counts what fits and what does not', () => {
    const files = ['a', 'b', 'c', 'd', 'e'].map((id) => fileOf(id))
    const match = matchOf(4, {
      a: ['t1', 'fits'],
      b: ['t2', 'length'],
      c: ['t3', 'other'],
      d: [null, 'double', 't1'],
      e: [null, 'none'],
    })
    const text = mount(TagVerdict, {
      props: { files, match },
      global: { plugins: [createVuetify({ components, directives }), i18n] },
    }).text()
    expect(text).toContain(t('tagging.fit.verdict.wrong'))
    expect(text).toContain(t('tagging.fit.files', { n: 2, total: 5 }))
    for (const fact of ['length', 'other', 'double', 'none', 'missing'])
      expect(text).toContain(t(`tagging.fit.facts.${fact}`, { n: 1 }, 1))
  })
})
