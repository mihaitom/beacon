import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import { makeSong } from '@/stores/__tests__/fixtures'
import SongContextMenu from '@/components/library/SongContextMenu.vue'
import type { DayPlay } from '@/services/library/statsLog'
import StatsDay from '../StatsDay.vue'

const vuetify = createVuetify({ components, directives })

function dayPlay(id: string, over: Partial<DayPlay> = {}): DayPlay {
  return {
    id,
    time: new Date(2026, 10, 8, 9, 5),
    title: `Song ${id}`,
    artist: 'Artist',
    album: '',
    coverArtId: null,
    genre: '',
    duration: 0,
    source: 'beacon',
    ...over,
  }
}

function mountDay(props: Record<string, unknown> = {}) {
  setActivePinia(createPinia())
  vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
  return mount(StatsDay, {
    props: { date: new Date(2026, 10, 8), ...props },
    global: {
      plugins: [vuetify, i18n],
      stubs: { CoverArt: true, RouterLink: RouterLinkStub },
    },
  })
}

describe('StatsDay', () => {
  it('says so when nothing was played', () => {
    const wrapper = mountDay({ plays: [] })
    expect(wrapper.text()).toContain(i18n.global.t('stats.dayEmpty'))
  })

  it('links a play to its album only when the album is known', () => {
    const wrapper = mountDay({ plays: [dayPlay('a', { albumId: 'alb' }), dayPlay('b')] })
    const links = wrapper.findAllComponents(RouterLinkStub)
    expect(links.map((link) => link.props('to'))).toEqual(['/albums/alb'])
  })

  it("adds up the day's listening time from the plays' lengths", () => {
    const wrapper = mountDay({
      plays: [dayPlay('a', { duration: 3000 }), dayPlay('b', { duration: 1800 })],
    })
    expect(wrapper.text()).toContain(i18n.global.t('stats.dayHours', { h: 1, m: 20 }))
  })

  it('opens the song menu only for a play the library has', async () => {
    const song = makeSong('lib')
    const wrapper = mountDay({ plays: [dayPlay('a', { song }), dayPlay('b')] })
    const card = (title: string) =>
      wrapper.findAll('.stats-day__card').find((row) => row.text().includes(title))!

    const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true })
    card('Song b').element.dispatchEvent(event)
    await flushPromises()
    // Left to the browser rather than swallowed.
    expect(event.defaultPrevented).toBe(false)
    expect(wrapper.findComponent(SongContextMenu).exists()).toBe(false)

    await card('Song a').trigger('contextmenu')
    await flushPromises()
    expect(wrapper.findComponent(SongContextMenu).props('song')).toStrictEqual(song)
  })

  it('names the hour and its plays when a bar is pointed at', async () => {
    const wrapper = mountDay({ plays: [dayPlay('a'), dayPlay('b')] })
    const bar = wrapper.findAll('.stats-day__bar')[9]!
    await bar.trigger('pointerover')
    const tips = wrapper.findComponent({ name: 'StatsTipBubble' })
    expect((tips.vm as unknown as { text: string }).text).toMatch(/: 2$/)
  })

  it('starts a new session after a long silence, not between songs', () => {
    const at = (h: number, m: number) => new Date(2026, 10, 8, h, m)
    const wrapper = mountDay({
      plays: [
        dayPlay('a', { time: at(8, 0) }),
        dayPlay('b', { time: at(8, 15) }),
        dayPlay('c', { time: at(20, 0) }),
      ],
    })
    const sessions = (wrapper.vm as unknown as { sessions: { plays: DayPlay[] }[] }).sessions
    expect(sessions.map((session) => session.plays.map((play) => play.id))).toEqual([
      ['a', 'b'],
      ['c'],
    ])
  })
})
