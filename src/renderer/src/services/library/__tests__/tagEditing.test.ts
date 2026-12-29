// What editing tags changes in a file, and what it leaves alone.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { isMobileWebNow } from '@/composables/useIsMobileWeb'
import type { TagFields, TagFile } from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import {
  albumChanges,
  canEditTags,
  changedFields,
  choosePair,
  cleanValues,
  creditedArtists,
  FIELD_GROUPS,
  fieldProblem,
  fileChanges,
  hasProblem,
  inTrackOrder,
  isWritable,
  matchFile,
  releaseIdIn,
  sameValues,
  saveRequest,
  sharedValues,
  summarizeGroups,
  withCredits,
  withEdit,
  withKnownIds,
  type TagEdits,
} from '../tagEditing'

vi.mock('@/composables/useIsMobileWeb', () => ({ isMobileWebNow: vi.fn(() => false) }))

const ID = '0b7a9f2e-1c4d-4e5f-8a6b-7c8d9e0f1a2b'
const NOBODY = new Map<string, string>()

function file(id: string, fields: TagFields = {}, change: Partial<TagFile> = {}): TagFile {
  return {
    id,
    albumId: 'al',
    path: `A/${id}.flac`,
    library: 'Music',
    libraryId: 1,
    revision: `rev-${id}`,
    duration: 200,
    fields,
    hasCover: true,
    locked: '',
    ...change,
  }
}

function edits(change: Partial<TagEdits> = {}): TagEdits {
  return { album: {}, songs: {}, matched: {}, unticked: new Set(), ...change }
}

describe('canEditTags', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useAuthStore().$patch({
      isAdmin: true,
      health: { session_library_beside: true } as never,
    })
  })
  afterEach(() => void vi.mocked(isMobileWebNow).mockReturnValue(false))

  it("is for the own library's administrator and only its songs", () => {
    expect(canEditTags(['a'])).toBe(true)
    expect(canEditTags(['a', 'srv:home:b'])).toBe(false)
    useAuthStore().isAdmin = false
    expect(canEditTags(['a'])).toBe(false)
  })

  it('is not offered in the phone shell', () => {
    vi.mocked(isMobileWebNow).mockReturnValue(true)
    expect(canEditTags(['a'])).toBe(false)
  })
})

describe('values', () => {
  it('are written without stray whitespace, empties and repeats', () => {
    expect(cleanValues('genre', ['  Indie   Rock ', '', 'Pop', 'Pop', ' '])).toEqual([
      'Indie Rock',
      'Pop',
    ])
  })

  it('keep the line breaks of a comment', () => {
    expect(cleanValues('comment', [' one\r\ntwo '])).toEqual(['one\ntwo'])
  })

  it('are the same however the accent is encoded', () => {
    expect(sameValues('artist', ['Beyoncé'], ['Beyoncé'])).toBe(true)
  })

  it('are the same number with or without a leading zero', () => {
    expect(sameValues('track', ['03'], ['3'])).toBe(true)
    expect(sameValues('title', ['03'], ['3'])).toBe(false)
  })

  it('differ by case, except for ids', () => {
    expect(sameValues('title', ['abc'], ['ABC'])).toBe(false)
    expect(sameValues('mb_release', [ID], [ID.toUpperCase()])).toBe(true)
  })

  it('differ by order: the first artist is the one that counts', () => {
    expect(sameValues('artists', ['A', 'B'], ['B', 'A'])).toBe(false)
  })
})

describe('changedFields', () => {
  it('leaves out what the file has already', () => {
    const current = { title: ['Song'], genre: ['Pop'] }
    expect(changedFields(current, { title: [' Song '], genre: ['Rock'], comment: [] })).toEqual({
      genre: ['Rock'],
    })
  })

  it('removes a field with an empty list', () => {
    expect(changedFields({ comment: ['x'] }, { comment: [''] })).toEqual({ comment: [] })
  })
})

