/** Whether the person has asked their system for less motion. Anything
 * that only moves for show stands still for them. */
export function prefersReducedMotion(): boolean {
  try {
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches
  } catch {
    // No matchMedia (older browser, a test environment): motion as usual.
    return false
  }
}
