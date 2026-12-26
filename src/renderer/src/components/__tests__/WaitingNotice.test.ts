import { beforeEach, expect, it, vi } from 'vitest'
import { mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'
import type { Waiting } from '@/services/connect/patiently'
import { useTurnsStore } from '@/stores/turns'
import WaitingNotice from '../WaitingNotice.vue'

const t = i18n.global.t

function shown(...waits: Partial<Waiting>[]) {
  useTurnsStore().actions = waits.map((waiting, key) => ({
    key,
    name: `Album ${key}`,
    waiting: { for: 'scan', done: 0, total: 0, ahead: 0, ...waiting },
    stopping: false,
  }))
  return mount(WaitingNotice, {
    global: { plugins: [i18n], stubs: { RouterLink: RouterLinkStub, VIcon: true } },
  })
}

beforeEach(() => setActivePinia(createPinia()))

it('says what each action waits for, how far that is and who goes first', () => {
  const text = shown({}, { for: 'duplicates', done: 1200, total: 35000, ahead: 2 }).text()
  for (const part of [
    'Album 0',
    t('turns.for.scan'),
    t('turns.for.duplicates'),
    t('turns.progress', { done: '1,200', total: '35,000' }),
    t('turns.ahead', { n: 2 }, 2),
  ])
    expect(text).toContain(part)
})

it('calls off the one whose button is pressed', async () => {
  const wrapper = shown({}, {})
  const stop = vi.spyOn(useTurnsStore(), 'stop')
  await wrapper.findAll('button')[1]!.trigger('click')
  expect(stop).toHaveBeenCalledExactlyOnceWith(1)
})

it('leads to the tool of what can take long, where it can be stopped', () => {
  const wrapper = shown({}, { for: 'duplicates' })
  expect(wrapper.findAllComponents(RouterLinkStub).map((link) => link.props('to'))).toEqual([
    { name: 'tools', params: { tool: 'duplicates' } },
  ])
})
