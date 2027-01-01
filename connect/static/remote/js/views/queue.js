import { fireCommand, sendCommand, sendReportedCommand } from '../api.js';
import { registerRoute } from '../router.js';
import { state, subscribe } from '../state.js';
import { createArt } from '../art.js';
import { openActionSheet } from '../sheet.js';
import { onLongPress } from '../long-press.js';
import { currentSongActions, mixInActions } from '../song-actions.js';
import { t } from '../i18n.js';

// Pointer-based drag-to-reorder (works for touch and mouse alike, unlike
// HTML5 drag-and-drop which touch browsers don't fire reliably) — a row
// held still lifts and moving it then drags it (see long-press.js; a finger
// that moves straight away scrolls), a line marks where the song would
// land, and the final
// position is sent as one queue-reorder command on release. The rows
// themselves stay put until then: the window below is rebuilt while a drag
// scrolls the list, which a row moved by hand would not survive.
//
// Windowed rendering: only the rows currently scrolled into view (plus a
// small overscan buffer) ever exist in the DOM. A queue this small usually
// doesn't matter, but a big self-hosted library can produce queues in the
// tens of thousands of tracks, and unconditionally rendering all of them
// (plus, while dragging, re-walking every one of those rows on every single
// pointermove) is enough to freeze the page outright. The rest of the list
// above/below what's rendered is represented by two spacer elements sized
// to hold its place, so the scrollbar and scroll position behave exactly
// as if every row were really there.
const OVERSCAN = 6;
// The load button's label for each state - why it is greyed out, where it is.
const LOAD_TITLES = {
  ready: 'queue.serverLoad',
  current: 'queue.serverLoadCurrent',
  empty: 'queue.serverLoadEmpty',
};
// Matches .row's CSS (48px art + 6px*2 padding + 1px border, and its own
// 60px min-height) — only used to size the very first render, before
// renderWindow() below measures an actual row and corrects it.
const FALLBACK_ROW_HEIGHT = 61;
// Dragging within this far of the list's top or bottom edge scrolls it,
// faster the closer to the edge - the web app's services/edgeScroll.ts.
const EDGE_SCROLL_ZONE_PX = 64;
const EDGE_SCROLL_MAX_PX_PER_S = 1400;

