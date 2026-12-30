import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { getOwnLibrarySettings, listLibraries } from '@/services/connect/ownLibrary'
import {
  getAcoustId,
  getTagChangeFiles,
  listTagChanges,
  type TagFile,
} from '@/services/connect/tagging'
import { tagReport } from '../tagReport'

vi.mock('@/services/connect/ownLibrary', () => ({
  getOwnLibrarySettings: vi.fn(),
  listLibraries: vi.fn(),
}))
vi.mock('@/services/connect/tagging', () => ({
  getAcoustId: vi.fn(),
  listTagChanges: vi.fn(),
  getTagChangeFiles: vi.fn(),
}))

const file = {
  id: 'a',
  path: 'Now/a.flac',
  library: 'Private name',
  libraryId: 1,
  revision: 'rev',
  duration: 200,
  fields: { title: ['One'] },
} as unknown as TagFile

const about = { about: 'song' as const, history: { song: 'a' }, files: [file] }
const read = async (parts: object = {}) => JSON.parse(await tagReport({ ...about, ...parts }))
const changes = (...ids: string[]) =>
  vi.mocked(listTagChanges).mockResolvedValue({
    changes: ids.map((id) => ({ id, total: 3 })),
  } as never)

beforeEach(() => {
  setActivePinia(createPinia())
  changes()
  vi.mocked(getAcoustId)
    .mockReset()
    .mockResolvedValue({ state: 'pending', url: 'https://acoustid.org/secret' } as never)
  vi.mocked(listLibraries)
    .mockReset()
    .mockResolvedValue([
      { id: 1, name: 'Private name', pattern: '{albumartist}/{album}' },
      { id: 2, name: 'Other', pattern: '{title}' },
    ] as never)
  vi.mocked(getTagChangeFiles).mockReset().mockResolvedValue([])
  vi.mocked(getOwnLibrarySettings)
    .mockReset()
    .mockResolvedValue({ externalInfo: true, tagPreferences: { countries: ['DE'] } } as never)
})

describe('tagReport', () => {
  it('names no account and no library, however deep they are', async () => {
    const there = { files: [{ path: 'B/b.mp3', library: 'Private name', losing: ['Alice'] }] }
    const text = await tagReport({
      ...about,
      found: { songs: [], elsewhere: there },
      choice: { kind: 'there', there },
    })
    expect(text).not.toMatch(/Alice|Private name/)
    expect(text).toContain('B/b.mp3')
  })

  it('says what the page knows and what editions are preferred', async () => {
    const report = await read({ found: { clear: true } })
    expect(report).toMatchObject({
      files: [{ path: 'Now/a.flac', duration: 200, fields: { title: ['One'] } }],
      found: { clear: true },
      settings: {
        tagPreferences: { countries: ['DE'] },
        pathPatterns: ['{albumartist}/{album}'],
        acoustid: 'pending',
      },
    })
    expect(JSON.stringify(report)).not.toContain('secret')
    expect(report.notRead).toBeUndefined()
  })

  it('follows a song through its renamings and leaves other songs of a save out', async () => {
    changes('renamed', 'saved')
    vi.mocked(getTagChangeFiles).mockImplementation(async (id) =>
      id === 'renamed'
        ? ([
            { path: 'Old/a.flac', toPath: 'Now/a.flac' },
            { path: 'Old/other.flac', toPath: 'Now/other.flac' },
          ] as never)
        : ([{ path: 'Old/a.flac' }, { path: 'Old/other.flac' }] as never),
    )
    const { history } = await read()
    expect(history.map(({ files }: { files: object[] }) => files)).toEqual([
      [{ path: 'Old/a.flac', toPath: 'Now/a.flac' }],
      [{ path: 'Old/a.flac' }],
    ])
  })

  it('is made without what cannot be read, and says so', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(listTagChanges).mockRejectedValue(new Error('gone'))
    vi.mocked(getOwnLibrarySettings).mockRejectedValue(new Error('gone'))
    const report = await read()
    expect(report.notRead.sort()).toEqual(['history', 'settings'])
    expect(report.files).toHaveLength(1)
  })
})
