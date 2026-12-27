// song-actions.js — the sheet entries the song lists, the queue and Now
// Playing share beside the favourite (favorite.js).

import { fetchPlaylistChoices, sendCommand, sendReportedCommand } from './api.js';
import { openActionSheet } from './sheet.js';
import { state } from './state.js';
import { t } from './i18n.js';

/** Null where the server cannot find similar songs. */
export function songRadioAction(song) {
  if (!state.snapshot.song_radio_supported) return null;
  return {
    label: t('action.songRadio'),
    icon: 'mdi-antenna',
    onSelect: () => sendCommand('play-song-radio', { songId: song.id }),
  };
}

/** Leads to a second sheet with the playlists. Null for a song the media
 * server does not have (a preview, an external source). */
export function addToPlaylistAction(song) {
  if (song.in_library === false) return null;
  return {
    label: t('action.addToPlaylist'),
    icon: 'mdi-playlist-music',
    onSelect: async (stillOpen) => {
      let playlists;
      try {
        playlists = (await fetchPlaylistChoices(song.id)).items;
      } catch (error) {
        window.dispatchEvent(new CustomEvent('beacon-remote-command-failed'));
        throw error;
      }
      if (stillOpen()) openPlaylistPicker(song, playlists);
    },
  };
}

function openPlaylistPicker(song, playlists) {
  openActionSheet(
    [
      {
        label: t('action.createPlaylist'),
        icon: 'mdi-plus',
        // Named after the song, as in the app.
        onSelect: () => sendReportedCommand('playlist-create', { name: song.title, songId: song.id }),
      },
      ...playlists.map((playlist) => ({
        label: playlist.name,
        icon: 'mdi-playlist-music',
        disabled: playlist.other_server !== null,
        note:
          playlist.other_server === null
            ? null
            : t('playlists.otherServer', { server: playlist.other_server }),
        onSelect: () =>
          sendReportedCommand('playlist-add', { playlistId: playlist.id, songId: song.id }),
      })),
    ],
    { title: t('action.addToPlaylist') },
  );
}
