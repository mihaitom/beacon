// The shelf/chevron mechanics (paging, wrap mode) are CardShelf.vue's own
// responsibility and tested there — this file only covers what's specific
// to *this* shelf: the artist card markup and its external-service links.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import type { ArtworkView } from '@/types/events'
import * as deezerApi from '@/services/connect/deezer'
import type { DeezerTrack } from '@/services/connect/deezer'
import { usePartyStore } from '@/stores/party'
import { usePlaybackStore } from '@/stores/playback'
import ExternalLinksMenu from '../ExternalLinksMenu.vue'
import SimilarArtistsShelf, { type SimilarArtistDisplay } from '../SimilarArtistsShelf.vue'

const vuetify = createVuetify({ components, directives })

function makeArtist(overrides: Partial<SimilarArtistDisplay> = {}): SimilarArtistDisplay {
  return {
    mbid: 'mb-1',
    name: 'The Tide',
    imageUrl: 'https://art/tide.jpg',
    largeImageUrl: 'https://art/tide-xl.jpg',
    // HomeView's lookup always leaves at least a musicbrainz entry — see
    // SimilarArtistDisplay's own docstring.
    links: { musicbrainz: 'https://musicbrainz.org/artist/mb-1' },
    ...overrides,
  } as SimilarArtistDisplay
}

function mountShelf(artists: SimilarArtistDisplay[] = [makeArtist()], loading = false) {
  return mount(SimilarArtistsShelf, {
    props: { title: 'New artists to explore', artists, loading },
    global: { plugins: [vuetify, i18n], stubs: { CoverArt: true } },
  })
}

/** Everything the artwork viewer was asked to show while `run` ran. */
function shown(run: () => void): ArtworkView[] {
  const views: ArtworkView[] = []
  const listener = (view: ArtworkView): void => {
    views.push(view)
  }
  emitter.on('showArtwork', listener)
  run()
  emitter.off('showArtwork', listener)
  return views
}

