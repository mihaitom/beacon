// The editions a MusicBrainz match lists first: put together, ordered, and
// kept in the library.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import {
  changeOwnLibrarySettings,
  getOwnLibrarySettings,
  type TagPreferences,
} from '@/services/connect/ownLibrary'
import { countryChoices } from '@/services/library/releaseCountries'
import PreferenceList from '../PreferenceList.vue'
import TagPreferencesSetting from '../TagPreferencesSetting.vue'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getOwnLibrarySettings: vi.fn(),
  changeOwnLibrarySettings: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const KEPT: TagPreferences = { types: ['Album'], avoidTypes: ['Live'], countries: ['DE', 'XE'] }

let emit: ReturnType<typeof vi.fn>
let wrapper: VueWrapper

async function mountIt(): Promise<void> {
  emit = vi.fn()
  wrapper = mount(TagPreferencesSetting, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  await flushPromises()
}

const list = (key: 'countries' | 'types' | 'avoidTypes') =>
  wrapper
    .findAllComponents(PreferenceList)
    .find((one) => one.props('label') === t(`settings.tagPreferences.${key}`))!
const names = (key: 'countries' | 'types' | 'avoidTypes') =>
  list(key)
    .findAll('.preference-list__name')
    .map((one) => one.text())
const button = (action: 'up' | 'down' | 'remove', name: string) =>
  wrapper.find(`button[aria-label="${t(`settings.tagPreferences.${action}`, { name })}"]`)
const choicesOf = (key: 'countries' | 'types' | 'avoidTypes') =>
  (list(key).findComponent({ name: 'VAutocomplete' }).props('items') as { value: string }[]).map(
    ({ value }) => value,
  )
const saved = () =>
  vi.mocked(changeOwnLibrarySettings).mock.calls.map(([change]) => change.tagPreferences)

async function add(key: 'countries' | 'types' | 'avoidTypes', value: string): Promise<void> {
  list(key).findComponent({ name: 'VAutocomplete' }).vm.$emit('update:modelValue', value)
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  document.body.innerHTML = ''
  vi.mocked(getOwnLibrarySettings)
    .mockReset()
    .mockResolvedValue({ externalInfo: true, tagPreferences: KEPT })
  vi.mocked(changeOwnLibrarySettings).mockReset().mockResolvedValue({ externalInfo: true })
})

describe('TagPreferencesSetting', () => {
  it('adds a country at the end and saves all three lists', async () => {
    await mountIt()
    expect(names('countries')).toEqual(['Germany', t('tagging.regions.XE')])
    await add('countries', 'FR')
    expect(names('countries')).toEqual(['Germany', t('tagging.regions.XE'), 'France'])
    expect(saved()).toEqual([{ ...KEPT, countries: ['DE', 'XE', 'FR'] }])
    expect(choicesOf('countries')).not.toContain('FR')
  })

  it('offers a type for one of the two lists only', async () => {
    await mountIt()
    expect(choicesOf('types')).not.toContain('Live')
    expect(choicesOf('avoidTypes')).not.toContain('Album')
    await button('remove', 'Live').trigger('click')
    await flushPromises()
    expect(choicesOf('types')).toContain('Live')
    expect(saved()).toEqual([{ ...KEPT, avoidTypes: [] }])
  })

  it('moves an entry and keeps the focus on it', async () => {
    await mountIt()
    await button('up', t('tagging.regions.XE')).trigger('click')
    await flushPromises()
    expect(saved()).toEqual([{ ...KEPT, countries: ['XE', 'DE'] }])
    // Up is disabled at the top, so the way back has it.
    expect(document.activeElement).toBe(button('down', t('tagging.regions.XE')).element)
  })

  it('has the last of several quick changes saved last', async () => {
    let answer!: () => void
    vi.mocked(changeOwnLibrarySettings).mockReturnValueOnce(
      new Promise((resolve) => (answer = () => resolve({ externalInfo: true }))),
    )
    await mountIt()
    await add('countries', 'FR')
    await add('countries', 'IT')
    await add('countries', 'ES')
    expect(saved()).toHaveLength(1)
    answer()
    await flushPromises()
    expect(saved()).toHaveLength(2)
    expect(saved()[1]!.countries).toEqual(['DE', 'XE', 'FR', 'IT', 'ES'])
  })

  it('goes back to what is kept when saving fails, and says so', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await mountIt()
    await add('countries', 'FR')
    vi.mocked(changeOwnLibrarySettings).mockRejectedValueOnce(new Error('gone'))
    await add('countries', 'IT')
    expect(names('countries')).toEqual(['Germany', t('tagging.regions.XE'), 'France'])
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('is not there with a library that does not know it', async () => {
    vi.mocked(getOwnLibrarySettings).mockResolvedValue({ externalInfo: true })
    await mountIt()
    expect(wrapper.text()).toBe('')
  })
})

describe('countryChoices', () => {
  it('has Europe and the world first, and every country by name', () => {
    const choices = countryChoices('de', t)
    expect(choices.slice(0, 2).map(({ value }) => value)).toEqual(['XE', 'XW'])
    expect(choices.find(({ value }) => value === 'AT')!.title).toBe('Österreich')
    expect(new Set(choices.map(({ value }) => value)).size).toBe(choices.length)
    // A code without a name would be shown as it is.
    expect(choices.filter(({ value, title }) => value === title)).toEqual([])
  })
})