describe('sharedValues', () => {
  it('has one value where the files agree', () => {
    const files = [file('a', { date: ['1999'] }), file('b', { date: ['1999 '] })]
    expect(sharedValues(files, 'date')).toEqual({ values: ['1999'], various: false })
  })

  it('says they differ, also when one has nothing', () => {
    const files = [file('a', { date: ['1999'] }), file('b')]
    expect(sharedValues(files, 'date')).toEqual({ values: [], various: true })
    expect(sharedValues(files, 'genre')).toEqual({ values: [], various: false })
  })
})

describe('fieldProblem', () => {
  it.each([
    ['date', '1999', ''],
    ['date', '1999-12', ''],
    ['date', '1999-12-31', ''],
    ['date', '1999-13', 'date'],
    ['originaldate', '31.12.1999', 'date'],
    ['track', '12', ''],
    ['track', 'A1', 'number'],
    ['mb_release', ID, ''],
    ['mb_release', 'abc', 'mbid'],
    ['title', 'anything', ''],
    ['date', '', ''],
  ])('%s "%s" -> "%s"', (field, value, problem) => {
    expect(fieldProblem(field, [value])).toBe(problem)
  })

  it('counts for a whole set of edits', () => {
    expect(hasProblem({ title: ['x'], track: ['x'] })).toBe(true)
    expect(hasProblem({ title: ['x'], track: ['1'] })).toBe(false)
  })
})

describe('withEdit', () => {
  it('forgets an edit once the old value is typed back', () => {
    expect(withEdit({ title: ['B'], album: ['X'] }, 'title', ['A'], ['A'])).toEqual({
      album: ['X'],
    })
  })

  // Dropping it there would redraw the field without the space.
  it('keeps a space at the end while more is typed', () => {
    expect(withEdit({}, 'title', ['A '], ['A'])).toEqual({ title: ['A '] })
  })

  it('takes an edit back with null', () => {
    expect(withEdit({ title: ['B'] }, 'title', null)).toEqual({})
  })

  it('keeps an empty value that is a change', () => {
    expect(withEdit({}, 'title', [], ['A'])).toEqual({ title: [] })
    expect(withEdit({}, 'title', [], null)).toEqual({ title: [] })
  })
})

describe('creditedArtists', () => {
  it('parts what the library itself would part', () => {
    expect(creditedArtists('A feat. B', NOBODY)).toEqual(['A', 'B'])
    expect(creditedArtists('A; B / C', NOBODY)).toEqual(['A', 'B', 'C'])
    expect(creditedArtists('AC/DC', NOBODY)).toEqual(['AC/DC'])
  })

  it('parts "&" and "," only for artists it knows', () => {
    expect(creditedArtists('Earth, Wind & Fire', NOBODY)).toEqual(['Earth, Wind & Fire'])
    const known = new Map([
      ['bicep', '1'],
      ['hammer', '2'],
    ])
    expect(creditedArtists('Bicep & Hammer', known)).toEqual(['Bicep', 'Hammer'])
  })
})

describe('withCredits', () => {
  const current = {
    artist: ['Old'],
    artists: ['Old'],
    artistsort: ['Old, The'],
    mb_artist: [ID],
    albumartist: ['Old'],
    albumartists: ['Old'],
    mb_albumartist: [ID],
  }

  // The library reads both before the printed name.
  it('takes the list and the ids along with a new printed artist', () => {
    expect(withCredits(current, { artist: ['New feat. Guest'] }, NOBODY)).toEqual({
      artist: ['New feat. Guest'],
      artists: ['New', 'Guest'],
      artistsort: [],
      mb_artist: [],
    })
  })

  it('does the same for the album artist, and only that', () => {
    expect(withCredits(current, { albumartist: ['New'] }, NOBODY)).toEqual({
      albumartist: ['New'],
      albumartists: ['New'],
      albumartistsort: [],
      mb_albumartist: [],
    })
  })

  it('keeps what was edited along with it', () => {
    const typed = { artist: ['New'], artists: ['N', 'M'], artistsort: ['N'], mb_artist: [ID] }
    expect(withCredits(current, typed, NOBODY)).toEqual(typed)
  })

  it('drops the ids alone when only the list changes', () => {
    expect(withCredits(current, { artists: ['A', 'B'] }, NOBODY)).toEqual({
      artists: ['A', 'B'],
      mb_artist: [],
    })
  })

  it('leaves everything when the artist is what it was', () => {
    expect(withCredits(current, { artist: [' Old '], title: ['x'] }, NOBODY)).toEqual({
      artist: [' Old '],
      title: ['x'],
    })
  })
})