describe('SimilarArtistsShelf', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
    vi.spyOn(deezerApi, 'getDeezerStatus').mockResolvedValue({ available: true, previews: true })
  })

  describe('opening the photo full size', () => {
    it('shows the artist photo when the card art is clicked', () => {
      // These cards are the one place in the app with artwork and no other
      // left-click meaning of their own — the card is deliberately not a
      // link, since an artist nobody owns has no page here to go to.
      const wrapper = mountShelf([makeArtist({ name: 'The Tide' })])

      const views = shown(() => {
        void wrapper.get('.similar-artists-card-art-button').trigger('click')
      })

      expect(views).toHaveLength(1)
      expect(views[0]).toMatchObject({
        // The big one: the viewer fills most of the window, where the
        // card's own 250px looked like 250px blown up.
        imageUrl: 'https://art/tide-xl.jpg',
        // And the card's own picture underneath it, so the viewer is
        // filled the instant it opens rather than showing a skeleton over
        // an image the person was already looking at.
        placeholderImageUrl: 'https://art/tide.jpg',
        title: 'The Tide',
        // Same shape the card itself draws it in, so it does not change on
        // the way into the viewer.
        rounded: true,
      })
      // Nothing to resolve through the cover-art batch: this artist is not
      // in the library, which is the point of the shelf.
      expect(views[0]!.coverArtId).toBeUndefined()
    })

    it('falls back to the card photo when the lookup found only one size', () => {
      const wrapper = mountShelf([makeArtist({ largeImageUrl: null })])

      const views = shown(() => {
        void wrapper.get('.similar-artists-card-art-button').trigger('click')
      })

      expect(views[0]).toMatchObject({
        imageUrl: 'https://art/tide.jpg',
        placeholderImageUrl: 'https://art/tide.jpg',
      })
    })

    it('offers no click for an artist with no photo at all', () => {
      // There would be nothing to open but the fallback icon.
      const wrapper = mountShelf([makeArtist({ imageUrl: null })])

      expect(wrapper.find('.similar-artists-card-art-button').exists()).toBe(false)
      expect(wrapper.find('.similar-artists-card-art').exists()).toBe(true)
    })

    it('leaves the links menu alone', () => {
      // The menu behind the name has its own destinations — the artwork
      // click must not swallow those.
      const wrapper = mountShelf([makeArtist()])

      const views = shown(() => {
        void wrapper.get('.similar-artists-card-title button').trigger('click')
      })

      expect(views).toEqual([])
    })
  })

  it('renders one card per artist under its own heading', () => {
    const wrapper = mountShelf([
      makeArtist({ mbid: 'mb-1', name: 'The Tide' }),
      makeArtist({ mbid: 'mb-2', name: 'Harbor Lights' }),
    ])

    expect(wrapper.get('.section-title').text()).toBe('New artists to explore')
    const cards = wrapper.findAll('.similar-artists-card')
    expect(cards).toHaveLength(2)
    expect(cards[1]!.text()).toContain('Harbor Lights')
  })

  it('draws enough placeholders to fill the row it is actually in', async () => {
    // This shelf and Home's Discover album shelf are the two slow enough to
    // load for anyone to see their loading state, which is where a fixed
    // count showed: on a wide window the row sat visibly half empty.
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1420)

    const wrapper = mountShelf([], true)
    // The row is measured on mount, i.e. after the first render — the
    // placeholders it decides on land on the next one.
    await nextTick()

    // Eight 160px cards with their 20px gaps fit in 1420px, plus one more
    // half off the edge so the row reads as continuing.
    expect(wrapper.findAll('.similar-artists-card')).toHaveLength(9)
    width.mockRestore()
  })

  it('keeps its own placeholder count where nothing can be measured', async () => {
    // jsdom lays nothing out — a width of zero must leave the default
    // standing rather than collapsing the row to a single card.
    const wrapper = mountShelf([], true)
    await nextTick()

    expect(wrapper.findAll('.similar-artists-card')).toHaveLength(15)
  })

  it('hides itself entirely when the lookup came back with nobody', () => {
    // Its host renders it unconditionally, so this is what keeps an empty
    // heading off the Home view.
    const wrapper = mountShelf([])

    expect(wrapper.findComponent({ name: 'CardShelf' }).exists()).toBe(false)
  })

  it('offers every service the lookup found, rather than picking one', () => {
    const wrapper = mountShelf([
      makeArtist({
        links: {
          deezer: 'https://deezer.com/artist/1',
          musicbrainz: 'https://musicbrainz.org/artist/mb-1',
        },
      }),
    ])

    // How the menu opens them is ExternalLinksMenu.test.ts's.
    const links = wrapper.findComponent(ExternalLinksMenu).props('links')
    expect(links.map((link) => link.url)).toEqual([
      'https://deezer.com/artist/1',
      'https://musicbrainz.org/artist/mb-1',
    ])
  })

  it('is the menu that links, not the card itself', () => {
    // Unlike an owned artist's card, there is no in-app page to navigate
    // to — the card deliberately isn't a link.
    const wrapper = mountShelf()

    expect(wrapper.get('.similar-artists-card').element.tagName).toBe('DIV')
    expect(wrapper.get('.similar-artists-card').find('a.similar-artists-card-name').exists()).toBe(
      false,
    )
  })

  it('is passed through to CardShelf as its title', () => {
    const wrapper = mountShelf()

    expect(wrapper.getComponent({ name: 'CardShelf' }).props('title')).toBe(
      'New artists to explore',
    )
  })

  describe('previewing an artist', () => {
    function deezerTrack(deezerId: number, title: string): DeezerTrack {
      return {
        title,
        artist: 'The Tide',
        mbid: '',
        album: 'Low Water',
        coverArtUrl: '',
        duration: 200,
        deezerId,
      }
    }

    function previewButton(wrapper: ReturnType<typeof mountShelf>) {
      return wrapper.get('.similar-artists-card-preview')
    }

    it("plays the artist's Deezer top tracks, in their order, as one preview", async () => {
      const fetch = vi
        .spyOn(deezerApi, 'getDeezerTracks')
        .mockResolvedValue([
          deezerTrack(3, 'Third'),
          deezerTrack(0, 'No id'),
          deezerTrack(1, 'First'),
        ])
      const start = vi.spyOn(usePlaybackStore(), 'startTracksPreview').mockResolvedValue()
      const wrapper = mountShelf([makeArtist({ name: 'The Tide' })])

      await previewButton(wrapper).trigger('click')
      await flushPromises()

      expect(fetch).toHaveBeenCalledWith({ op: 'artist', artist: 'The Tide', limit: 6 })
      // A track without a Deezer id has no preview to fetch.
      expect(start.mock.calls[0]![0].map((song) => [song.id, song.title])).toEqual([
        ['deezer:3', 'Third'],
        ['deezer:1', 'First'],
      ])
    })

    it('offers none once Deezer has no previews any more', async () => {
      vi.mocked(deezerApi.getDeezerStatus).mockResolvedValue({ available: true, previews: false })
      const wrapper = mountShelf()
      await flushPromises()

      expect(wrapper.find('.similar-artists-card-preview').exists()).toBe(false)
    })

    it('stops its own preview on a second click', async () => {
      vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([deezerTrack(3, 'Third')])
      const playback = usePlaybackStore()
      vi.spyOn(playback, 'startTracksPreview').mockImplementation(async (songs) => {
        playback.preview = { songs, picks: [0], index: 0, resumeAt: 0, whole: false }
      })
      const end = vi.spyOn(playback, 'endPreview').mockImplementation(() => {})
      const wrapper = mountShelf()

      await previewButton(wrapper).trigger('click')
      await flushPromises()
      expect(end).not.toHaveBeenCalled()
      await previewButton(wrapper).trigger('click')
      await flushPromises()

      expect(end).toHaveBeenCalledTimes(1)
    })

    it("a preview of another artist is not this card's to stop", async () => {
      vi.spyOn(deezerApi, 'getDeezerTracks')
        .mockResolvedValueOnce([deezerTrack(3, 'Third')])
        .mockResolvedValueOnce([deezerTrack(4, 'Fourth')])
      const playback = usePlaybackStore()
      const start = vi.spyOn(playback, 'startTracksPreview').mockImplementation(async (songs) => {
        playback.preview = { songs, picks: [0], index: 0, resumeAt: 0, whole: false }
      })
      const end = vi.spyOn(playback, 'endPreview').mockImplementation(() => {})
      const wrapper = mountShelf([
        makeArtist({ mbid: 'a', name: 'A' }),
        makeArtist({ mbid: 'b', name: 'B' }),
      ])
      const [first, second] = wrapper.findAll('.similar-artists-card-preview')

      await first!.trigger('click')
      await flushPromises()
      await second!.trigger('click')
      await flushPromises()

      expect(end).not.toHaveBeenCalled()
      expect(start).toHaveBeenCalledTimes(2)
    })

    it('marks an artist Deezer has no top tracks for, without playing anything', async () => {
      vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([])
      const start = vi.spyOn(usePlaybackStore(), 'startTracksPreview').mockResolvedValue()
      const wrapper = mountShelf()

      await previewButton(wrapper).trigger('click')
      await flushPromises()

      expect(start).not.toHaveBeenCalled()
      expect(previewButton(wrapper).attributes('disabled')).toBeDefined()
    })

    it('leaves the button to be tried again after a failed lookup', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(deezerApi, 'getDeezerTracks').mockRejectedValue(new Error('502'))
      const wrapper = mountShelf()

      await previewButton(wrapper).trigger('click')
      await flushPromises()

      expect(previewButton(wrapper).attributes('disabled')).toBeUndefined()
    })

    it('is not offered while party guests would hear it', () => {
      const party = usePartyStore()
      party.enabled = true
      party.hostedHere = true
      const wrapper = mountShelf()

      expect(previewButton(wrapper).attributes('disabled')).toBeDefined()
    })
  })
})