export function renderQueue(root) {
  root.innerHTML = `
    <div class="view-head">
      <h1 class="view-title">${t('queue.title')}</h1>
      <button type="button" class="row-action hidden" id="queue-save"><i class="mdi mdi-cloud-upload-outline"></i></button>
      <button type="button" class="row-action hidden" id="queue-load"><i class="mdi mdi-cloud-download-outline"></i></button>
      <button type="button" class="row-action hidden" id="queue-clear" title="${t('queue.clear')}"
              aria-label="${t('queue.clear')}"><i class="mdi mdi-notification-clear-all"></i></button>
    </div>
    <div class="list" id="queue-list"></div>
    <div class="queue-repeat-note hidden" id="queue-repeats">
      <i class="mdi mdi-repeat"></i><span>${t('queue.repeatsFromStart')}</span>
    </div>`;
  const saveBtn = root.querySelector('#queue-save');
  const loadBtn = root.querySelector('#queue-load');
  const clearBtn = root.querySelector('#queue-clear');
  const repeats = root.querySelector('#queue-repeats');
  // Which of the two is under way: both wait for the media server.
  let serverQueueBusy = false;
  const list = root.querySelector('#queue-list');

  const topSpacer = document.createElement('div');
  topSpacer.className = 'list-spacer';
  const bottomSpacer = document.createElement('div');
  bottomSpacer.className = 'list-spacer';
  list.append(topSpacer, bottomSpacer);

  let localQueue = [];
  // Where the queue stands, and the song heard - another one while the
  // picked song waits to fade in.
  let currentIndex = -1;
  let heardIndex = -1;
  // The songs the mix has settled on after the current one, in order.
  let lockedIndexes = [];
  // dragFrom is the song being moved, overIndex/overHalf which side of
  // which row it would land on; dragY is where the finger last was, since
  // a finger held still at the edge keeps scrolling without moving.
  let dragFrom = null;
  let overIndex = null;
  let overHalf = null;
  let dragY = 0;
  let edgeFrame = 0;
  let edgeLastTick = 0;
  // The row the drag started on - see startDrag. An event that still
  // bubbles reaches it and window both, hence the WeakSet.
  let dragHandle = null;
  const handledEvents = new WeakSet();
  let rowHeight = null;
  // Content key for the currently *rendered window* only, not the whole
  // queue — rebuilding is skipped unless something in view actually
  // changed. Snapshot ticks land several times a second while playing, and
  // hashing the full queue on every one of those would just move the O(n)
  // cost from "rendering" to "deciding whether to render", which for a
  // 30k+ item queue is exactly as bad.
  let lastWindowKey = null;
  let scrollFrame = null;

  function computeRange() {
    const height = rowHeight ?? FALLBACK_ROW_HEIGHT;
    const viewportRows = Math.ceil(root.clientHeight / height);
    const firstVisible = Math.floor(root.scrollTop / height);
    const start = Math.max(0, firstVisible - OVERSCAN);
    const end = Math.min(localQueue.length, firstVisible + viewportRows + OVERSCAN);
    return { start, end };
  }

  function buildRow(song, index) {
    const row = document.createElement('div');
    row.className = 'row' + (index === heardIndex ? ' playing' : '');
    applyDragClasses(row, index);
    row.dataset.index = String(index);

    // See song-row.js: a missing cover gets the app's own placeholder
    // rather than an empty square.
    row.appendChild(createArt(song.cover_art_url, 'mdi-album'));

    const main = document.createElement('div');
    main.className = 'row-main';
    main.addEventListener('click', () => fireCommand('queue-jump', { index }));
    // On the whole row, the way a right click works anywhere on it.
    onLongPress(row, () => openQueueActions(song, index), {
      enabled: () => !lockedIndexes.includes(index),
      onLift: (lifted) => row.classList.toggle('lifted', lifted),
      onDrag: (event) => startDrag(event, index),
    });
    main.innerHTML = `<div class="row-title">${escapeHtml(song.title)}</div><div class="row-subtitle">${escapeHtml(song.artist || '')}</div>`;
    row.appendChild(main);

    const removeBtn = document.createElement('button');
    removeBtn.className = 'row-action';
    removeBtn.innerHTML = '<i class="mdi mdi-close"></i>';
    removeBtn.disabled = index === currentIndex || lockedIndexes.includes(index);
    removeBtn.addEventListener('click', (event) => {
      event.stopPropagation();
      fireCommand('queue-remove', { index });
    });
    row.appendChild(removeBtn);
    if (lockedIndexes.includes(index)) {
      const lock = document.createElement('i');
      lock.className = 'mdi mdi-lock-outline queue-lock';
      lock.title = t('queue.nextLocked');
      row.appendChild(lock);
    }

    return row;
  }

  function renderWindow() {
    if (!localQueue.length) {
      topSpacer.style.height = '0';
      bottomSpacer.style.height = '0';
      list.querySelectorAll('.row, .empty-state').forEach((el) => el.remove());
      list.insertBefore(Object.assign(document.createElement('div'), {
        className: 'empty-state',
        textContent: t('queue.empty'),
      }), bottomSpacer);
      lastWindowKey = null;
      return;
    }

    const { start, end } = computeRange();
    const key = `${start}-${end}|${localQueue
      .slice(start, end)
      .map((t) => t.id)
      .join(',')}|${currentIndex}|${heardIndex}|${lockedIndexes}`;
    if (key === lastWindowKey) return;
    lastWindowKey = key;

    list.querySelectorAll('.row, .empty-state').forEach((el) => el.remove());
    const fragment = document.createDocumentFragment();
    for (let i = start; i < end; i++) fragment.appendChild(buildRow(localQueue[i], i));
    list.insertBefore(fragment, bottomSpacer);

    topSpacer.style.height = `${start * (rowHeight ?? FALLBACK_ROW_HEIGHT)}px`;
    bottomSpacer.style.height = `${(localQueue.length - end) * (rowHeight ?? FALLBACK_ROW_HEIGHT)}px`;

    // First real paint: measure an actual row instead of trusting the CSS-
    // derived fallback forever (font-size accessibility settings, etc. can
    // all shift it). If the measured height meaningfully disagrees with
    // what we used to pick the range, redo it once with the real number —
    // this still happens before the browser paints, so there's no flicker.
    if (rowHeight === null) {
      const firstRow = list.querySelector('.row');
      if (firstRow) {
        const measured = firstRow.getBoundingClientRect().height;
        if (measured > 0) {
          const previous = rowHeight ?? FALLBACK_ROW_HEIGHT;
          rowHeight = measured;
          if (Math.abs(measured - previous) > 1) {
            lastWindowKey = null;
            renderWindow();
          }
        }
      }
    }
  }

  /** What the app's own queue offers on a phone. */
  function openQueueActions(song, index) {
    if (dragFrom !== null) return;
    const isCurrent = index === currentIndex;
    const fixed = isCurrent || lockedIndexes.includes(index);
    // The songs a repeating queue starts over with: its end is in front of them.
    const lockedAtStart = (lockedIndexes.at(-1) ?? currentIndex) < currentIndex;
    openActionSheet(
      [
        {
          label: t('action.play'),
          icon: 'mdi-play',
          disabled: index === heardIndex,
          onSelect: () => sendCommand('queue-jump', { index }),
        },
        ...mixInActions({ index }),
        {
          label: t(lockedIndexes.length ? 'queue.moveAfterNext' : 'action.playNext'),
          icon: 'mdi-skip-next-outline',
          disabled: fixed || index === (lockedIndexes.at(-1) ?? currentIndex) + 1,
          onSelect: () => sendCommand('queue-move', { index, where: 'next' }),
        },
        {
          label: t('action.moveToEnd'),
          icon: 'mdi-arrow-collapse-down',
          disabled: fixed || lockedAtStart || index === localQueue.length - 1,
          onSelect: () => sendCommand('queue-move', { index, where: 'end' }),
        },
        {
          label: t('action.removeFromQueue'),
          icon: 'mdi-playlist-remove',
          disabled: fixed,
          onSelect: () => sendCommand('queue-remove', { index }),
        },
        ...currentSongActions(song),
      ],
      { title: song.title, note: lockedIndexes.includes(index) ? t('queue.nextLocked') : null },
    );
  }

  function applyDragClasses(row, index) {
    const dragging = index === dragFrom;
    row.classList.toggle('dragging', dragging);
    // Not on the dragged row itself: dropping it next to itself moves nothing.
    const target = !dragging && index === overIndex;
    row.classList.toggle('drop-before', target && overHalf === 'before');
    row.classList.toggle('drop-after', target && overHalf === 'after');
  }

  function paintDragState() {
    for (const row of list.querySelectorAll('.row')) {
      applyDragClasses(row, Number(row.dataset.index));
    }
  }

  function startDrag(event, index) {
    // The page itself is held still by long-press.js's touchmove block.
    event.preventDefault();
    dragFrom = index;
    overIndex = index;
    overHalf = 'before';
    dragY = event.clientY;
    paintDragState();
    // On window rather than the row: the row is rebuilt as the list
    // scrolls, and its listeners and pointer capture would go with it. On
    // the row as well, since WebKit keeps sending a touch's pointer
    // events to the node it started on even once it is detached - where
    // they no longer bubble to window.
    dragHandle = event.currentTarget;
    for (const target of [window, dragHandle]) {
      target.addEventListener('pointermove', onPointerMove);
      target.addEventListener('pointerup', onPointerUp);
      target.addEventListener('pointercancel', onPointerUp);
    }
    edgeLastTick = performance.now();
    edgeFrame = requestAnimationFrame(edgeScrollTick);
  }

  function trackRowUnder(y) {
    for (const row of list.querySelectorAll('.row')) {
      const rect = row.getBoundingClientRect();
      if (y < rect.top || y > rect.bottom) continue;
      overIndex = Number(row.dataset.index);
      overHalf = y > rect.top + rect.height / 2 ? 'after' : 'before';
      paintDragState();
      return;
    }
  }

  function firstSighting(event) {
    if (handledEvents.has(event)) return false;
    handledEvents.add(event);
    return true;
  }

  function onPointerMove(event) {
    if (dragFrom === null || !firstSighting(event)) return;
    dragY = event.clientY;
    trackRowUnder(dragY);
  }

  function edgeScrollTick(now) {
    const dt = Math.min(now - edgeLastTick, 50) / 1000;
    edgeLastTick = now;
    const rect = root.getBoundingClientRect();
    const intoTop = rect.top + EDGE_SCROLL_ZONE_PX - dragY;
    const intoBottom = dragY - (rect.bottom - EDGE_SCROLL_ZONE_PX);
    const depth = Math.max(intoTop, intoBottom);
    if (depth > 0) {
      // Squared, so the edge of the zone creeps and the very edge races.
      const share = Math.min(depth / EDGE_SCROLL_ZONE_PX, 1) ** 2;
      const step = share * EDGE_SCROLL_MAX_PX_PER_S * dt;
      const before = root.scrollTop;
      root.scrollTop += intoTop > 0 ? -step : step;
      if (root.scrollTop !== before) {
        // Synchronously, not on the next scroll event: the row under the
        // finger has to exist before it can be hit-tested.
        renderWindow();
        trackRowUnder(dragY);
      }
    }
    edgeFrame = requestAnimationFrame(edgeScrollTick);
  }

  function stopDrag() {
    for (const target of [window, dragHandle]) {
      target?.removeEventListener('pointermove', onPointerMove);
      target?.removeEventListener('pointerup', onPointerUp);
      target?.removeEventListener('pointercancel', onPointerUp);
    }
    dragHandle = null;
    cancelAnimationFrame(edgeFrame);
    edgeFrame = 0;
  }

  function onPointerUp(event) {
    if (!firstSighting(event)) return;
    stopDrag();
    if (dragFrom === null) return;
    // Same original-index -> post-removal-index conversion as the web
    // app's MobileQueueView.vue.
    const insertBefore = overHalf === 'after' ? overIndex + 1 : overIndex;
    const to = insertBefore > dragFrom ? insertBefore - 1 : insertBefore;
    const from = dragFrom;
    dragFrom = null;
    overIndex = null;
    overHalf = null;
    if (to !== from) {
      fireCommand('queue-reorder', { from, to });
      // Shown moved right away; the next snapshot (a fraction of a second
      // away) carries the confirmed order and reconciles it through the
      // normal render(s) path.
      localQueue = [...localQueue];
      localQueue.splice(to, 0, ...localQueue.splice(from, 1));
      const moved = (index) => {
        if (index === from) return to;
        if (from < index && to >= index) return index - 1;
        if (from > index && to <= index) return index + 1;
        return index;
      };
      currentIndex = moved(currentIndex);
      heardIndex = moved(heardIndex);
    }
    lastWindowKey = null;
    renderWindow();
  }

  root.addEventListener('scroll', () => {
    if (scrollFrame) return;
    scrollFrame = requestAnimationFrame(() => {
      scrollFrame = null;
      renderWindow();
    });
  });

  function render(s) {
    if (dragFrom !== null) return; // don't fight an in-progress drag
    localQueue = s.snapshot.queue || [];
    heardIndex = s.snapshot.queue_index;
    // An older app only says the one.
    currentIndex = s.snapshot.queue_position ?? heardIndex;
    lockedIndexes = s.snapshot.queue_locked_indexes ?? [];
    renderToolbar(s.snapshot);
    renderWindow();
  }

  function renderToolbar(snapshot) {
    const server = snapshot.server_queue;
    clearBtn.classList.toggle('hidden', localQueue.length < 2);
    repeats.classList.toggle(
      'hidden',
      !localQueue.length || snapshot.repeat !== 'all' || Boolean(snapshot.radio),
    );
    saveBtn.classList.toggle('hidden', !server);
    loadBtn.classList.toggle('hidden', !server);
    if (!server) return;
    saveBtn.disabled = serverQueueBusy || !server.can_save;
    loadBtn.disabled = serverQueueBusy || server.load !== 'ready';
    label(saveBtn, server.songs_elsewhere ? 'queue.serverSaveElsewhere' : 'queue.serverSave');
    label(loadBtn, LOAD_TITLES[server.load] ?? LOAD_TITLES.ready);
  }

  function label(button, key) {
    const text = t(key);
    if (button.title === text) return;
    button.title = text;
    button.setAttribute('aria-label', text);
  }

  function runServerQueue(button, command) {
    const icon = button.querySelector('i');
    const idle = icon.className;
    serverQueueBusy = true;
    icon.className = 'mdi mdi-loading mdi-spin';
    renderToolbar(state.snapshot);
    sendReportedCommand(command)
      .catch(() => {})
      .finally(() => {
        serverQueueBusy = false;
        icon.className = idle;
        renderToolbar(state.snapshot);
      });
  }

  saveBtn.addEventListener('click', () => runServerQueue(saveBtn, 'server-queue-save'));
  loadBtn.addEventListener('click', () => runServerQueue(loadBtn, 'server-queue-load'));
  clearBtn.addEventListener('click', () => fireCommand('queue-clear'));

  const unsubscribe = subscribe(render);
  render(state);
  // Another device may have saved since; nobody asked, so a failure is silent.
  if (state.snapshot.server_queue) sendCommand('server-queue-refresh').catch(() => {});

  return () => {
    unsubscribe();
    stopDrag();
    if (scrollFrame) cancelAnimationFrame(scrollFrame);
  };
}

registerRoute('/queue', renderQueue);

function escapeHtml(text) {
  const div = document.createElement('div');
  div.textContent = text;
  return div.innerHTML;
}