describe('fileChanges', () => {
  describe("with a shop's album, which has no ids", () => {
    const old = {
      id: 'a',
      fields: {
        artist: ['Jay-Z'],
        mb_artist: ['1'],
        albumartist: ['Gull'],
        mb_albumartist: ['2'],
        mb_release: ['3'],
      },
    } as unknown as Parameters<typeof fileChanges>[0]
    const matched = { a: { artist: ['JAY Z'], albumartist: ['The Piers'] } }
    const change = (more: object = {}) => fileChanges(old, edits({ matched, ...more }), NOBODY)

    it('takes away the ids of another artist and those of the edition', () => {
      expect(change()).toEqual({
        artist: ['JAY Z'],
        albumartist: ['The Piers'],
        mb_albumartist: [],
        mb_release: [],
      })
    })

    it('leaves what was unticked or typed', () => {
      expect(change({ unticked: new Set(['albumartist', 'mbids']) })).toEqual({ artist: ['JAY Z'] })
      expect(change({ songs: { a: { mb_release: ['4'] } } })).toMatchObject({ mb_release: ['4'] })
    })
  })

  it('takes away what sorted the old names and called the old album a compilation', () => {
    const hits = file('a', {
      title: ['Same'],
      titlesort: ['Same, The'],
      album: ['Hits'],
      albumsort: ['Hits, The'],
      albumartist: ['Various Artists'],
      compilation: ['1'],
      barcode: ['1'],
    })
    const matched = { a: { title: ['Same'], album: ['Showcase'], albumartist: ['Patsy'] } }
    expect(fileChanges(hits, edits({ matched }), NOBODY)).toEqual({
      album: ['Showcase'],
      albumsort: [],
      albumartist: ['Patsy'],
      compilation: [],
    })
  })

  const old = file('a', {
    title: ['Old'],
    genre: ['Pop'],
    label: ['Label'],
    artist: ['Artist'],
    mb_artist: [ID],
  })

  it('puts what MusicBrainz has over the old value, genres included', () => {
    const matched = { a: { title: ['New'], genre: ['Rock', 'Indie'] } }
    expect(fileChanges(old, edits({ matched }), NOBODY)).toEqual({
      title: ['New'],
      genre: ['Rock', 'Indie'],
    })
  })

  it('keeps the old value where MusicBrainz has none', () => {
    expect(fileChanges(old, edits({ matched: { a: { label: [] } } }), NOBODY)).toEqual({})
  })

  it('keeps the old value of an unticked field', () => {
    const matched = { a: { title: ['New'], genre: ['Rock'] } }
    const unticked = new Set(['genre'])
    expect(fileChanges(old, edits({ matched, unticked }), NOBODY)).toEqual({ title: ['New'] })
  })

  it("unticks an artist's list and ids with the name", () => {
    const matched = { a: { artist: ['X'], artists: ['X'], artistsort: ['X'], mb_artist: ['x'] } }
    const unticked = new Set(['artist'])
    expect(fileChanges(old, edits({ matched, unticked }), NOBODY)).toEqual({})
  })

  it('lets a match win over what was typed, and the typed value stand where it is unticked', () => {
    const songs = { a: { title: ['Typed'] } }
    const matched = { a: { title: ['Matched'] } }
    expect(fileChanges(old, edits({ songs, matched }), NOBODY)).toEqual({ title: ['Matched'] })
    expect(
      fileChanges(old, edits({ songs, matched, unticked: new Set(['title']) }), NOBODY),
    ).toEqual({ title: ['Typed'] })
  })

  it('lets a song go before its album', () => {
    const change = edits({ album: { genre: ['A'] }, songs: { a: { genre: ['B'] } } })
    expect(fileChanges(old, change, NOBODY)).toEqual({ genre: ['B'] })
  })

  it('applies an album artist only where it is another one', () => {
    const same = file('b', { albumartist: ['Band'], mb_albumartist: [ID] })
    expect(fileChanges(same, edits({ album: { albumartist: ['Band'] } }), NOBODY)).toEqual({})
  })
})

