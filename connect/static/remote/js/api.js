// api.js — talks to /remote/* on the same origin this page was loaded from
// (see routes/remote.py's serve_remote_app — the shell is always served by
// connect itself, so every fetch/EventSource here is same-origin, no CORS).

import { locale, t } from './i18n.js';

const STORAGE_KEY = 'beacon_remote_password';

const LOGIN_ERRORS = {
  401: 'login.wrongCode',
  404: 'login.notEnabled',
  429: 'login.tooManyAttempts',
};

export function getStoredPassword() {
  return localStorage.getItem(STORAGE_KEY);
}

export function setStoredPassword(password) {
  localStorage.setItem(STORAGE_KEY, password);
}

export function clearStoredPassword() {
  localStorage.removeItem(STORAGE_KEY);
}

class UnauthorizedError extends Error {}

async function request(path, options = {}) {
  const password = getStoredPassword();
  const headers = { ...options.headers };
  if (password) headers['X-Remote-Password'] = password;
  if (options.body !== undefined) headers['Content-Type'] = 'application/json';

  const response = await fetch(path, {
    method: options.method || 'GET',
    headers,
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
  });

  if (response.status === 401 || response.status === 404) {
    // 404 here means the feature got disabled server-side (see
    // require_remote_password) — same "no longer connected" outcome as a
    // wrong password from this client's point of view. Dispatched globally
    // rather than left to each call site's own .catch(), since a stale
    // password can surface from any of the several independent API calls
    // views make (fetchSongs, sendCommand, ...), and they should all funnel
    // into the same "go back to login" handling in app.js.
    window.dispatchEvent(new CustomEvent('beacon-remote-unauthorized'));
    throw new UnauthorizedError('Not authorized');
  }
  if (!response.ok) {
    const text = await response.text().catch(() => '');
    throw new Error(`Request failed (${response.status}): ${text}`);
  }
  return response.json();
}

export { UnauthorizedError };

export async function login(pin) {
  const response = await fetch('/remote/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ pin }),
  });
  // By status rather than the server's own wording, which is English.
  if (!response.ok) throw new Error(t(LOGIN_ERRORS[response.status] ?? 'login.failed'));
  const { password } = await response.json();
  setStoredPassword(password);
  return password;
}

/** Resolves only once the renderer has actually applied the command — see
 * routes/remote.py's send_command(). Callers that have somewhere to show
 * the outcome (sheet.js's action sheet) await it; everything else should
 * use fireCommand() below rather than dropping the promise on the floor. */
export function sendCommand(type, payload = {}) {
  return request('/remote/command', { method: 'POST', body: { type, payload } });
}

/** Fire-and-forget counterpart for the many call sites with no UI of their
 * own to report into — a transport button, a volume slider, a queue row.
 * Since sendCommand() started blocking on the renderer's ack it also
 * started *rejecting* (504 when the renderer never answered, 502 when it
 * answered with an error), and calling it bare left those as unhandled
 * promise rejections with the person who tapped seeing nothing at all.
 * Not silent: the banner keeps "that didn't happen" from looking like
 * "Beacon ignored me". */
export function fireCommand(type, payload = {}) {
  sendReportedCommand(type, payload).catch(() => {});
}

/** sendCommand() for a button that waits for the ack to show it is busy:
 * raises the same banner as fireCommand() on a failure, then rejects. */
export function sendReportedCommand(type, payload = {}) {
  return sendCommand(type, payload).catch((error) => {
    // Already handled globally — request() dispatches its own event and
    // app.js sends the user back to the login screen.
    if (!(error instanceof UnauthorizedError)) {
      console.error('[remote] Command failed:', type, error);
      window.dispatchEvent(new CustomEvent('beacon-remote-command-failed'));
    }
    throw error;
  });
}

/** A page of one library half (`songs`, `albums` or `artists`) as the
 * library browses it: in `sort` (null for the order Beacon itself last
 * browsed by), through `filters`, the favourites alone with `favorites`.
 * The answer carries the order's sections, the orders on offer and the
 * filter menu, labelled in this phone's language. */
export function fetchLibrary(view, { sort, favorites, filters, offset, limit }) {
  const params = new URLSearchParams({
    sort: sort?.key ?? '',
    direction: sort?.direction ?? '',
    favorites: favorites ? 'true' : 'false',
    filters: JSON.stringify(filters ?? {}),
    locale,
    offset: String(offset),
    limit: String(limit),
  });
  return request(`/remote/${view}?${params}`);
}

