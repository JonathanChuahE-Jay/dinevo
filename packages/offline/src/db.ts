/**
 * Minimal promise wrapper over IndexedDB (no dependency). Stores:
 *  - outbox: operations waiting to be synced, in creation order (autoIncrement key).
 *  - kv: small key/value cache (menu snapshot, tables, local order counter, last shift ...).
 */
const DB_NAME = "ros-pos";
const VERSION = 1;

let dbPromise: Promise<IDBDatabase> | null = null;

export function openDb(): Promise<IDBDatabase> {
  if (dbPromise) return dbPromise;
  dbPromise = new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, VERSION);
    req.onupgradeneeded = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains("outbox")) db.createObjectStore("outbox", { keyPath: "seq", autoIncrement: true });
      if (!db.objectStoreNames.contains("kv")) db.createObjectStore("kv");
    };
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => { dbPromise = null; reject(req.error); };
  });
  return dbPromise;
}

/** Test helper: forget the cached connection and delete the database. */
export async function resetDb(): Promise<void> {
  if (dbPromise) { (await dbPromise).close(); dbPromise = null; }
  await new Promise<void>((res, rej) => { const r = indexedDB.deleteDatabase(DB_NAME); r.onsuccess = () => res(); r.onerror = () => rej(r.error); r.onblocked = () => res(); });
}

export async function tx<T>(store: "outbox" | "kv", mode: IDBTransactionMode, fn: (s: IDBObjectStore) => IDBRequest<T> | void): Promise<T | undefined> {
  const db = await openDb();
  return new Promise((resolve, reject) => {
    const t = db.transaction(store, mode);
    const r = fn(t.objectStore(store));
    t.oncomplete = () => resolve(r ? (r.result as T) : undefined);
    t.onerror = () => reject(t.error);
    t.onabort = () => reject(t.error);
  });
}

export const kv = {
  get: <T>(k: string) => tx<T>("kv", "readonly", (s) => s.get(k) as IDBRequest<T>),
  set: (k: string, v: unknown) => tx("kv", "readwrite", (s) => { s.put(v, k); }),
  del: (k: string) => tx("kv", "readwrite", (s) => { s.delete(k); }),
};