describe('the match of a shop', () => {
  const has = {
    title: ['One'],
    barcode: ['0111'],
    mb_release: [ID],
    mb_releasetrack: ['t1'],
    mb_releasegroup: ['g1'],
    label: ['Old'],
    media: ['CD'],
  }
  const match = { title: ['One'], barcode: ['111'], date: ['2001'] }
  const all = (files: TagFile[], matched: Record<string, TagFields>, joins = false) =>
    files.map((one) =>
      fileChanges(
        one,
        edits({ matched: withKnownIds(files, matched), unticked: new Set(['barcode']), joins }),
        NOBODY,
      ),
    )

  it('is the release the files name where it has their barcode', () => {
    expect(all([file('a', has)], { a: match })).toEqual([{ date: ['2001'] }])
    // Another song now, so no longer that track.
    expect(all([file('a', has)], { a: { ...match, title: ['Two'] } })).toEqual([
      { date: ['2001'], title: ['Two'], mb_releasetrack: [] },
    ])
  })

  it('makes one album of files that do not all say so', () => {
    const { barcode: _, ...named } = has
    const files = [file('a', has), file('b', named), file('c', { title: ['One'] })]
    const [, b, c] = all(files, { a: match, b: match, c: match })
    expect(b).toEqual({ date: ['2001'] })
    expect(c).toEqual({ date: ['2001'], mb_release: [ID], mb_releasegroup: ['g1'] })
  })

  it.each([
    ['another barcode', [has, { ...has, barcode: ['222'] }], match],
    ['two releases', [has, { ...has, mb_release: [ID.replace(/^./, 'f')] }], match],
    ['no barcode to go by', [{ ...has, barcode: [] }], match],
    ['ids of its own', [has], { ...match, mb_release: ['r2'] }],
  ])('is taken as it is with %s', (_, files, found) => {
    const tagged = files.map((fields, i) => file(`${i}`, fields))
    const matched = Object.fromEntries(tagged.map(({ id }) => [id, found]))
    expect(withKnownIds(tagged, matched)).toBe(matched)
  })
})

it('makes albums one also beside details of another edition', () => {
  const part = file('a', { album: ['Tide'], barcode: ['111'] })
  const fields = { album: ['Tide'], barcode: ['222'], mb_release: ['r2'], label: ['New'] }
  const change = (joins: boolean) =>
    fileChanges(
      part,
      edits({ matched: { a: fields }, unticked: new Set(['barcode']), onlyMissing: true, joins }),
      NOBODY,
    )
  expect(change(false)).toEqual({})
  expect(change(true)).toEqual({ mb_release: ['r2'] })
})

describe('a match of another edition', () => {
  const old = file('a', {
    albumartist: ['Foo'],
    mb_release: [ID],
    barcode: ['111'],
    discsubtitle: ['Bonus'],
    date: ['1999'],
  })
  const match = {
    albumartist: ['Various Artists'],
    compilation: ['1'],
    mb_release: ['r2'],
    label: ['New'],
    media: ['CD'],
    genre: ['Rock'],
  }
  const change = (fields: TagFields, off: string[], onlyMissing: boolean, has = old) =>
    fileChanges(has, edits({ matched: { a: fields }, unticked: new Set(off), onlyMissing }), NOBODY)

  it('adds nothing of it beside the old one where only gaps are filled', () => {
    expect(change(match, ['mbids', 'albumartist'], true)).toEqual({ genre: ['Rock'] })
    // It says so by its barcode alone.
    const byCode = file('a', { barcode: ['0111'] })
    const fields = { barcode: ['222'], mb_release: ['r2'], label: ['New'], genre: ['Rock'] }
    expect(change(fields, ['barcode'], true, byCode)).toEqual({ genre: ['Rock'] })
  })

  it('fills them in for the same edition', () => {
    const same = file('a', { barcode: ['0111'] })
    const fields = { barcode: ['11-1'], label: ['New'] }
    expect(change(fields, ['barcode'], true, same)).toEqual({ label: ['New'] })
  })

  it('adds them once the edition itself is to be replaced', () => {
    const fields = { ...match, barcode: ['111'] }
    const changed = change(fields, ['albumartist'], true)
    expect(changed).toMatchObject({ label: ['New'], media: ['CD'] })
    // Nothing there is taken away without its own tick.
    expect(changed).not.toHaveProperty('discsubtitle')
  })

  it('leaves nothing of the old one where all is taken', () => {
    expect(change(match, [], false)).toMatchObject({ barcode: [], discsubtitle: [] })
    // The year of another edition is better than none.
    expect(change(match, [], false)).not.toHaveProperty('date')
    expect(change({ ...match, originaldate: ['1990'] }, [], false)).toHaveProperty('date', [])
    expect(change(match, ['mbids'], false)).not.toHaveProperty('barcode')
    expect(change({ ...match, mb_release: [ID] }, [], false)).not.toHaveProperty('barcode')
  })
})

