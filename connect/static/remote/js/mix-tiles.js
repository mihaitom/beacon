// mix-tiles.js — Home's AudioMuse-AI mixes, a tile per mood and per lyric
// theme. The app's MixTiles.vue.

import { sendReportedCommand } from './api.js';
import { t } from './i18n.js';

// One this list does not know has no label to show and is left out.
const TILES = {
  'mood:happy': ['mdi-white-balance-sunny', () => t('home.moodHappy')],
  'mood:relaxed': ['mdi-leaf', () => t('home.moodRelaxed')],
  'mood:party': ['mdi-party-popper', () => t('home.moodParty')],
  'mood:danceable': ['mdi-music-note-eighth', () => t('home.moodDanceable')],
  'mood:sad': ['mdi-weather-rainy', () => t('home.moodSad')],
  'mood:aggressive': ['mdi-lightning-bolt', () => t('home.moodAggressive')],
  'theme:onTheRoad': ['mdi-road-variant', () => t('home.themeOnTheRoad')],
  'theme:city': ['mdi-city-variant-outline', () => t('home.themeCity')],
  'theme:nature': ['mdi-pine-tree', () => t('home.themeNature')],
  'theme:inLove': ['mdi-heart', () => t('home.themeInLove')],
  'theme:heartbreak': ['mdi-heart-broken', () => t('home.themeHeartbreak')],
  'theme:lookingBack': ['mdi-history', () => t('home.themeLookingBack')],
};

export function renderMixTiles({ moods, themes }) {
  const grid = document.createElement('div');
  grid.className = 'mix-tiles';
  const items = [
    ...moods.map((item) => ({ kind: 'mood', item })),
    ...themes.map((item) => ({ kind: 'theme', item })),
  ];
  for (const { kind, item } of items) {
    const key = `${kind}:${item}`;
    if (!TILES[key]) continue;
    const [icon, label] = TILES[key];
    const tile = document.createElement('button');
    tile.type = 'button';
    tile.className = `mix-tile mix-tile--${kind}-${item}`;
    tile.dataset.mix = key;
    tile.innerHTML = `<i class="mdi ${icon} mix-tile__art"></i><span class="mix-tile__label"></span><i class="mdi mix-tile__state"></i>`;
    tile.querySelector('.mix-tile__label').textContent = label();
    tile.addEventListener('click', () => {
      // One mix at a time: a second tap would start another over it.
      if (grid.dataset.loading) return;
      grid.dataset.loading = key;
      tile.classList.add('mix-tile--loading');
      sendReportedCommand('play-home-mix', { kind, item })
        .catch(() => {})
        .finally(() => {
          delete grid.dataset.loading;
          tile.classList.remove('mix-tile--loading');
        });
    });
    grid.appendChild(tile);
  }
  return grid;
}

/** Lights the tile what plays was started from. Runs on every snapshot, so
 * it only touches what changed. */
export function paintMixTiles(root, snapshot) {
  for (const tile of root.querySelectorAll('.mix-tile')) {
    tile.classList.toggle('mix-tile--playing', tile.dataset.mix === snapshot.home_mix);
  }
}
