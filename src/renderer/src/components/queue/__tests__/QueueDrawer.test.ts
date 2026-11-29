import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TransitionGroup } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useDrawersStore } from '@/stores/drawers'
import { useLibraryStore } from '@/stores/library'
import { useTransitionsStore } from '@/stores/transitions'
import QueueDrawer from '../QueueDrawer.vue'
import { makeSong } from '@/stores/__tests__/fixtures'

const vuetify = createVuetify({ components, directives })

// QueueDrawer's <v-navigation-drawer> registers with Vuetify's layout
// system unconditionally (unlike v-footer, that isn't gated behind an
// `app` prop) — mounting it directly throws "Could not find injected
// layout" without a <v-app> ancestor to provide that. `host` is the real
// mount root; `drawer` is what test code actually asserts against.
function mountDrawer(mocks: Record<string, unknown> = {}) {
  const host = mount(
    { components: { QueueDrawer }, template: '<v-app><queue-drawer model-value /></v-app>' },
    { global: { plugins: [vuetify, i18n], mocks } },
  )
  return host.findComponent(QueueDrawer)
}

// jsdom never actually lays anything out — every element's
// getBoundingClientRect() is {top: 0, height: 0, ...} regardless of real
// DOM position. services/rowReorder.ts's dropHalf() compares
// event.clientY against that rect's own vertical midpoint, so under jsdom
// the midpoint is always 0: a positive clientY reliably reads as "bottom
// half of the row", zero or negative as "top half" — not a real geometry
// check here, but a deterministic stand-in for driving the same branch.
// Each row's own reveal stagger, as QueueDrawer binds it: the
// --queue-reveal-delay revealDelayStyle() produces, or undefined for a row
// that isn't part of the current reveal at all.
//
// A custom property rather than transition-delay itself, deliberately, and
// that is worth reading as part of the assertion rather than as a detail:
// only .queue-move-enter-active resolves it, so a stagger can no longer
// reach the FLIP settle that shares the same element. See
// revealDelayStyle() for what setting the real property inline did to it.
function revealDelays(wrapper: ReturnType<typeof mountDrawer>) {
  return wrapper.findAll('.queue-row').map((row) => {
    const match = /--queue-reveal-delay:\s*([^;]+)/.exec(row.attributes('style') ?? '')
    return match ? match[1]!.trim() : undefined
  })
}

const TOP_HALF = { clientY: 0 }
const BOTTOM_HALF = { clientY: 1 }