describe('withEdit', () => {
  it('keeps several names several though they are typed as one text', () => {
    const typed = (text: string, original: string[], field = 'artist') =>
      withEdit({}, field, [text], original)[field]
    expect(typed('Ann; Bobby', ['Ann', 'Bob'])).toEqual(['Ann', 'Bobby'])
    expect(typed('Ann; Bobby', ['Ann; Bob'])).toEqual(['Ann; Bobby'])
    expect(typed('a; c', ['a', 'b'], 'comment')).toEqual(['a; c'])
  })
})

describe('albumChanges', () => {
  it('names old and new, and only the files that change', () => {
    const files = [file('a', { date: ['1999'] }), file('b', { date: ['2000'] })]
    const changes = albumChanges(files, edits({ album: { date: ['2000'] } }), false, NOBODY)
    expect(changes).toHaveLength(1)
    expect(changes[0]!.file.id).toBe('a')
    expect(changes[0]!.fields).toEqual([{ name: 'date', before: ['1999'], after: ['2000'] }])
  })

  // The library refuses a typed value a format cannot hold, and shortens
  // the others.
  it('tells what was typed from what was not', () => {
    const change = edits({
      album: { artist: ['A; B'], genre: ['Typed'], label: ['L'] },
      matched: { a: { genre: ['Rock', 'Pop'], media: ['CD'], label: ['M'] } },
      unticked: new Set(['label']),
    })
    const [only] = albumChanges([file('a')], change, false, NOBODY)
    expect(only!.fields.map(({ name }) => name).sort()).toEqual(
      ['artist', 'artists', 'genre', 'label', 'media'].sort(),
    )
    expect([...only!.loose].sort()).toEqual(['artists', 'genre', 'media'])
  })

  it('leaves files alone that cannot be written, or not yet', () => {
    const files = [
      file('a', {}, { locked: 'unsupported' }),
      file('b', {}, { locked: 'hardlinked' }),
      file('c'),
    ]
    const change = edits({ album: { date: ['2000'] } })
    const ids = (hardlinks: boolean) =>
      albumChanges(files, change, hardlinks, NOBODY).map((c) => c.file.id)
    expect(ids(false)).toEqual(['c'])
    expect(ids(true)).toEqual(['b', 'c'])
    expect(isWritable(files[0]!, true)).toBe(false)
  })
})

describe('summarizeGroups', () => {
  it('shows a change all files share, and only counts one they do not', () => {
    const files = [
      file('a', { title: ['1'], album: ['Old'] }),
      file('b', { title: ['2'], album: ['Old'] }),
    ]
    const change = edits({
      album: { album: ['New'] },
      songs: { a: { title: ['x'] }, b: { title: ['y'] } },
    })
    const groups = summarizeGroups(albumChanges(files, change, false, NOBODY))
    expect(groups).toEqual([
      { key: 'title', files: 2, change: null },
      { key: 'album', files: 2, change: { name: 'album', before: ['Old'], after: ['New'] } },
    ])
  })

  it('counts an artist with list and ids once', () => {
    const files = [file('a', { artist: ['Old'], mb_artist: [ID] })]
    const change = edits({ songs: { a: { artist: ['New'] } } })
    const groups = summarizeGroups(albumChanges(files, change, false, NOBODY))
    expect(groups.map(({ key, files: n }) => [key, n])).toEqual([['artist', 1]])
  })

  it('has every field in one group only', () => {
    const all = FIELD_GROUPS.flatMap(({ fields }) => fields)
    expect(new Set(all).size).toBe(all.length)
  })
})

