import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { FailedTask, FinishedTask, Task } from '@/services/connect/tasks'
import { useTasksStore } from '@/stores/tasks'
import TaskButton from '../TaskButton.vue'
import TaskList from '../TaskList.vue'

const t = i18n.global.t
const emit = vi.fn()
const global = {
  plugins: [createVuetify({ components, directives }), i18n],
  stubs: { RouterLink: RouterLinkStub },
  mocks: { $emitter: { emit } },
}

const NOW = Date.parse('2026-12-27T14:00:00Z')
const task = (over: Partial<Task>): Task => ({
  id: 'sorting:1',
  kind: 'sorting',
  phase: 'writing',
  name: 'Some Artist',
  done: 157,
  total: 374,
  unit: 'songs',
  state: 'running',
  waitingFor: '',
  can: ['stop'],
  since: '2026-12-27T13:00:00Z',
  ...over,
})
const failure = (over: Partial<FailedTask>): FailedTask => ({
  id: 'f',
  kind: 'change',
  phase: 'tags',
  name: '',
  failed: 0,
  total: 0,
  unit: 'songs',
  error: '',
  at: '2026-12-27T13:00:00Z',
  ...over,
})

const through = (over: Partial<FinishedTask>): FinishedTask => ({
  id: 'done',
  kind: 'sorting',
  phase: 'looking',
  name: 'Some Artist',
  total: 374,
  unit: 'songs',
  at: '2026-12-27T06:00:00Z',
  ...over,
})

function shown(tasks: Task[], failures: FailedTask[] = [], waiting = 0, inTheWay = '') {
  useTasksStore().$patch({ tasks, failures, waiting, inTheWay, now: NOW })
  return mount(TaskList, { global })
}

beforeEach(() => {
  setActivePinia(createPinia())
  emit.mockReset()
})

