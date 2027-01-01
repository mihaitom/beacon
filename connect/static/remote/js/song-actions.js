// song-actions.js — the sheet entries the song lists, the queue and Now
// Playing share, the same ones the app's own sheet has on a phone
// (MobileSongActionSheet.vue). Each is null where it has nothing to offer.

import {
  fetchPlaylistChoices,
  fetchSongArtists,
  sendCommand,
  sendReportedCommand,
} from './api.js';
import { openArtwork } from './artwork.js';
import { favoriteAction } from './favorite.js';
import { navigate } from './router.js';
import { openActionSheet } from './sheet.js';
import { openSongInfo } from './song-info.js';
import { state } from './state.js';
import { t } from './i18n.js';

/** False for a preview or a song from an external source, which the media
 * server knows nothing of. */
function inLibrary(song) {
  return song.in_library !== false;
}

/** The linked media server a song is on, '' for the main one - the app's
 * services/serverIds.ts. */
function serverOf(id) {
  return id.startsWith('srv:') ? id.split(':')[1] : '';
}

/** The app's canPathTo(): AudioMuse-AI answers, and something else from the
 * same server's library is playing. */
function canPathTo(song) {
  const { audiomuse, current_song: current, radio } = state.snapshot;
  if (!audiomuse || !current || radio || current.id === song.id) return false;
  return inLibrary(song) && inLibrary(current) && serverOf(current.id) === serverOf(song.id);
}

/** What plays on from a song: the radios, and the path from the one playing. */
export function radioActions(song) {
  if (!inLibrary(song)) return [];
  const { audiomuse, song_radio_supported: songRadio } = state.snapshot;
  return [
    songRadio && {
      label: t('action.songRadio'),
      icon: 'mdi-radio-tower',
      onSelect: () => sendReportedCommand('play-song-radio', { songId: song.id }),
    },
    audiomuse && {
      label: t('action.discoveryRadio'),
      icon: 'mdi-compass-outline',
      onSelect: () => sendReportedCommand('play-discovery-radio', { songId: song.id }),
    },
    canPathTo(song) && {
      label: t('action.pathTo'),
      icon: 'mdi-map-marker-path',
      onSelect: () => sendReportedCommand('queue-path-to', { songId: song.id }),
    },
  ].filter(Boolean);
}

/** For a song in the queue or on Now Playing, which has no page around it
 * that shows its album, artist and cover. */
export function currentSongActions(song) {
  return [
    ...radioActions(song),
    favoriteAction(song),
    addToPlaylistAction(song),
    song.album_id && {
      label: t('action.goToAlbum'),
      icon: 'mdi-album',
      onSelect: () => navigate(`/albums/${encodeURIComponent(song.album_id)}`),
    },
    goToArtistAction(song),
    song.cover_art_url && {
      label: t('action.showArtwork'),
      icon: 'mdi-image-outline',
      onSelect: () => openArtwork(song),
    },
    inLibrary(song) && {
      label: t('action.songInfo'),
      icon: 'mdi-information-outline',
      onSelect: () => openSongInfo(song),
    },
  ].filter(Boolean);
}

export function goToArtistAction(song) {
  if (!song.artist_id) return null;
  const goTo = (id) => navigate(`/artists/${encodeURIComponent(id)}`);
  return {
    label: t('action.goToArtist'),
    icon: 'mdi-account-music',
    onSelect: async (stillOpen) => {
      // A song can credit several; the desktop knows who has a page.
      const artists = await fetchSongArtists(song.id).then(
        ({ items }) => items,
        () => [],
      );
      if (!stillOpen()) return;
      if (artists.length < 2) {
        goTo(artists[0]?.id ?? song.artist_id);
        return;
      }
      openActionSheet(
        artists.map(({ id, name }) => ({
          label: name,
          icon: 'mdi-account-music',
          onSelect: () => goTo(id),
        })),
        { title: t('action.goToArtist') },
      );
    },
  };
}

/** Leads to a second sheet with the playlists. */
export function addToPlaylistAction(song) {
  if (!inLibrary(song)) return null;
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

/** The app's MixInItems.vue: `target` is a song's `songId`, or its `index` in
 * the queue. */
export function mixInActions(target) {
  const { mix_in: kinds, fading_in: fading, queue_locked_indexes: locked = [] } = state.snapshot;
  const inQueue = target.index !== undefined;
  const ready = (way) => {
    if (way.ready || !inQueue || fading) return way.ready;
    // Settled on its next song already, the mix still takes that one, and a
    // computer's own player any.
    return way.wait === 'now' || target.index === locked[0];
  };
  return (kinds ?? []).map((way) => ({
    label: t(`action.mixIn.${way.kind}`),
    note: [
      t(`action.mixIn.wait.${way.wait}`),
      ...(way.kind === 'beatmix' ? [t('action.mixIn.beatmixNote')] : []),
    ].join('. '),
    icon: way.kind === 'beatmix' ? 'mdi-metronome' : 'mdi-vector-intersection',
    disabled: !ready(way) || (inQueue && target.index === state.snapshot.queue_index),
    onSelect: () => sendCommand('mix-in', { ...target, kind: way.kind }),
  }));
}
