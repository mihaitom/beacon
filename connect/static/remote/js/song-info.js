// song-info.js — everything the media server holds about one song, the rows
// of the app's own dialog (SongInfoDialog.vue), labelled by the desktop in
// this phone's language.

import { fetchSongInfo } from './api.js';
import { openSheet } from './sheet.js';
import { t } from './i18n.js';

export function openSongInfo(song) {
  const { sheet } = openSheet(song.title);
  sheet.classList.add('song-info');
  const body = document.createElement('div');
  body.className = 'song-info__body';
  body.textContent = t('common.loading');
  sheet.appendChild(body);

  // Not returned: the sheet this was opened from closes right away.
  fetchSongInfo(song.id).then(
    ({ sections }) => {
      body.textContent = '';
      for (const section of sections) {
        const heading = document.createElement('div');
        heading.className = 'eyebrow-label song-info__heading';
        heading.textContent = section.title;
        body.appendChild(heading);
        for (const { label, value } of section.rows) {
          const row = document.createElement('div');
          row.className = 'song-info__row';
          const name = document.createElement('span');
          name.textContent = label;
          const text = document.createElement('span');
          text.textContent = value;
          row.append(name, text);
          body.appendChild(row);
        }
      }
    },
    () => {
      body.textContent = t('songInfo.error');
    },
  );
}
