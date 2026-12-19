import type { App } from 'vue'
import type { Pinia, StateTree, Store } from 'pinia'
import type { Router } from 'vue-router'

/** Development builds only: a handle on the running app for
 * scripts/dev-inspect.mjs, so a live session can be inspected without
 * digging through Vue's internals. `store('playback')` is the store itself,
 * reactive, with its actions. */
export interface BeaconDevHandle {
  app: App
  router: Router
  store(id: string): Store<string, StateTree> | undefined
  stores(): string[]
}

declare global {
  interface Window {
    __beacon?: BeaconDevHandle
  }
}

export function installDevHandle(app: App, pinia: Pinia, router: Router): void {
  // `_s` is Pinia's registry of the stores created so far - private, but
  // stable, and the only way to reach a store by its id from outside.
  const registry = (pinia as unknown as { _s: Map<string, Store<string, StateTree>> })._s
  window.__beacon = {
    app,
    router,
    store: (id) => registry.get(id),
    stores: () => [...registry.keys()],
  }
}
