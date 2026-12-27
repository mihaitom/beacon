// sheet.js — bottom action sheet used for per-song actions (Play, Play
// Next, Add to Queue, Start Song Radio).
//
// Each action's onSelect() is treated as awaitable — sendCommand() (api.js)
// now blocks on connect's /remote/command until the renderer has actually
// applied it, instead of resolving as soon as it's sent. Without waiting
// here too, the sheet would close (and the tapped icon go back to normal)
// before the command had actually landed, which is exactly the "did my tap
// register?" ambiguity that blocking send was meant to fix in the first
// place — a user unsure whether a tap took effect has every reason to tap
// again, doubling up a queue-add.

import { lockScroll } from './scroll-lock.js';

/** An empty sheet over the page, closed by a tap beside it. */
export function openSheet(title) {
  const backdrop = document.createElement('div');
  backdrop.className = 'sheet-backdrop';

  const sheet = document.createElement('div');
  sheet.className = 'sheet';
  sheet.dataset.scrolls = '';

  const unlockScroll = lockScroll();

  function close() {
    unlockScroll();
    backdrop.remove();
    sheet.remove();
  }

  if (title) {
    const heading = document.createElement('div');
    heading.className = 'sheet-title';
    heading.textContent = title;
    sheet.appendChild(heading);
  }

  backdrop.addEventListener('click', close);
  document.body.appendChild(backdrop);
  document.body.appendChild(sheet);
  return { sheet, close };
}

/** An action's `note` is a second line, saying why it is disabled. Its
 * onSelect() is handed a function telling whether this sheet is still open,
 * for one that leads to another sheet. */
export function openActionSheet(actions, { title, note } = {}) {
  const { sheet, close } = openSheet(title);
  if (note) {
    const line = document.createElement('div');
    line.className = 'sheet-note sheet-note--below-title';
    line.textContent = note;
    sheet.appendChild(line);
  }

  // Only one action can be in flight at a time — every button (not just the
  // tapped one) is disabled for the duration, both to stop a second action
  // firing before the first has landed and because the sheet has only one
  // outcome (close) to show once something succeeds.
  let pending = false;

  for (const action of actions) {
    const btn = document.createElement('button');
    // Shown but not offered, so the list keeps its shape from song to song.
    if (action.disabled) {
      btn.disabled = true;
      btn.dataset.unavailable = 'true';
    }
    const icon = action.icon ? document.createElement('i') : null;
    if (icon) {
      icon.className = `mdi ${action.icon} sheet-icon`;
      btn.appendChild(icon);
    }
    if (action.note) {
      const text = document.createElement('span');
      const note = document.createElement('span');
      note.className = 'sheet-note';
      note.textContent = action.note;
      text.append(action.label, note);
      btn.appendChild(text);
    } else {
      btn.appendChild(document.createTextNode(action.label));
    }

    btn.addEventListener('click', () => {
      if (pending) return;
      pending = true;
      if (icon) icon.className = 'mdi mdi-loading mdi-spin sheet-icon';
      for (const b of sheet.querySelectorAll('button')) b.disabled = true;

      Promise.resolve(action.onSelect(() => sheet.isConnected)).then(close, (error) => {
        console.error('[remote] Action failed:', error);
        pending = false;
        if (icon) icon.className = `mdi ${action.icon} sheet-icon`;
        for (const b of sheet.querySelectorAll('button')) b.disabled = b.dataset.unavailable === 'true';
      });
    });
    sheet.appendChild(btn);
  }
}
