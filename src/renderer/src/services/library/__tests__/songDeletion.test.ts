// Who may delete songs: an administrator of Beacon's own library, and only
// what is in it.
import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { canDeleteFromOwnLibrary } from '../songDeletion'
import { useAuthStore } from '@/stores/auth'

function signedIn(software: string, isAdmin: boolean | null, beside = software === 'beacon'): void {
  const auth = useAuthStore()
  const health = { session_server_software: software, session_library_beside: beside }
  auth.$patch({ isAdmin, health: health as never })
}

describe('canDeleteFromOwnLibrary', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('lets an administrator of the own library delete its songs', () => {
    signedIn('beacon', true)
    expect(canDeleteFromOwnLibrary(['a', 'b'])).toBe(true)
  })

  it('is no for anyone else, or another server', () => {
    signedIn('beacon', false)
    expect(canDeleteFromOwnLibrary(['a'])).toBe(false)
    signedIn('navidrome', true)
    expect(canDeleteFromOwnLibrary(['a'])).toBe(false)
  })

  it('leaves out a linked server, an external source and nothing at all', () => {
    signedIn('beacon', true)
    expect(canDeleteFromOwnLibrary(['a', 'srv:home:b'])).toBe(false)
    expect(canDeleteFromOwnLibrary(['ext:1:b'])).toBe(false)
    expect(canDeleteFromOwnLibrary([])).toBe(false)
  })

  // The library lets its administration in only beside it: the desktop app
  // and another Beacon reach it from afar.
  it('is no from afar, administrator or not', () => {
    signedIn('beacon', true, false)
    expect(canDeleteFromOwnLibrary(['a'])).toBe(false)
    expect(useAuthStore().administersOwnLibrary).toBe(false)
  })
})
