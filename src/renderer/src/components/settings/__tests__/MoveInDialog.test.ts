// Moving into the own library from a linked server: checked first, then
// the account chooses from what is new there, and what goes wrong is said in
// words. connect does the work in the background; the
// dialog asks after it.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import MoveInDialog from '../MoveInDialog.vue'
import MoveInList from '../MoveInList.vue'
import { ConnectApiError } from '@/services/connect/http'
import type { LinkedServer } from '@/services/connect/linkedServers'
import {
  moveInState,
  startMoveIn,
  startMoveInCheck,
  type MoveInChoice,
  type MoveInJob,
  type MoveInReport,
} from '@/services/connect/ownLibrary'

const library = vi.hoisted(() => ({
  refreshLibrary: vi.fn(async () => {}),
  fetchPlaylists: vi.fn(async () => {}),
  fetchStarred: vi.fn(async () => {}),
  fetchRadioStations: vi.fn(async () => {}),
}))
vi.mock('@/stores/library', () => ({ useLibraryStore: () => library }))
const linkedServers = vi.hoisted(() => ({ load: vi.fn(async () => {}) }))
vi.mock('@/stores/linkedServers', () => ({ useLinkedServersStore: () => linkedServers }))

const syncWithAccount = vi.hoisted(() => vi.fn(async () => {}))
vi.mock('@/services/accountScopedStores', () => ({ syncWithAccount }))

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  startMoveInCheck: vi.fn(),
  startMoveIn: vi.fn(),
  moveInState: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const OLD: LinkedServer = {
  key: 'old',
  name: 'Old Navidrome',
  server_type: 'subsonic',
  url: 'https://old.example',
  username: 'thomas',
  is_admin: true,
  software: 'navidrome',
  has_access: false,
  moved_in: 0,
  state: 'ok',
}
const count = (sent: number, matched: number) => ({ sent, matched })
const REPORT: MoveInReport = {
  songs: count(10, 8),
  albums: count(0, 0),
  artists: count(0, 0),
  again: false,
  playsFromNow: false,
  favourites: 3,
  ratings: 0,
  plays: 13,
  playedSongs: 4,
  playlists: [
    { ref: 'p1', name: 'Summer', songs: 5, smart: false, asSongs: false },
    { ref: 'p2', name: 'Odd', songs: 2, smart: true, asSongs: true },
  ],
  bookmarks: 0,
  queue: 0,
  queueKept: false,
  radioStations: 0,
  missing: [{ kind: 'song', title: 'Gone', artist: 'Nobody' }],
  missingMore: 0,
  beacon: {
    history: true,
    confirmed: true,
    plays: 0,
    lyrics: 0,
    settings: 0,
    presets: 0,
    castRules: false,
  },
  doneAt: 0,
}
const NOTHING: Partial<MoveInReport> = { favourites: 0, plays: 0, playedSongs: 0, playlists: [] }
const job = (state: MoveInJob['state'], extra: Partial<MoveInJob> = {}): MoveInJob => ({
  state,
  server: 'old',
  report: null,
  failure: '',
  ...extra,
})

type Vm = {
  job: MoveInJob
  password: string
  error: string
  running: boolean
  choice: MoveInChoice
  canConfirm: boolean
  summary: string
  notes: { type: string; text: string }[]
  missingShown: unknown[]
  hiddenMissing: number
  showAllMissing: boolean
  check(): Promise<void>
  confirm(): Promise<void>
  close(open: boolean): void
}

function mountIt(server: LinkedServer = OLD) {
  const wrapper = mount(MoveInDialog, {
    props: { modelValue: true, server },
    global: { plugins: [vuetify, i18n] },
  })
  return { wrapper, vm: wrapper.vm as unknown as Vm }
}

async function tick() {
  await vi.advanceTimersByTimeAsync(1000)
  await flushPromises()
}

