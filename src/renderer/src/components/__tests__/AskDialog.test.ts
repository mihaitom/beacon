// What a question answers, however it is closed, and the switch in one.
import { afterEach, beforeEach, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import AskDialog, { type Question } from '../AskDialog.vue'

const vuetify = createVuetify({ components, directives })
const show = () => mount(AskDialog, { attachTo: document.body, global: { plugins: [vuetify] } })

let wrapper: ReturnType<typeof show>
beforeEach(() => {
  wrapper = show()
})
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

const question = (title: string): Question => ({ title, lines: [], confirm: 'Go', cancel: 'Stop' })
const choice = { label: 'All', ask: (on: boolean) => question(on ? 'Five?' : 'Three?') }

async function click(label: string): Promise<void> {
  await flushPromises()
  const found = [...document.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === label,
  )
  found!.click()
  await flushPromises()
}
const box = () => document.querySelector<HTMLInputElement>('input[type="checkbox"]')

it('answers how the switch stood, and asks accordingly', async () => {
  const answer = wrapper.vm.choose(choice)
  await flushPromises()
  expect(document.body.textContent).toContain('Five?')
  box()!.click()
  await flushPromises()
  expect(document.body.textContent).toContain('Three?')
  await click('Go')
  expect(await answer).toBe(false)
  // The next one starts anew.
  const next = wrapper.vm.choose(choice)
  await click('Go')
  expect(await next).toBe(true)
})

it('tells called off from switched off', async () => {
  const answer = wrapper.vm.choose(choice)
  await click('Stop')
  expect(await answer).toBeNull()
})

it('calls the open question off for another one, which has no switch left', async () => {
  const first = wrapper.vm.choose(choice)
  const second = wrapper.vm.ask(question('Sure?'))
  expect(await first).toBeNull()
  await flushPromises()
  expect(box()).toBeNull()
  await click('Go')
  expect(await second).toBe(true)
})

it('answers when it goes away', async () => {
  const answer = wrapper.vm.ask(question('Sure?'))
  wrapper.unmount()
  expect(await answer).toBe(false)
  wrapper = show()
})