describe('QueueDrawer', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    // The drawer's open state is remembered now (see
    // services/queueDrawerSetting.ts), so one test's drawer would open the
    // next one's.
    localStorage.clear()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps the rows from animating on their own while the drawer slides', () => {
    usePlaybackStore().queue = [makeSong('a')]
    const moveClass = (sliding: boolean) => {
      const host = mount(
        {
          components: { QueueDrawer },
          data: () => ({ sliding }),
          template: '<v-app><queue-drawer model-value :sliding="sliding" /></v-app>',
        },
        { global: { plugins: [vuetify, i18n] } },
      )
      return host.findComponent(TransitionGroup).props('moveClass')
    }
    expect(moveClass(false)).toBeUndefined()
    expect(moveClass(true)).toBeDefined()
  })

  it('shows the empty state and no clear/save-as-playlist buttons with nothing queued', () => {
    const wrapper = mountDrawer()

    expect(wrapper.text()).toContain('Queue is empty')
    expect(wrapper.find('.mdi-notification-clear-all').exists()).toBe(false)
    expect(wrapper.find('.mdi-playlist-plus').exists()).toBe(false)
  })

  /** Sorting a shuffled queue would look shuffled while being sorted, and
   * the next toggle of shuffle undoes it anyway. */
  it('offers the BPM sort only with shuffle off', async () => {
    useTransitionsStore().mode = 'crossfade'
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a', { bpm: 120 }), makeSong('b', { bpm: 90 })], 0)
    const wrapper = mountDrawer()
    const sortButton = () => wrapper.find('.mdi-sort-numeric-ascending').element.closest('button')!

    expect(sortButton().hasAttribute('disabled')).toBe(false)
    playback.shuffle = true
    await flushPromises()
    expect(sortButton().hasAttribute('disabled')).toBe(true)
  })

  it('renders one row per queued song, in order, with the current one marked', () => {
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a', { title: 'Song A' }), makeSong('b', { title: 'Song B' })], 1)
    const wrapper = mountDrawer()

    const rows = wrapper.findAll('.queue-row')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('Song A')
    expect(rows[1]!.text()).toContain('Song B')
    expect(rows[0]!.classes()).not.toContain('queue-row--current')
    expect(rows[1]!.classes()).toContain('queue-row--current')
  })

  // The reveal itself is Vue's own TransitionGroup enter transition, which
  // jsdom can't meaningfully run (no layout, no real transitionend) — what
  // *is* assertable here is the part QueueDrawer actually owns: which rows
  // get a stagger, what that stagger is, and that it gets cleaned back off
  // again afterwards.
  it('staggers only genuinely new rows on a peek, leaving already-rendered ones untouched', async () => {
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    const wrapper = mountDrawer()
    // Rendered once already at mount, with no reveal — a fresh mount whose
    // queueRevealSeq is still 0 (no peek caused it) shows its rows plainly.
    expect(revealDelays(wrapper)).toEqual([undefined, undefined])

    // A real caller, not a bare peekQueueDrawer() — "Play Next" splices a
    // genuinely new song into the middle of the queue.
    playback.queueNext([makeSong('new')])
    await wrapper.vm.$nextTick()

    // Only the new row (now at index 1) carries a delay — 'a' and 'b' were
    // already visible and are left alone, so nothing of theirs can linger
    // to slow down some unrelated later transition on the same element.
    // REVEAL_BASE_DELAY_MS, since queueNext()'s own peek is what opened the
    // drawer in the store here (mountDrawer() only ever sets the prop) —
    // the already-open case is the next test's.
    expect(revealDelays(wrapper)).toEqual([undefined, '200ms', undefined])
  })

  it('keeps a peeked drawer open once a finger lands on it', async () => {
    // A touch scroll fires no mouse events, so on an iPad the peek used to
    // close under the finger scrolling it (#47).
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    const drawers = useDrawersStore()
    const wrapper = mountDrawer()

    playback.queueNext([makeSong('new')])
    await wrapper.find('.beacon-drawer').trigger('pointerenter', { pointerType: 'touch' })
    vi.advanceTimersByTime(10_000)

    expect(drawers.queueDrawerOpen).toBe(true)
  })

  it('starts the stagger from 0 for a live update while the drawer is already open', async () => {
    // Regression test (reported live 2026-08-25): "Play Next" into an
    // already-open drawer used to hide and re-reveal the *entire* queue at
    // once, fighting the TransitionGroup move animation already sliding
    // existing rows apart to make room — it read as the whole list
    // jittering rather than a clean insert. There's no drawer-opening
    // transition to wait out here either, unlike the very first peek, so
    // the new row's delay starts at 0 rather than REVEAL_BASE_DELAY_MS.
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    const drawers = useDrawersStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    const wrapper = mountDrawer()
    drawers.peekQueueDrawer(playback.queue) // opens it once, same as any real first peek
    await vi.advanceTimersByTimeAsync(1000)
    await wrapper.vm.$nextTick()

    playback.queueNext([makeSong('new'), makeSong('newer')])
    await wrapper.vm.$nextTick()

    // Two simultaneously-new rows stagger relative to each other by
    // ROW_STAGGER_MS, counted from within the batch itself rather than
    // from their absolute queue index.
    expect(revealDelays(wrapper)).toEqual([undefined, '0ms', '30ms', undefined])

    // ...and the whole thing is cleaned back off once the last row's
    // entrance has actually finished (30 + ROW_ENTER_TRANSITION_MS + 50).
    await vi.advanceTimersByTimeAsync(380)
    await wrapper.vm.$nextTick()
    expect(drawers.queueRevealSongs).toEqual([])
    expect(revealDelays(wrapper)).toEqual([undefined, undefined, undefined, undefined])
  })

  it("still computes every row's stagger delay on a first-ever peek, even though none of it plays", async () => {
    // revealDelayStyle()/revealDelayMap() don't special-case this at all —
    // they compute the same per-row transition-delay here as for any other
    // reveal, "everything in the queue is new" (see queueRevealSongs'
    // default of `this.queue`). What's different is that none of it is
    // actually visible: the TransitionGroup below has no `appear` (removed
    // 2026-08-26 — see its own comment for the Vue TransitionGroup bug that
    // forced this), so a first-ever peek's rows — nothing has rendered yet,
    // so every row genuinely is new to the user's view, same as any other
    // full reveal — get no enter transition to delay in the first place.
    // The inline style still lands on the DOM (asserted below), it just has
    // nothing to act on; still worth asserting so a future change to
    // revealDelayStyle() that broke this case wouldn't go unnoticed just
    // because it's currently inert here specifically.
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    const drawers = useDrawersStore()
    playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 0)
    drawers.peekQueueDrawer(playback.queue)

    const wrapper = mountDrawer()
    await wrapper.vm.$nextTick()

    expect(revealDelays(wrapper)).toEqual(['200ms', '230ms', '260ms'])
    expect(wrapper.find('.queue-scroll').exists()).toBe(true)
    expect(wrapper.vm.drawersStore.queueRevealSeq).toBeGreaterThan(0)
  })

  it('shows the clear-all button once there is more than one song, and clears the queue after its staggered fade-out', async () => {
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    const wrapper = mountDrawer()
    const clearSpy = vi.spyOn(playback, 'clearQueue')

    const clearBtn = wrapper.get('.mdi-notification-clear-all').element.closest('button')!
    await clearBtn.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    // Deliberately not called yet — the real state change waits out the
    // rows' own fade-out first (see onClearQueue()'s own comment).
    expect(clearSpy).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(2000)

    expect(clearSpy).toHaveBeenCalledOnce()
  })

  it('fades rows out bottom-to-top from the visible anchor, instead of all at once', async () => {
    vi.useFakeTimers()
    const playback = usePlaybackStore()
    playback.setQueue(
      [makeSong('a'), makeSong('b'), makeSong('c'), makeSong('d'), makeSong('e')],
      0,
    )
    const wrapper = mountDrawer()
    // jsdom never actually lays anything out (every getBoundingClientRect()
    // is all-zero, see this file's own TOP_HALF/BOTTOM_HALF comment for the
    // identical caveat elsewhere), so findVisibleAnchorIndex()'s own
    // measurement can't be exercised here — stub it directly instead,
    // simulating a view scrolled down to row 'd' (index 3).
    vi.spyOn(
      wrapper.vm as unknown as { findVisibleAnchorIndex(): number },
      'findVisibleAnchorIndex',
    ).mockReturnValue(3)

    const clearBtn = wrapper.get('.mdi-notification-clear-all').element.closest('button')!
    await clearBtn.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await vi.advanceTimersByTimeAsync(0)
    await wrapper.vm.$nextTick()

    // At/below the anchor ('d' index 3, 'e' index 4) fade together with no
    // delay at all — nothing to stagger for rows already past the bottom
    // of what's visible...
    let rows = wrapper.findAll('.queue-row')
    expect(rows[3]!.classes()).toContain('queue-row--clearing')
    expect(rows[4]!.classes()).toContain('queue-row--clearing')
    // ...but sweeping upward past the anchor only actually paces itself
    // once it reaches rows that are on screen ('c'/'b' above it) — this is
    // the actual bug report this test guards against: a single synchronous
    // class toggle across every row (differing only by CSS
    // transition-delay) turned out to just fade everything together
    // instead of staggering.
    expect(rows[2]!.classes()).not.toContain('queue-row--clearing')
    expect(rows[1]!.classes()).not.toContain('queue-row--clearing')

    await vi.advanceTimersByTimeAsync(30)
    await wrapper.vm.$nextTick()

    // 'c' (1 row above the anchor) picks up next, 'b' (2 rows above) still not yet.
    rows = wrapper.findAll('.queue-row')
    expect(rows[2]!.classes()).toContain('queue-row--clearing')
    expect(rows[1]!.classes()).not.toContain('queue-row--clearing')
  })

  it('says after the last song that the queue starts over, only under repeat-all', async () => {
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    const wrapper = mountDrawer()
    expect(wrapper.find('.queue-repeat-note').exists()).toBe(false)

    playback.repeatMode = 'all'
    await flushPromises()
    expect(wrapper.find('.queue-repeat-note').exists()).toBe(true)

    playback.repeatMode = 'one'
    await flushPromises()
    expect(wrapper.find('.queue-repeat-note').exists()).toBe(false)
  })

  it('plays a row on click', async () => {
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 0)
    const wrapper = mountDrawer()
    const playAtIndexSpy = vi.spyOn(playback, 'playAtIndex').mockResolvedValue()

    await wrapper.findAll('.queue-row')[2]!.trigger('click')

    expect(playAtIndexSpy).toHaveBeenCalledWith(2)
  })

  it('removes a song via its row button, but disables it for the currently playing row', async () => {
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    const wrapper = mountDrawer()
    const removeSpy = vi.spyOn(playback, 'removeFromQueue')

    const rows = wrapper.findAll('.queue-row')
    const currentRemoveBtn = rows[0]!.get('.mdi-close').element.closest('button')!
    expect(currentRemoveBtn.hasAttribute('disabled')).toBe(true)

    const otherRemoveBtn = rows[1]!.get('.mdi-close').element.closest('button')!
    expect(otherRemoveBtn.hasAttribute('disabled')).toBe(false)
    await otherRemoveBtn.dispatchEvent(new MouseEvent('click', { bubbles: true }))

    expect(removeSpy).toHaveBeenCalledWith(1)
  })

  describe('save queue as playlist', () => {
    it('opens the create-playlist dialog from the toolbar button', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      const wrapper = mountDrawer()
      const vm = wrapper.vm as unknown as { createPlaylistDialog: boolean }
      expect(vm.createPlaylistDialog).toBe(false)

      const saveBtn = wrapper.get('.mdi-playlist-plus').element.closest('button')!
      await saveBtn.dispatchEvent(new MouseEvent('click', { bubbles: true }))

      expect(vm.createPlaylistDialog).toBe(true)
    })

    it('creates a playlist from the queue in its current order, then closes the dialog', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 1)
      const wrapper = mountDrawer()
      const library = useLibraryStore()
      const createSpy = vi.spyOn(library, 'createPlaylist').mockResolvedValue()
      const vm = wrapper.vm as unknown as {
        createPlaylistDialog: boolean
        createPlaylistName: string
        confirmCreatePlaylist(): Promise<void>
      }
      vm.createPlaylistDialog = true
      vm.createPlaylistName = 'My mix'

      await vm.confirmCreatePlaylist()

      // Whole queue, current order — already-played songs included, same
      // list QueueDrawer.vue itself renders, not just what's left to play.
      expect(createSpy).toHaveBeenCalledWith('My mix', ['a', 'b', 'c'])
      expect(vm.createPlaylistDialog).toBe(false)
    })

    it('does nothing when confirmed with a blank name', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      const wrapper = mountDrawer()
      const library = useLibraryStore()
      const createSpy = vi.spyOn(library, 'createPlaylist').mockResolvedValue()
      const vm = wrapper.vm as unknown as {
        createPlaylistName: string
        confirmCreatePlaylist(): Promise<void>
      }
      vm.createPlaylistName = '   '

      await vm.confirmCreatePlaylist()

      expect(createSpy).not.toHaveBeenCalled()
    })
  })

  describe('drag to reorder', () => {
    it('dropping on the top half of a row inserts before it', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c'), makeSong('d')], 0)
      const wrapper = mountDrawer()
      const reorderSpy = vi.spyOn(playback, 'reorderQueue')
      const rows = wrapper.findAll('.queue-row')

      // Drag row 3 ('d') and drop it on the top half of row 1 ('b') — should
      // land *before* 'b', i.e. reorderQueue(3, 1) with no index shift since
      // the target is already before the dragged item.
      await rows[3]!.trigger('dragstart')
      await rows[1]!.trigger('dragover', TOP_HALF)
      await rows[1]!.trigger('drop', TOP_HALF)

      expect(reorderSpy).toHaveBeenCalledWith(3, 1)
    })

    it('dropping on the bottom half of a row inserts after it, shifted for the removal', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c'), makeSong('d')], 0)
      const wrapper = mountDrawer()
      const reorderSpy = vi.spyOn(playback, 'reorderQueue')
      const rows = wrapper.findAll('.queue-row')

      // Drag row 1 ('b') and drop it on the bottom half of row 3 ('d') —
      // the boundary is after 'd', but removing 'b' first shifts every
      // later index left by one, so the actual reorderQueue() target is 3,
      // not 4.
      await rows[1]!.trigger('dragstart')
      await rows[3]!.trigger('dragover', BOTTOM_HALF)
      await rows[3]!.trigger('drop', BOTTOM_HALF)

      expect(reorderSpy).toHaveBeenCalledWith(1, 3)
    })

    it('does not reorder when dropped back onto its own original slot', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 0)
      const wrapper = mountDrawer()
      const reorderSpy = vi.spyOn(playback, 'reorderQueue')
      const rows = wrapper.findAll('.queue-row')

      // Dropping row 1 on its own top half resolves to the same 1 it
      // started at — a no-op drag.
      await rows[1]!.trigger('dragstart')
      await rows[1]!.trigger('drop', TOP_HALF)

      expect(reorderSpy).not.toHaveBeenCalled()
    })

    it('shows a drag-over indicator on the row currently under the pointer, cleared on dragleave', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 0)
      const wrapper = mountDrawer()
      const rows = wrapper.findAll('.queue-row')

      await rows[0]!.trigger('dragstart')
      await rows[2]!.trigger('dragover', BOTTOM_HALF)
      expect(wrapper.findAll('.queue-row')[2]!.classes()).toContain('queue-row--drag-over-after')

      await rows[2]!.trigger('dragleave')
      expect(wrapper.findAll('.queue-row')[2]!.classes()).not.toContain(
        'queue-row--drag-over-after',
      )
    })
  })

  describe('dragging over a long queue', () => {
    it('re-renders only the rows whose indicator changes, not the whole list', async () => {
      // Every row used to re-render on every dragover - 400 rows each time
      // the pointer moved, which is what made dragging far down a long
      // queue stall the app.
      const playback = usePlaybackStore()
      playback.setQueue(
        Array.from({ length: 60 }, (_, i) => makeSong(String(i))),
        0,
      )
      let rowUpdates = 0
      let listUpdates = 0
      const host = mount(
        { components: { QueueDrawer }, template: '<v-app><queue-drawer model-value /></v-app>' },
        {
          global: {
            plugins: [vuetify, i18n],
            // The real one: what its renders cost is the point here.
            stubs: { 'transition-group': false },
            mixins: [
              {
                updated(this: { $options: { name?: string } }) {
                  if (this.$options.name === 'QueueRow') rowUpdates++
                  // The transition group measures every row on each of its
                  // renders, so the list must not re-render at all.
                  if (this.$options.name === 'TransitionGroup') listUpdates++
                },
              },
            ],
          },
        },
      )
      const rows = host.findComponent(QueueDrawer).findAll('.queue-row')
      await rows[50]!.trigger('dragstart')
      rowUpdates = 0
      listUpdates = 0

      for (let i = 49; i > 10; i--) {
        await rows[i]!.trigger('dragover', BOTTOM_HALF)
        await rows[i]!.trigger('dragover', TOP_HALF)
      }

      // Two rows per step at most: the one the indicator leaves and the
      // one it reaches.
      expect(rowUpdates).toBeLessThanOrEqual(39 * 2 * 2)
      expect(listUpdates).toBe(0)
      host.unmount()
    })
  })

  describe('row menu', () => {
    function menuItem(label: string): HTMLElement {
      const item = [...document.querySelectorAll<HTMLElement>('.v-list-item')].find(
        (el) => el.textContent?.trim() === label,
      )
      if (!item) throw new Error(`no menu item "${label}"`)
      return item
    }

    async function openMenuOn(wrapper: ReturnType<typeof mountDrawer>, index: number) {
      await wrapper
        .findAll('.queue-row')
        [index]!.trigger('contextmenu', { clientX: 10, clientY: 10 })
      await flushPromises()
    }

    beforeEach(() => {
      // Opening the menu loads the playlists for its submenu.
      vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
    })

    afterEach(() => {
      document.body.innerHTML = ''
    })

    it('starts Song Radio from the song it was opened on', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b', 'c'].map((id) => makeSong(id)),
        0,
      )
      const radio = vi.spyOn(playback, 'startSongRadio').mockResolvedValue()
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 2)
      menuItem(i18n.global.t('library.songRadio')).click()

      expect(radio).toHaveBeenCalledWith(playback.queue[2])
    })

    it('opens the info sheet for that song', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b'].map((id) => makeSong(id)),
        0,
      )
      const emit = vi.fn()
      const wrapper = mountDrawer({ $emitter: { emit, on: vi.fn(), off: vi.fn() } })

      await openMenuOn(wrapper, 1)
      menuItem(i18n.global.t('library.songInfo')).click()

      expect(emit).toHaveBeenCalledWith('showSongInfo', playback.queue[1])
    })

    it('adds that song to a playlist picked from the submenu', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b'].map((id) => makeSong(id)),
        0,
      )
      const library = useLibraryStore()
      library.playlists = [
        { id: 'pl1', name: 'Mine', songCount: 0, owner: '', public: false },
      ] as never
      vi.spyOn(library, 'playlistsAcceptingSongs', 'get').mockReturnValue(library.playlists)
      const add = vi.spyOn(library, 'addToPlaylist').mockResolvedValue()
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 1)
      menuItem(i18n.global.t('common.addToPlaylistMenu')).click()
      await flushPromises()
      menuItem('Mine').click()

      expect(add).toHaveBeenCalledWith('pl1', [playback.queue[1]!.id])
    })

    it('moves a song from far down to right after the current one', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b', 'c', 'd', 'e'].map((id) => makeSong(id)),
        1,
      )
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 4)
      menuItem(i18n.global.t('queue.moveNext')).click()

      expect(playback.queue.map((s) => s.id)).toEqual(['a', 'b', 'e', 'c', 'd'])
    })

    it('moves a song to the end', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b', 'c'].map((id) => makeSong(id)),
        0,
      )
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 1)
      menuItem(i18n.global.t('queue.moveToEnd')).click()

      expect(playback.queue.map((s) => s.id)).toEqual(['a', 'c', 'b'])
    })

    it('behind a locked next song, says where the song will really land', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b', 'c', 'd'].map((id) => makeSong(id)),
        0,
      )
      playback.mixNextLocked = true
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 3)
      menuItem(i18n.global.t('queue.moveAfterNext')).click()

      expect(playback.queue.map((s) => s.id)).toEqual(['a', 'b', 'd', 'c'])
    })

    it('offers nothing that would move or remove the locked song', async () => {
      const playback = usePlaybackStore()
      playback.setQueue(
        ['a', 'b', 'c'].map((id) => makeSong(id)),
        0,
      )
      playback.mixNextLocked = true
      const wrapper = mountDrawer()

      await openMenuOn(wrapper, 1)

      for (const key of ['queue.moveAfterNext', 'queue.moveToEnd', 'queue.remove']) {
        expect(menuItem(i18n.global.t(key)).classList).toContain('v-list-item--disabled')
      }
      expect(menuItem(i18n.global.t('library.play')).classList).not.toContain(
        'v-list-item--disabled',
      )
    })
  })

  it('switches to virtual scrolling past the queue-length threshold', () => {
    const playback = usePlaybackStore()
    const bigQueue = Array.from({ length: 501 }, (_, i) => makeSong(`s${i}`))
    playback.setQueue(bigQueue, 0)
    const wrapper = mountDrawer()

    expect(wrapper.findComponent({ name: 'VVirtualScroll' }).exists()).toBe(true)
    expect(wrapper.find('.queue-scroll').exists()).toBe(false)
  })
})