describe('a job', () => {
  it('leads to the page of its tool, and has the list closed', async () => {
    const wrapper = shown([task({})])
    const link = wrapper.getComponent(RouterLinkStub)
    expect(link.props('to')).toEqual({ name: 'sort-artist' })
    await link.trigger('click')
    expect(wrapper.emitted('leave')).toBeTruthy()
  })

  it('has a bar only when it is known how much there is', () => {
    expect(
      shown([task({})])
        .findComponent({ name: 'VProgressLinear' })
        .exists(),
    ).toBe(true)
    const scan = shown([task({ kind: 'scan', phase: '', name: '', total: 0, done: 1200, can: [] })])
    expect(scan.find('li .v-progress-linear').exists()).toBe(false)
    expect(scan.text()).toContain(t('tasks.songs.done', { n: '1,200' }, 1200))
  })

  it('says what it waits for', () => {
    const says = (waitingFor: Task['waitingFor']) =>
      shown([task({ state: 'waiting', waitingFor })]).text()
    expect(says('scan')).toContain(t('turns.for.scan'))
    expect(says('answer')).toContain(t('tasks.for.answer'))
    expect(says('download')).toContain(t('tasks.for.download'))
    const unknown = says('polish' as Task['waitingFor'])
    expect(unknown).toContain(t('tasks.for.other'))
    expect(unknown).not.toContain('.for.')
  })

  it('says how many clicks wait, on the one in their way only', () => {
    const wrapper = shown(
      [task({ id: 'a', kind: 'sound', phase: '' }), task({ id: 'b', kind: 'measure', phase: '' })],
      [],
      2,
      'b',
    )
    const held = t('tasks.held', { n: '2' }, 2)
    const rows = wrapper.findAll('li').map((row) => row.text().includes(held))
    expect(rows).toEqual([false, true])
  })

  it('of a newer library is listed without a name of its own', () => {
    const wrapper = shown([task({ kind: 'polishing' as Task['kind'], phase: 'fast' })])
    expect(wrapper.text()).toContain(t('tasks.kind.other'))
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('says so when stopping it was refused', async () => {
    const wrapper = shown([task({})])
    vi.spyOn(useTasksStore(), 'act').mockRejectedValue(new Error('gone'))
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })
})

describe('a failure', () => {
  const says = (over: Partial<FailedTask>) => shown([], [failure(over)]).text()

  it('says how many, also where the whole is not known', () => {
    expect(says({ failed: 3, total: 374 })).toContain(
      t('tasks.songs.failed', { failed: '3', n: '374' }, 374),
    )
    expect(says({ failed: 3, total: 12, unit: 'files' })).toContain(
      t('tasks.files.failed', { failed: '3', n: '12' }, 12),
    )
    expect(says({ kind: 'measure', phase: '', failed: 3 })).toContain(
      t('tasks.songs.failedSome', { n: '3' }, 3),
    )
  })

  it('says why in words, each kind with its own', () => {
    expect(says({ error: 'read_only' })).toContain(t('tagging.refused.read_only'))
    expect(says({ kind: 'sound', phase: '', error: 'no_fingerprints' })).toContain(
      t('tools.sound.failure.no_fingerprints'),
    )
    expect(says({ kind: 'bulk', phase: 'searching', error: 'acoustid_key' })).toContain(
      t('tagging.refused.acoustid_key_needed'),
    )
    expect(says({ kind: 'sorting', phase: 'looking', error: 'no_answer' })).toContain(
      t('tasks.noAnswer'),
    )
    expect(says({ kind: 'duplicates', phase: 'read', error: 'disk went away' })).toContain(
      'disk went away',
    )
    expect(says({ error: 'failed' })).toContain(t('tasks.failed'))
    expect(says({ error: 'failed' })).not.toContain(t('tagging.failed', { error: 'failed' }))
  })
})

describe('the icon', () => {
  it('is there only while there is something, or the list is open', async () => {
    const store = useTasksStore()
    vi.spyOn(store, 'start').mockImplementation(() => {})
    const wrapper = mount(TaskButton, { global })
    expect(wrapper.find('button').exists()).toBe(false)
    store.$patch({ tasks: [task({})], now: NOW })
    await flushPromises()
    expect(wrapper.find('button').exists()).toBe(true)
    store.setOpen(true)
    store.$patch({ tasks: [] })
    await flushPromises()
    expect(wrapper.find('button').exists()).toBe(true)
    store.setOpen(false)
    await flushPromises()
    expect(wrapper.find('button').exists()).toBe(false)
  })
})

describe('a job that ended', () => {
  function ended() {
    const store = useTasksStore()
    store.$patch({ failures: [failure({ id: 'f' })], finished: [through({})], now: NOW })
    return { store, wrapper: mount(TaskList, { global }) }
  }

  it('says what it was about and when', () => {
    const text = ended().wrapper.text()
    expect(text).toContain('Some Artist · 374')
    expect(text).toContain(t('tasks.finished', { ago: '8 hours ago' }))
  })

  it('goes when it is ticked off, and when its page is opened', async () => {
    const { store, wrapper } = ended()
    await wrapper.get(`[title="${t('tasks.tickOff')}"]`).trigger('click')
    expect(store.seen).toEqual(['f'])
    await wrapper.getComponent(RouterLinkStub).trigger('click')
    expect(store.seen).toEqual(['f', 'done'])
    expect(store.empty).toBe(true)
  })

  it('can be ticked off with all others', async () => {
    const { store, wrapper } = ended()
    const all = wrapper.findAll('button').find((one) => one.text() === t('tasks.tickOffAll'))
    await all!.trigger('click')
    expect(store.empty).toBe(true)
  })
})

describe('the notice', () => {
  const push = vi.fn()

  async function hears(news: (FailedTask | FinishedTask)[], route = { name: 'home', params: {} }) {
    const store = useTasksStore()
    vi.spyOn(store, 'start').mockImplementation(() => {})
    const mocks = { $emitter: { emit }, $route: route, $router: { push } }
    const wrapper = mount(TaskButton, { global: { ...global, mocks } })
    const finished = news.filter((end) => !('failed' in end))
    store.$patch({ news, finished, now: NOW })
    await flushPromises()
    wrapper.unmount()
    return store
  }

  it('tells of what got through, and leads there', async () => {
    const store = await hears([through({})])
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'success' }))
    emit.mock.calls[0]![1].action.onClick()
    expect(push).toHaveBeenCalledWith({ name: 'sort-artist' })
    expect(store.empty).toBe(true)
  })

  it('tells of what failed', async () => {
    await hears([failure({ kind: 'sound', phase: '', error: 'failed' })])
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('leaves out what another notice tells of', async () => {
    await hears([
      through({ phase: 'writing' }),
      failure({}),
      through({ kind: 'import', phase: '' }),
    ])
    expect(emit).not.toHaveBeenCalled()
  })

  it('is not needed on the page of the job, which sees to it', async () => {
    const measured = through({ kind: 'measure', phase: '' })
    const at = (tool: string) => ({ name: 'tools', params: { tool } })
    expect((await hears([measured], at('measure'))).empty).toBe(true)
    expect(emit).not.toHaveBeenCalled()
    setActivePinia(createPinia())
    expect((await hears([measured], at('duplicates'))).empty).toBe(false)
    expect(emit).toHaveBeenCalledOnce()
  })
})
