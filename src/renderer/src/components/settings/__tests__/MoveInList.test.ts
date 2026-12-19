// What moving in brings, to choose from: only kinds with something new, the
// playlists one by one.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { MoveInChoice, MoveInReport } from '@/services/connect/ownLibrary'
import MoveInList from '../MoveInList.vue'

const vuetify = createVuetify({ components, directives })
const REPORT: MoveInReport = {
  songs: { sent: 1, matched: 1 },
  albums: { sent: 0, matched: 0 },
  artists: { sent: 0, matched: 0 },
  again: false,
  playsFromNow: false,
  favourites: 0,
  ratings: 0,
  plays: 0,
  playedSongs: 0,
  playlists: [
    { ref: 'p1', name: 'Summer', songs: 5, smart: false, asSongs: false },
    { ref: 'p2', name: 'Winter', songs: 2, smart: false, asSongs: false },
  ],
  bookmarks: 0,
  queue: 0,
  queueKept: false,
  radioStations: 0,
  missing: [],
  missingMore: 0,
  beacon: {
    history: true,
    confirmed: true,
    plays: 3,
    lyrics: 0,
    settings: 0,
    presets: 1,
    castRules: false,
  },
  doneAt: 0,
}
const CHOICE: MoveInChoice = {
  favourites: true,
  ratings: true,
  plays: true,
  playlists: ['p1', 'p2'],
  bookmarks: true,
  queue: true,
  radioStations: true,
  settings: true,
  castRules: true,
}

function mountIt(choice: MoveInChoice | null = CHOICE) {
  const wrapper = mount(MoveInList, {
    props: { report: REPORT, choice },
    global: { plugins: [vuetify, i18n] },
  })
  const last = () => wrapper.emitted('update:choice')?.at(-1)?.[0] as MoveInChoice
  return { wrapper, last, boxes: () => wrapper.findAll('input[type="checkbox"]') }
}

describe('MoveInList', () => {
  it('offers only what there is, presets with the settings', () => {
    const { wrapper } = mountIt()
    const rows = (wrapper.vm as unknown as { rows: { key: string; value: number }[] }).rows
    expect(rows.map((row) => row.key)).toEqual(['plays', 'playlists', 'settings'])
    // Dated plays alone count too.
    expect(rows[0]!.value).toBe(3)
  })

  it('takes a tick off one kind, all playlists, or one of them', async () => {
    const { wrapper, boxes, last } = mountIt()
    await boxes()[0]!.setValue(false)
    expect(last()).toEqual({ ...CHOICE, plays: false })
    await boxes()[1]!.setValue(false)
    expect(last()).toEqual({ ...CHOICE, playlists: [] })

    await wrapper.get('button').trigger('click')
    await boxes()[2]!.setValue(false)
    expect(last()).toEqual({ ...CHOICE, playlists: ['p2'] })
    await wrapper.setProps({ choice: { ...CHOICE, playlists: ['p2'] } })
    await boxes()[2]!.setValue(true)
    expect(new Set(last().playlists)).toEqual(new Set(['p1', 'p2']))
  })

  it('is only read once done', () => {
    expect(mountIt(null).boxes()).toHaveLength(0)
  })
})
