import { describe, expect, it } from 'vitest'
import { artistStatsByName, artistStatsKey } from '../artistStats'
import { guestsAmong, namesakesAmong } from '../mergeArtists'
import { artistNameKey } from '@/services/artistCredits'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Artist } from '@/types/library'

describe('artistStatsByName', () => {
  const songs = [
    makeSong('1', {
      artist: 'Tide',
      genre: 'Rock',
      year: 1999,
      duration: 200,
      playCount: 3,
      lastPlayed: '2026-01-01T00:00:00Z',
      added: '2020-05-01T00:00:00Z',
    }),
    makeSong('2', {
      artist: 'Tide',
      genre: 'Pop',
      year: 2011,
      duration: 100,
      playCount: 4,
      lastPlayed: '2026-03-01T00:00:00Z',
      added: '2019-01-01T00:00:00Z',
    }),
    makeSong('3', { artist: 'Tide feat. Moon', genre: 'Rock', year: 2005, duration: 60 }),
  ]
  const stats = artistStatsByName(songs)
  const tide = stats.get(artistNameKey('Tide'))!

  it('adds up every song the artist is credited on, guest spots too', () => {
    expect(tide.songCount).toBe(3)
    expect(tide.duration).toBe(360)
    expect(tide.playCount).toBe(7)
    expect(stats.get(artistNameKey('Moon'))?.songCount).toBe(1)
  })

  it('names the genre most of the songs carry', () => {
    expect(tide.genre).toBe('Rock')
  })

  it('spans the years and keeps the latest play and addition', () => {
    expect([tide.firstYear, tide.lastYear]).toEqual([1999, 2011])
    expect(tide.lastPlayed).toBe('2026-03-01T00:00:00Z')
    expect(tide.added).toBe('2020-05-01T00:00:00Z')
  })
})

describe('artists of one name on one server', () => {
  const singer = { id: 'singer', name: 'Fergie' }
  const dj = { id: 'dj', name: 'Fergie' }
  const songs = [
    makeSong('1', { artist: 'Fergie', credits: [singer], playCount: 5 }),
    makeSong('2', {
      artist: 'Fergie feat. Moon',
      credits: [singer, { id: 'moon', name: 'Moon' }],
      playCount: 1,
    }),
    makeSong('3', { artist: 'Fergie', credits: [dj], playCount: 2 }),
  ]
  const counted = (listed: { id: string; name: string }[], all = songs) => {
    const artists = listed as Artist[]
    const namesakes = namesakesAmong([...artists, ...guestsAmong(all, artists)])
    const stats = artistStatsByName(all, namesakes)
    return listed.map((artist) => stats.get(artistStatsKey(artist, namesakes))?.songCount)
  }

  it('have the songs that name them by id', () => {
    expect(counted([singer, dj])).toEqual([2, 1])
  })

  it('are told apart where only one has an album', () => {
    expect(counted([singer])).toEqual([2])
  })

  it('both have a song that does not say which of them it means', () => {
    expect(counted([singer, dj], [...songs, makeSong('4', { artist: 'Fergie' })])).toEqual([3, 2])
  })
})
