/** How long after the last scroll event the page still counts as moving:
 * longer than the gap between two of them on a slow device. */
const STILL_AFTER_MS = 150

let lastScroll = -Infinity

// Captured, since a scroll event does not bubble and pages scroll in boxes
// of their own too.
document.addEventListener('scroll', () => (lastScroll = performance.now()), {
  capture: true,
  passive: true,
})

/** Whether anything on the page is being scrolled, for what can be left out
 * while it is. */
export function isScrolling(): boolean {
  return performance.now() - lastScroll < STILL_AFTER_MS
}
