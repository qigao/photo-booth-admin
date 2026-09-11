import type { PhotoReader } from './order-photos.js';

/** Share only unfinished storage reads. Each HTTP caller must still reauthorize after await. */
export function sharePhotoReads(read: PhotoReader): PhotoReader {
  const pending = new Map<string, ReturnType<PhotoReader>>();
  return key => {
    const existing = pending.get(key);
    if (existing) return existing;
    if (pending.size >= 16) return Promise.reject(new Error('Photo reads are busy'));
    const task = Promise.resolve().then(() => read(key)).finally(() => pending.delete(key));
    pending.set(key, task);
    return task;
  };
}