/** Every kind at once for `q`, or with `kind` a page of that one kind's
 * every match. */
export function fetchSearch(q, { kind, offset = 0, limit = 50 } = {}) {
  const params = new URLSearchParams({ q });
  if (kind) {
    params.set('kind', kind);
    params.set('offset', String(offset));
    params.set('limit', String(limit));
  }
  return request(`/remote/search?${params}`);
}

export function fetchArtist(id) {
  return request(`/remote/artists/${encodeURIComponent(id)}`);
}

export function fetchAlbum(id) {
  return request(`/remote/albums/${encodeURIComponent(id)}`);
}

export function fetchHome() {
  return request('/remote/home');
}

export function fetchDiscover() {
  return request('/remote/discover');
}

export function fetchBackdrop(songId) {
  const params = new URLSearchParams({ song: songId });
  return request(`/remote/backdrop?${params}`);
}

export function fetchLyrics(songId) {
  const params = new URLSearchParams({ song: songId });
  return request(`/remote/lyrics?${params}`);
}

export function fetchRediscover() {
  return request('/remote/home/rediscover');
}

/** The moods and themes Home has mixes for; empty without AudioMuse-AI. */
export function fetchSonicHome() {
  return request('/remote/home/sonic');
}

export function fetchSoundsLikeYou() {
  return request('/remote/home/sounds-like-you');
}

export function fetchSongInfo(songId) {
  const params = new URLSearchParams({ song: songId, locale });
  return request(`/remote/song-info?${params}`);
}

export function fetchSongArtists(songId) {
  const params = new URLSearchParams({ song: songId });
  return request(`/remote/song-artists?${params}`);
}

export function fetchLibraryFolders() {
  return request('/remote/library-folders');
}

export function fetchEqualizer() {
  return request('/remote/equalizer');
}

export function fetchLights() {
  return request('/remote/lights');
}

export function fetchLightBridges() {
  return request('/remote/lights/discover', { method: 'POST' });
}

export function pairLights(host) {
  return request('/remote/lights/pair', { method: 'POST', body: { host } });
}

export function updateLights(update) {
  return request('/remote/lights/update', { method: 'POST', body: { update } });
}

export function forgetLights() {
  return request('/remote/lights', { method: 'DELETE' });
}

export function fetchPlaylists() {
  return request('/remote/playlists');
}

/** The playlists a song can go into, as the app's own menu lists them. */
export function fetchPlaylistChoices(songId) {
  const params = new URLSearchParams({ song: songId });
  return request(`/remote/playlist-choices?${params}`);
}

export function fetchPlaylist(id) {
  return request(`/remote/playlists/${encodeURIComponent(id)}`);
}

export function fetchRadioStations() {
  return request('/remote/radio-stations');
}

export function fetchDevices({ rescan = false } = {}) {
  return request(`/remote/devices${rescan ? '?rescan=true' : ''}`);
}

export function fetchDeviceVolume(deviceType, name) {
  const params = new URLSearchParams({ type: deviceType, name });
  return request(`/remote/device-volume?${params}`);
}

/** Peak data for the Now Playing seek bar. `sessionId` comes along in the
 * snapshot (see stores/remoteControl.ts) because the peaks are read off the
 * media server this session is signed in to - the password header alone
 * says who is asking, not whose library to ask about. */
export function fetchWaveform(songId, sessionId) {
  const params = new URLSearchParams({ id: songId });
  if (sessionId) params.set('session', sessionId);
  return request(`/remote/waveform?${params}`);
}

export function fetchInitialState() {
  return request('/remote/state');
}

export function connectEvents(onSnapshot, onConnectionChange) {
  const password = getStoredPassword();
  const source = new EventSource(`/remote/events?password=${encodeURIComponent(password)}`);
  source.onopen = () => onConnectionChange(true);
  source.onerror = () => {
    onConnectionChange(false);
    // Per the EventSource spec, a non-2xx response (401/404 — wrong or
    // stale password, or the feature got disabled) fails the connection
    // outright (readyState -> CLOSED, no automatic retry) rather than
    // scheduling a reconnect like a transient network blip would — that's
    // the one case worth bouncing back to the login screen for.
    if (source.readyState === EventSource.CLOSED) {
      window.dispatchEvent(new CustomEvent('beacon-remote-unauthorized'));
    }
  };
  source.onmessage = (event) => {
    try {
      onSnapshot(JSON.parse(event.data));
    } catch {
      // heartbeat comments never reach onmessage; ignore anything else malformed
    }
  };
  return source;
}