describe('MoveInDialog', () => {
  beforeEach(() => {
    Object.values(library).forEach((f) => f.mockClear())
    linkedServers.load.mockClear()
    syncWithAccount.mockClear()
    vi.useFakeTimers()
    vi.mocked(moveInState)
      .mockReset()
      .mockResolvedValue(job('idle', { server: '' }))
    vi.mocked(startMoveInCheck).mockReset()
    vi.mocked(startMoveIn).mockReset()
  })
  afterEach(() => vi.useRealTimers())

  it('checks first, and moves in what is chosen only on confirmation', async () => {
    const { wrapper, vm } = mountIt()
    await flushPromises()
    vi.mocked(startMoveInCheck).mockResolvedValue(job('reading'))
    vi.mocked(moveInState)
      .mockResolvedValueOnce(job('matching'))
      .mockResolvedValueOnce(job('checked', { report: REPORT }))

    vm.password = 'pw'
    await vm.check()
    expect(startMoveInCheck).toHaveBeenCalledWith('old', 'pw')
    expect(vm.running).toBe(true)
    await tick()
    expect(vm.job.state).toBe('matching')
    await tick()
    expect(vm.job.state).toBe('checked')
    expect(startMoveIn).not.toHaveBeenCalled()
    // A check changes nothing, so nothing is fetched again.
    expect(library.refreshLibrary).not.toHaveBeenCalled()
    // Everything ticked, every playlist by name, until something is unticked.
    expect(vm.choice).toMatchObject({ favourites: true, plays: true, playlists: ['p1', 'p2'] })
    const list = wrapper.findComponent(MoveInList)
    list.vm.$emit('update:choice', { ...vm.choice, ratings: false, playlists: ['p2'] })

    vi.mocked(startMoveIn).mockResolvedValue(job('moving'))
    vi.mocked(moveInState).mockResolvedValue(job('done', { report: { ...REPORT, doneAt: 1 } }))
    await vm.confirm()
    expect(startMoveIn).toHaveBeenCalledWith('old', {
      favourites: true,
      ratings: false,
      plays: true,
      playlists: ['p2'],
      bookmarks: true,
      queue: true,
      radioStations: true,
      settings: true,
      castRules: true,
    })
    await tick()
    expect(vm.job.state).toBe('done')
    // The app's copy of the library is fetched again: Home's most played
    // read the plays from before until a manual rescan.
    expect(library.refreshLibrary).toHaveBeenCalledTimes(1)
    expect(library.fetchPlaylists).toHaveBeenCalledWith(true)
    expect(library.fetchStarred).toHaveBeenCalled()
    expect(library.fetchRadioStations).toHaveBeenCalled()
    // The server now marked as moved from, which the Stats page asks for.
    expect(linkedServers.load).toHaveBeenCalled()
    // And the settings that came along are taken up.
    expect(syncWithAccount).toHaveBeenCalled()
    // Done: nothing asked after any more.
    vi.mocked(moveInState).mockClear()
    await tick()
    expect(moveInState).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('has nothing to confirm without anything new or anything ticked', async () => {
    const { vm } = mountIt()
    const t = i18n.global.t
    vm.job = job('checked', { report: REPORT })
    expect(vm.canConfirm).toBe(true)
    expect(vm.summary).toBe(t('settings.moveIn.choose', { name: OLD.name }))
    // Every kind shown unticked; those not shown do not count.
    vm.choice = { ...vm.choice, favourites: false, plays: false, playlists: [] }
    expect(vm.canConfirm).toBe(false)

    vm.job = job('idle')
    vm.job = job('checked', { report: { ...REPORT, ...NOTHING, again: true } })
    expect(vm.canConfirm).toBe(false)
    expect(vm.summary).toBe(t('settings.moveIn.nothingNew', { name: OLD.name }))

    // Where the plays count from still has to be noted.
    vm.job = job('checked', {
      report: { ...REPORT, ...NOTHING, again: true, playsFromNow: true },
    })
    expect(vm.canConfirm).toBe(true)
  })

  it('says why plays, the queue or the history stay out', () => {
    const { vm } = mountIt()
    const note = (key: string) =>
      i18n.global.t(`settings.moveIn.${key}`, { name: OLD.name, url: OLD.url })
    const notes = (part: Partial<MoveInReport>) => {
      vm.job = job('checked', { report: { ...REPORT, ...part } })
      return vm.notes
    }
    const none = { ...REPORT.beacon!, history: false }

    expect(notes({})).toEqual([])
    // None under this address: the server may have been used at another.
    expect(notes({ beacon: none })).toEqual([{ type: 'info', text: note('historyNone') }])
    expect(notes({ beacon: none, again: true })).toEqual([])
    expect(notes({ beacon: null })).toEqual([{ type: 'warning', text: note('historyFailed') }])
    // Nothing was looked for: "none under this address" would be wrong.
    const unconfirmed = { ...none, confirmed: false }
    for (const again of [false, true]) {
      expect(notes({ beacon: unconfirmed, again })).toEqual([
        { type: 'info', text: note('historyUnconfirmed') },
      ])
    }
    expect(notes({ playsFromNow: true, queueKept: true })).toEqual([
      { type: 'info', text: note('playsFromNow') },
      { type: 'info', text: note('queueKept') },
    ])
  })

  it('shows a few of what was not found, the rest on asking', async () => {
    const { vm } = mountIt()
    const missing = Array.from({ length: 9 }, (_, i) => ({ kind: 'song' as const, title: `S${i}` }))
    vm.job = job('checked', { report: { ...REPORT, missing } })
    expect(vm.missingShown).toHaveLength(6)
    expect(vm.hiddenMissing).toBe(3)
    vm.showAllMissing = true
    expect(vm.missingShown).toHaveLength(9)
    expect(vm.hiddenMissing).toBe(0)
  })

  it('cannot be closed while it runs', async () => {
    const { wrapper, vm } = mountIt()
    await flushPromises()
    vi.mocked(startMoveInCheck).mockResolvedValue(job('reading'))
    vi.mocked(moveInState).mockResolvedValue(job('reading'))
    await vm.check()
    vm.close(false)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    vm.job = job('checked', { report: REPORT })
    vm.close(false)
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
    wrapper.unmount()
  })

  it('says what went wrong, in words', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { vm } = mountIt()
    await flushPromises()
    vi.mocked(startMoveInCheck).mockResolvedValue(job('reading'))
    vi.mocked(moveInState).mockResolvedValue(
      job('failed', { failure: 'navidrome_password_rejected' }),
    )
    await vm.check()
    await tick()
    expect(vm.error).toBe(i18n.global.t('settings.moveIn.errors.passwordRejected'))

    vi.mocked(startMoveInCheck).mockRejectedValue(
      new ConnectApiError('x', { detail: 'move_in_running' }),
    )
    await vm.check()
    expect(vm.error).toBe(i18n.global.t('settings.moveIn.errors.running'))

    vi.mocked(startMoveInCheck).mockRejectedValue(new Error('down'))
    await vm.check()
    expect(vm.error).toBe(i18n.global.t('settings.moveIn.errors.failed'))
  })

  it('picks up a job of this server that is still running, not another', async () => {
    vi.mocked(moveInState).mockResolvedValue(job('moving'))
    const { vm, wrapper } = mountIt()
    await flushPromises()
    expect(vm.job.state).toBe('moving')
    wrapper.unmount()

    vi.mocked(moveInState).mockResolvedValue(job('moving', { server: 'other' }))
    const second = mountIt()
    await flushPromises()
    expect(second.vm.job.state).toBe('idle')
    second.wrapper.unmount()
  })

  it('fetches the library when a move finished while it was closed', async () => {
    vi.mocked(moveInState).mockResolvedValue(job('checked', { report: REPORT }))
    const checked = mountIt()
    await flushPromises()
    expect(library.refreshLibrary).not.toHaveBeenCalled()
    checked.wrapper.unmount()

    vi.mocked(moveInState).mockResolvedValue(job('done', { report: REPORT }))
    const { wrapper } = mountIt()
    await flushPromises()
    expect(library.refreshLibrary).toHaveBeenCalledTimes(1)
    expect(linkedServers.load).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('asks for a password only for a Navidrome', async () => {
    mountIt()
    await flushPromises()
    expect(document.querySelector('input[type="password"]')).not.toBeNull()
    document.body.innerHTML = ''
    mountIt({ ...OLD, server_type: 'jellyfin', software: null })
    await flushPromises()
    expect(document.querySelector('input[type="password"]')).toBeNull()
  })
})

describe('MoveInDialog, starting', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(moveInState)
      .mockReset()
      .mockResolvedValue(job('idle', { server: '' }))
    vi.mocked(startMoveInCheck).mockReset()
    vi.mocked(startMoveIn).mockReset()
  })
  afterEach(() => vi.useRealTimers())

  it('starts once however often it is clicked', async () => {
    const { vm, wrapper } = mountIt()
    await flushPromises()
    vi.mocked(startMoveInCheck).mockResolvedValue(job('reading'))
    await Promise.all([vm.check(), vm.check()])
    expect(startMoveInCheck).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('follows a job of this server already running instead of failing', async () => {
    const { vm, wrapper } = mountIt()
    await flushPromises()
    vi.mocked(startMoveInCheck).mockRejectedValue(
      new ConnectApiError('x', { detail: 'move_in_running' }),
    )
    vi.mocked(moveInState).mockResolvedValue(job('matching'))
    await vm.check()
    expect(vm.job.state).toBe('matching')
    expect(vm.error).toBe('')
    wrapper.unmount()
  })

  it('asks for a new check when the old one is gone', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { vm } = mountIt()
    vm.job = job('checked', { report: REPORT })
    vi.mocked(startMoveIn).mockRejectedValue(
      new ConnectApiError('x', { detail: 'move_in_check_again' }),
    )
    await vm.confirm()
    expect(vm.job.state).toBe('failed')
    expect(vm.error).toBe(i18n.global.t('settings.moveIn.errors.checkAgain'))
  })
})
