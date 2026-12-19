/** One IndexedDB object store, opened lazily and used without ever throwing.
 *
 * Every persistent cache in the app is a convenience, never a correctness
 * requirement: a browser in private mode, with site data blocked or with
 * another tab holding an older version open simply goes without. So opening
 * resolves to null instead of failing, a failure is remembered for as long
 * as the page lives (none of its reasons go away sooner), and every request
 * resolves to null when anything goes wrong. */

export interface IdbStoreOptions {
  dbName: string
  version: number
  store: string
  /** Index records by `savedAt`, for stores that evict oldest-first. */
  savedAtIndex?: boolean
}

export class IdbStore {
  readonly name: string
  private readonly options: IdbStoreOptions
  private database: Promise<IDBDatabase | null> | null = null

  constructor(options: IdbStoreOptions) {
    this.options = options
    this.name = options.store
  }

  /** The open database, or null if this browser won't give us one. */
  open(): Promise<IDBDatabase | null> {
    if (this.database) return this.database
    const { dbName, version, store, savedAtIndex } = this.options
    this.database = new Promise<IDBDatabase | null>((resolve) => {
      try {
        if (typeof indexedDB === 'undefined') {
          resolve(null)
          return
        }
        const request = indexedDB.open(dbName, version)
        request.onupgradeneeded = () => {
          const db = request.result
          if (db.objectStoreNames.contains(store)) return
          const created = db.createObjectStore(store, { keyPath: 'key' })
          if (savedAtIndex) created.createIndex('savedAt', 'savedAt')
        }
        request.onsuccess = () => resolve(request.result)
        request.onerror = () => resolve(null)
        // Rather than wait for the other tab, this one goes without.
        request.onblocked = () => resolve(null)
      } catch {
        resolve(null)
      }
    })
    return this.database
  }

  /** Runs one request inside its own transaction; null for anything that
   * goes wrong. */
  run<T>(
    db: IDBDatabase,
    mode: IDBTransactionMode,
    work: (store: IDBObjectStore) => IDBRequest<T>,
  ): Promise<T | null> {
    return new Promise<T | null>((resolve) => {
      try {
        const transaction = db.transaction(this.name, mode)
        const request = work(transaction.objectStore(this.name))
        request.onsuccess = () => resolve(request.result)
        request.onerror = () => resolve(null)
        transaction.onabort = () => resolve(null)
        transaction.onerror = () => resolve(null)
      } catch {
        resolve(null)
      }
    })
  }

  /** Runs `work` over one readwrite transaction and resolves when it is
   * done, whatever the outcome. For walks and bulk writes that are not a
   * single request. */
  transact(db: IDBDatabase, work: (store: IDBObjectStore) => void): Promise<void> {
    return new Promise<void>((resolve) => {
      try {
        const transaction = db.transaction(this.name, 'readwrite')
        work(transaction.objectStore(this.name))
        transaction.oncomplete = () => resolve()
        transaction.onabort = () => resolve()
        transaction.onerror = () => resolve()
      } catch {
        resolve()
      }
    })
  }

  /** Keeps the newest records that fit in `budget` bytes and deletes the
   * rest. Needs the savedAt index and a `bytes` field on every record.
   *
   * Walks newest first, adding up what it keeps: the moment the budget is
   * used up, everything older goes. One pass, no need to total the store
   * first. Reading values is cheap even for images, since a Blob read out
   * of IndexedDB is a handle rather than its contents. */
  trimToBudget(db: IDBDatabase, budget: number): Promise<void> {
    return this.transact(db, (store) => {
      const request = store.index('savedAt').openCursor(null, 'prev')
      let kept = 0
      let full = false
      request.onsuccess = () => {
        const cursor = request.result
        if (!cursor) return
        const bytes = (cursor.value as { bytes?: number } | undefined)?.bytes ?? 0
        if (full || kept + bytes > budget) {
          full = true
          cursor.delete()
        } else {
          kept += bytes
        }
        cursor.continue()
      }
    })
  }

  /** Closes the database and forgets it, so the next open() starts fresh.
   * For tests: the open handle otherwise outlives any one of them. */
  async close(): Promise<void> {
    const db = await this.open()
    db?.close()
    this.database = null
  }
}
