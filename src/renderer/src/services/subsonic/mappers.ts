import type { RawAlbum, RawArtist, RawPlaylist, RawRadioStation, RawSong } from './types'
import type { Album, Artist, Playlist, RadioStation, Song, SongCredit } from '@/types/library'

// The songs of one artist share one list: a catalogue has far fewer
// different credits than songs.
const knownCredits = new Map<string, readonly SongCredit[]>()

function mapCredits(artists: RawSong['artists']): readonly SongCredit[] {
  const credits = (artists ?? []).flatMap(({ id, name }) => (id && name ? [{ id, name }] : []))
  const key = JSON.stringify(credits)
  const known = knownCredits.get(key)
  if (known) return known
  knownCredits.set(key, credits)
  return credits
}

export function mapSong(raw: RawSong): Song {
  return {
    id: raw.id,
    title: raw.title,
    artist: raw.artist ?? 'Unknown',
    artistId: raw.artistId ?? '',
    ...(raw.artists?.length && { credits: mapCredits(raw.artists) }),
    album: raw.album ?? '',
    albumId: raw.albumId ?? '',
    duration: raw.duration ?? 0,
    trackNumber: raw.track ?? null,
    discNumber: raw.discNumber ?? null,
    year: raw.year ?? null,
    genre: raw.genre ?? raw.genres?.[0]?.name ?? null,
    genres: (raw.genres ?? []).map((genre) => genre.name).filter(Boolean),
    coverArtId: raw.coverArt ?? null,
    starred: raw.starred != null,
    rating: raw.userRating ?? 0,
    playCount: raw.playCount ?? 0,
    format: raw.suffix ?? null,
    bitRate: raw.bitRate ?? null,
    replayGain: raw.replayGain
      ? {
          trackGain: raw.replayGain.trackGain,
          albumGain: raw.replayGain.albumGain,
          trackPeak: raw.replayGain.trackPeak,
          albumPeak: raw.replayGain.albumPeak,
        }
      : null,
    // The optional columns. A server that sends none of these (plain
    // Subsonic, or a bridge whose list response doesn't carry the field)
    // leaves them null, which is what the column renders as blank - see
    // services/library/songColumns.ts.
    added: raw.created ?? null,
    lastPlayed: raw.played ?? null,
    size: raw.size ?? null,
    // Navidrome writes a 0 into bpm and samplingRate/bitDepth for a file
    // that has no such tag at all, so a plain ?? would turn "unknown" into
    // a printed zero.
    bpm: raw.bpm || null,
    sampleRate: raw.samplingRate || null,
    bitDepth: raw.bitDepth || null,
    comment: raw.comment || null,
    path: raw.path ?? null,
  }
}

export function mapAlbum(raw: RawAlbum): Album {
  const originalYear = raw.originalReleaseDate?.year ?? null
  const editionYear = raw.releaseDate?.year ?? null
  return {
    id: raw.id,
    name: raw.name,
    artist: raw.artist ?? 'Unknown',
    artistId: raw.artistId ?? '',
    coverArtId: raw.coverArt ?? null,
    songCount: raw.songCount,
    duration: raw.duration,
    year: raw.year ?? null,
    genre: raw.genre ?? null,
    starred: raw.starred != null,
    rating: raw.userRating ?? 0,
    sortName: raw.sortName ?? null,
    songs: (raw.song ?? []).map(mapSong),
    labels: (raw.recordLabels ?? []).map((label) => label.name).filter(Boolean),
    releaseTypes: (raw.releaseTypes ?? []).map((type) => type.toLowerCase()).filter(Boolean),
    genres: (raw.genres ?? []).map((genre) => genre.name).filter(Boolean),
    version: raw.version || null,
    originalYear,
    reissueYear: originalYear && editionYear && editionYear !== originalYear ? editionYear : null,
    musicBrainzId: raw.musicBrainzId || null,
    created: raw.created || null,
    ...(raw.played && { played: raw.played }),
    ...(raw.playCount !== undefined && { playCount: raw.playCount }),
  }
}

export function mapArtist(raw: RawArtist): Artist {
  return {
    id: raw.id,
    name: raw.name,
    albumCount: raw.albumCount ?? raw.album?.length ?? 0,
    coverArtId: raw.coverArt ?? null,
    imageUrl: raw.artistImageUrl ?? null,
    starred: raw.starred != null,
    rating: raw.userRating ?? 0,
    sortName: raw.sortName ?? null,
    ...(raw.musicBrainzId && { musicBrainzId: raw.musicBrainzId }),
    ...(raw.disambiguation && { disambiguation: raw.disambiguation }),
    albums: (raw.album ?? []).map(mapAlbum),
  }
}

export function mapPlaylist(raw: RawPlaylist): Playlist {
  return {
    id: raw.id,
    name: raw.name,
    songCount: raw.songCount,
    duration: raw.duration,
    coverArtId: raw.coverArt ?? null,
    public: raw.public ?? false,
    owner: raw.owner ?? '',
    changed: raw.changed ?? null,
    readonly: raw.readonly ?? false,
    smart: raw.validUntil != null,
    ...(raw.owned !== undefined && { ownedByUser: raw.owned }),
    ...(raw.comment && { comment: raw.comment }),
    songs: (raw.entry ?? []).map(mapSong),
  }
}

export function mapRadioStation(raw: RawRadioStation): RadioStation {
  return {
    id: raw.id,
    name: raw.name,
    streamUrl: raw.streamUrl,
    homePageUrl: raw.homePageUrl ?? null,
  }
}
