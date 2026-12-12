import { describe, expect, it } from 'vitest'
import { capabilitiesFor } from '../capabilities'

/** The one place that decides which controls a given server type gets to
 * show. A wrong value here is a dead-end button (or a hidden feature that
 * would have worked), so each of these pins a claim the bridges actually
 * have to back up. */
describe('capabilitiesFor', () => {
  it('gives an unknown server type the full Subsonic set', () => {
    // Navidrome and anything else Subsonic-compatible share one path, and
    // a server type nobody taught this about is far likelier to be one of
    // those than a bridge with holes in it.
    expect(capabilitiesFor('subsonic')).toEqual(capabilitiesFor('something-else'))
    expect(capabilitiesFor('subsonic').favorites).toBe(true)
  })

  it('offers favorites everywhere, on Plex as its five-star rating', () => {
    for (const type of ['subsonic', 'jellyfin', 'plex']) {
      expect(capabilitiesFor(type).favorites).toBe(true)
    }
    expect(capabilitiesFor('plex').favoritesAreTopRating).toBe(true)
    expect(capabilitiesFor('jellyfin').favoritesAreTopRating).toBe(false)
    expect(capabilitiesFor('subsonic').favoritesAreTopRating).toBe(false)
  })

  it('hides star ratings only on Jellyfin, which has no rating scale', () => {
    expect(capabilitiesFor('jellyfin').personalRating).toBe(false)
    expect(capabilitiesFor('plex').personalRating).toBe(true)
  })

  it("asks for the file's own lyrics wherever a bridge can answer", () => {
    // All three are bridged now — Jellyfin's /Audio/{id}/Lyrics and Plex's
    // own lyric stream on the track. The flag stays because it decides
    // whether the request is worth making at all.
    expect(capabilitiesFor('subsonic').fileLyrics).toBe(true)
    expect(capabilitiesFor('jellyfin').fileLyrics).toBe(true)
    expect(capabilitiesFor('plex').fileLyrics).toBe(true)
  })

  it('offers a library rescan on every server type, to an admin', () => {
    // All three are bridged now: Navidrome natively, Jellyfin onto its
    // library-scan task, Plex onto a refresh of the music section.
    expect(capabilitiesFor('subsonic', true).libraryScan).toBe(true)
    expect(capabilitiesFor('jellyfin', true).libraryScan).toBe(true)
    expect(capabilitiesFor('plex', true).libraryScan).toBe(true)
  })

  it('takes the rescan away from an account that is not an admin', () => {
    // Every one of them reserves a scan for administrators — Navidrome
    // marks startScan adminOnly in its own route table, Jellyfin's API
    // requires elevation, Plex needs the server's owner. A non-admin
    // pressing the button could only ever get an error back.
    expect(capabilitiesFor('subsonic', false).libraryScan).toBe(false)
    expect(capabilitiesFor('jellyfin', false).libraryScan).toBe(false)
    expect(capabilitiesFor('plex', false).libraryScan).toBe(false)
  })

  it('leaves the rescan alone while the server has not said either way', () => {
    // Not every OpenSubsonic-compatible server answers getUser.view.
    // Hiding a button that would have worked is worse than showing one
    // that might be refused.
    expect(capabilitiesFor('subsonic', null).libraryScan).toBe(true)
    expect(capabilitiesFor('subsonic').libraryScan).toBe(true)
  })

  it('changes nothing but the admin-only controls, whatever the account is', () => {
    const {
      libraryScan: _adminScan,
      logLevelControl: _adminLog,
      internetRadioManagement: _adminRadio,
      castPermissions: _adminCast,
      ...adminRest
    } = capabilitiesFor('subsonic', true)
    const {
      libraryScan: _plainScan,
      logLevelControl: _plainLog,
      internetRadioManagement: _plainRadio,
      castPermissions: _plainCast,
      ...plainRest
    } = capabilitiesFor('subsonic', false)

    expect(adminRest).toEqual(plainRest)
  })

  it('offers cast permissions to an admin on every server type', () => {
    expect(capabilitiesFor('subsonic', true).castPermissions).toBe(true)
    expect(capabilitiesFor('jellyfin', true).castPermissions).toBe(true)
    expect(capabilitiesFor('plex', true).castPermissions).toBe(true)
  })

  it('takes cast permissions away from an account that is not an admin', () => {
    expect(capabilitiesFor('subsonic', false).castPermissions).toBe(false)
    expect(capabilitiesFor('jellyfin', false).castPermissions).toBe(false)
    expect(capabilitiesFor('plex', false).castPermissions).toBe(false)
  })

  it('requires a definite admin for cast permissions, unlike the other admin controls', () => {
    // A server that never answered must not offer a section whose save the
    // backend refuses with a 403 — see capabilitiesFor()'s own comment.
    expect(capabilitiesFor('subsonic', null).castPermissions).toBe(false)
    expect(capabilitiesFor('subsonic').castPermissions).toBe(false)
  })

  /** Navidrome puts create/update/deleteInternetRadioStation behind its own
   * `adminOnly` route group and answers a non-admin with Subsonic error 50,
   * while getInternetRadioStations stays open — so the saved list still
   * plays for everyone and only the editing controls have to go. */
  it('takes station management away from a non-admin Subsonic account only', () => {
    expect(capabilitiesFor('subsonic', false).internetRadioManagement).toBe(false)
    // Not the browsing/playing half of the feature — that one is nobody's
    // admin business.
    expect(capabilitiesFor('subsonic', false).internetRadio).toBe(true)
  })

  /** Jellyfin and Plex sessions keep their stations in connect's own list
   * (core/radio_stations.py), which has no notion of a media-server admin —
   * so this is the one admin-gated flag that is not gated for them. */
  it('leaves station management alone for Jellyfin and Plex, admin or not', () => {
    expect(capabilitiesFor('jellyfin', false).internetRadioManagement).toBe(true)
    expect(capabilitiesFor('plex', false).internetRadioManagement).toBe(true)
  })

  it('leaves station management alone while the server has not said either way', () => {
    expect(capabilitiesFor('subsonic', null).internetRadioManagement).toBe(true)
    expect(capabilitiesFor('subsonic').internetRadioManagement).toBe(true)
  })

  it('offers the log-level control on every server type, to an admin', () => {
    // Not a media-server capability at all (see ServerCapabilities'
    // logLevelControl doc comment) — true everywhere the way libraryScan
    // is, for the same isAdmin reason.
    expect(capabilitiesFor('subsonic', true).logLevelControl).toBe(true)
    expect(capabilitiesFor('jellyfin', true).logLevelControl).toBe(true)
    expect(capabilitiesFor('plex', true).logLevelControl).toBe(true)
  })

  it('takes the log-level control away from an account that is not an admin', () => {
    expect(capabilitiesFor('subsonic', false).logLevelControl).toBe(false)
    expect(capabilitiesFor('jellyfin', false).logLevelControl).toBe(false)
    expect(capabilitiesFor('plex', false).logLevelControl).toBe(false)
  })

  it('leaves the log-level control alone while the server has not said either way', () => {
    expect(capabilitiesFor('subsonic', null).logLevelControl).toBe(true)
    expect(capabilitiesFor('subsonic').logLevelControl).toBe(true)
  })

  it('offers the smart playlist editor on Navidrome alone, admin or not', () => {
    expect(capabilitiesFor('subsonic', null, 'navidrome').smartPlaylistEditor).toBe(true)
    expect(capabilitiesFor('subsonic', false, 'navidrome').smartPlaylistEditor).toBe(true)
    // Another Subsonic server, or one that does not say what it is.
    expect(capabilitiesFor('subsonic', null, 'gonic').smartPlaylistEditor).toBe(false)
    expect(capabilitiesFor('subsonic').smartPlaylistEditor).toBe(false)
    // A bridge never speaks Navidrome's own API, whatever it were to report.
    expect(capabilitiesFor('jellyfin', null, 'navidrome').smartPlaylistEditor).toBe(false)
    expect(capabilitiesFor('plex', null, 'navidrome').smartPlaylistEditor).toBe(false)
  })

  it('keeps a description and public flag to servers with somewhere to put them', () => {
    expect(capabilitiesFor('subsonic').playlistDetails).toBe(true)
    expect(capabilitiesFor('jellyfin').playlistDetails).toBe(false)
    expect(capabilitiesFor('plex').playlistDetails).toBe(false)
  })

  it("hides on Beacon's own library what it does not keep yet, and only there", () => {
    const library = capabilitiesFor('subsonic', true, 'beacon')
    for (const missing of ['songRadio', 'playHistoryStats'] as const) {
      expect(library[missing]).toBe(false)
      expect(capabilitiesFor('subsonic', true, 'navidrome')[missing]).toBe(true)
    }
    // What it keeps per account and answers stays.
    for (const kept of [
      'favorites',
      'personalRating',
      'emptyPlaylistCreation',
      'playlistDetails',
      'internetRadio',
      'internetRadioManagement',
      'serverQueue',
      'libraryScan',
      'castPermissions',
      'fileLyrics',
    ] as const) {
      expect(library[kept]).toBe(true)
    }
    // Its stations are the administrator's to change, as on Navidrome.
    expect(capabilitiesFor('subsonic', false, 'beacon').internetRadioManagement).toBe(false)
  })

  it('gives playlist administration only to a definite Navidrome admin', () => {
    expect(capabilitiesFor('subsonic', true, 'navidrome').playlistAdmin).toBe(true)
    expect(capabilitiesFor('subsonic', null, 'navidrome').playlistAdmin).toBe(false)
    expect(capabilitiesFor('subsonic', false, 'navidrome').playlistAdmin).toBe(false)
    expect(capabilitiesFor('subsonic', true, 'gonic').playlistAdmin).toBe(false)
    expect(capabilitiesFor('jellyfin', true, 'navidrome').playlistAdmin).toBe(false)
  })
})
