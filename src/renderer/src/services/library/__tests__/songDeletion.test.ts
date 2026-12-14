// Who may delete songs: an administrator of Beacon's own library, and only
// what is in it.
import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { canDeleteFromOwnLibrary } from '../songDeletion'
import { useAuthStore } from '@/stores/auth'

function signedIn(software: string, isAdmin: boolean | null): void {
  const auth = useAuthStore()
  auth.$patch({ isAdmin, health: { session_server_software: software } as never })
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
  // reaches a library from afar only.
  it('is no in the desktop app, administrator or not', () => {
    const w = window as unknown as { api?: unknown }
    w.api = {}
    try {
      signedIn('beacon', true)
      expect(canDeleteFromOwnLibrary(['a'])).toBe(false)
      expect(useAuthStore().administersOwnLibrary).toBe(false)
    } finally {
      delete w.api
    }
  })
})
