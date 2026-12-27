// artwork.js — a song's cover across the whole screen, closed by a tap. The
// app's ArtworkLightbox.vue.

import { setArt } from './art.js';
import { lockScroll } from './scroll-lock.js';
import { t } from './i18n.js';

/** Sharp on a phone's screen; the lists' covers are a quarter of it. */
const SIZE = 1200;

export function openArtwork(song) {
  const overlay = document.createElement('button');
  overlay.type = 'button';
  overlay.className = 'artwork-overlay';
  overlay.setAttribute('aria-label', t('common.close'));
  setArt(overlay, `${song.cover_art_url}&size=${SIZE}`, 'mdi-album');
  const unlockScroll = lockScroll();
  overlay.addEventListener('click', () => {
    unlockScroll();
    overlay.remove();
  });
  document.body.appendChild(overlay);
}
