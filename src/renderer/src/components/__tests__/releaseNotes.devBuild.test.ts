import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import ReleaseNotes from '../releaseNotes.vue'

// A development build: its version is a pre-release, and the changelog it
// was built with carries what it has beyond the last release.
vi.mock('../../../../../package.json', () => ({ default: { version: '1.15.0-dev.2' } }))
vi.mock('../../../../../CHANGELOG.md?raw', () => ({
  default: `## [Unreleased]

### Added

- Already in this build

## [1.14.0] - 2026-11-29

- Released
`,
}))

vi.mock('@/services/connect/accountSettings', () => ({
  fetchAccountSettings: vi.fn(),
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

type NotesVm = {
  selectedVersion: string
  readonly versionOptions: { title: string; value: string }[]
  openDialog(version?: string): Promise<void>
}

describe('release notes in a development build', () => {
  const vuetify = createVuetify({ components, directives })

  afterEach(() => {
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  async function open(liveChangelog: string, version?: string) {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(liveChangelog)))
    const wrapper = mount(ReleaseNotes, {
      global: { plugins: [vuetify, i18n, createPinia()] },
      attachTo: document.body,
    })
    const vm = wrapper.vm as unknown as NotesVm
    await vm.openDialog(version)
    await flushPromises()
    return { wrapper, vm }
  }

  it('opens on what this build has', async () => {
    const { wrapper, vm } = await open('## [Unreleased]\n\n- Already in this build\n')

    expect(vm.selectedVersion).toBe('this-build')
    expect(document.body.textContent).toContain('Already in this build')
    wrapper.unmount()
  })

  it('offers as coming up only what this build does not have yet', async () => {
    const { wrapper, vm } = await open(
      '## [Unreleased]\n\n### Added\n\n- Already in this build\n- Added after this build\n',
    )

    expect(vm.versionOptions.map((option) => option.value).slice(0, 2)).toEqual([
      'upcoming',
      'this-build',
    ])
    vm.selectedVersion = 'upcoming'
    await flushPromises()
    expect(document.body.textContent).toContain('Added after this build')
    expect(document.body.textContent).not.toContain('Already in this build')
    wrapper.unmount()
  })

  it('opens on what is coming for a newer development build', async () => {
    const { wrapper, vm } = await open(
      '## [Unreleased]\n\n- Already in this build\n- Added after this build\n',
      '1.15.0-dev.3',
    )

    expect(vm.selectedVersion).toBe('upcoming')
    wrapper.unmount()
  })
})