describe('saveRequest', () => {
  const files = [
    file('a', { title: ['1'] }),
    file('b', { title: ['2'] }),
    file('c', {}, { locked: 'read_only' }),
  ]
  const changes = albumChanges(files, edits({ songs: { a: { title: ['x'] } } }), false, NOBODY)

  it('sends the changed files with the state they were read in', () => {
    expect(saveRequest('Album', files, changes, { hardlinks: false })).toEqual({
      name: 'Album',
      changes: [{ id: 'a', revision: 'rev-a', fields: { title: ['x'] }, loose: [] }],
      cover: '',
      coverMode: 'missing',
      hardlinks: false,
      confirm: [],
    })
  })

  it('names every writable file when a cover goes with it', () => {
    const cover = { id: 'cov', mode: 'replace' as const }
    const request = saveRequest('Album', files, changes, { hardlinks: false, cover })
    expect(request).toMatchObject({ cover: 'cov', coverMode: 'replace' })
    expect(request.changes.map(({ id, fields }) => [id, fields])).toEqual([
      ['a', { title: ['x'] }],
      ['b', {}],
    ])
  })
})

describe('matching', () => {
  it('asks with what was typed over what the file has', () => {
    const asked = matchFile(file('a', { title: ['Old'], album: ['Album'], track: ['1'] }), {
      album: { album: ['Better'] },
      songs: { a: { title: ['New'] } },
    })
    expect(asked).toMatchObject({
      id: 'a',
      title: 'New',
      album: 'Better',
      track: '1',
      artist: '',
      duration: 200,
    })
  })

  it('finds the release in a link or a bare id, and nothing else', () => {
    expect(releaseIdIn(` ${ID.toUpperCase()} `)).toBe(ID)
    expect(releaseIdIn(`https://musicbrainz.org/release/${ID}/disc/1#x`)).toBe(ID)
    expect(releaseIdIn(`https://beta.musicbrainz.org/release/${ID}`)).toBe(ID)
    expect(releaseIdIn(`https://musicbrainz.org/release-group/${ID}`)).toBeNull()
    expect(releaseIdIn('Some album')).toBeNull()
  })

  it('gives a track to one file at a time', () => {
    const chosen = choosePair({ a: 't1', b: null, c: null }, 'b', 't1')
    expect(chosen).toEqual({ b: 't1', c: null })
    expect(choosePair(chosen, 'd', null)).toEqual({ b: 't1', c: null, d: null })
  })
})

describe('inTrackOrder', () => {
  const at = (path: string, disc = '', track = '') => ({
    path,
    fields: { disc: disc ? [disc] : [], track: track ? [track] : [] },
  })
  const paths = (files: { path: string }[]) => files.map(({ path }) => path)

  it('goes by disc and number, over the folders the songs lie in', () => {
    const files = [
      at('A/2-02.mp3', '2', '2'),
      at('A/1-13.mp3', '1', '13/25'),
      at('B/1-05.mp3', '1', '5'),
      at('B/4.mp3', '', '4'),
    ]
    expect(paths(inTrackOrder(files))).toEqual([
      'B/4.mp3',
      'B/1-05.mp3',
      'A/1-13.mp3',
      'A/2-02.mp3',
    ])
  })

  it('has songs without a number last, by their names', () => {
    const files = [at('A/10 x.mp3'), at('B/9 x.mp3'), at('A/z.mp3', '3', '1')]
    expect(paths(inTrackOrder(files))).toEqual(['A/z.mp3', 'B/9 x.mp3', 'A/10 x.mp3'])
  })
})
