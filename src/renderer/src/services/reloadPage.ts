/** On its own so that a test can stand in for it: a window's location cannot
 * be replaced. */
export function reloadPage(): void {
  window.location.reload()
}
