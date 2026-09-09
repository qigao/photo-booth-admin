import type { PlatformStore } from '../store.js';
import { RegistryError } from './types.js';

interface AddressResult { label: string; latitude: number; longitude: number; }
export class Geocoder {
  private readonly cache = new Map<string, { expires: number; results: AddressResult[] }>();
  private busy = false;
  constructor(private readonly store: PlatformStore, private readonly endpoint = process.env.FRAME_GEOCODER_URL || 'https://photon.komoot.io/api/') {}

  async search(value: unknown): Promise<AddressResult[]> {
    if (typeof value !== 'string' || value.trim().length < 2 || value.length > 250) throw new RegistryError(422, 'Enter an address of 2–250 characters');
    const query = value.trim();
    const cached = this.cache.get(query);
    if (cached && cached.expires > Date.now()) return cached.results;
    if (this.busy || !this.store.consumeLimit('geocoder:application', 1, 1100)) throw new RegistryError(429, 'Please wait a second before another address search');
    this.busy = true;
    try {
      const url = new URL(this.endpoint);
      if (url.protocol !== 'https:' && !(url.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname))) throw new Error('Invalid provider URL');
      url.searchParams.set('q', query); url.searchParams.set('limit', '5');
      const response = await fetch(url, { signal: AbortSignal.timeout(6000), redirect: 'error', headers: { 'User-Agent': 'FrameAdmin/1.0 (+https://github.com/qigao/photo-booth-admin)', Accept: 'application/json' } });
      if (!response.ok || !response.body) throw new Error('Provider unavailable');
      const reader = response.body.getReader();
      const chunks: Uint8Array[] = []; let length = 0;
      try {
        for (;;) {
          const part = await reader.read(); if (part.done) break;
          length += part.value.length;
          if (length > 65536) { await reader.cancel(); throw new Error('Provider response too large'); }
          chunks.push(part.value);
        }
      } finally { reader.releaseLock(); }
      const data = JSON.parse(Buffer.concat(chunks).toString()) as { features?: unknown };
      if (!Array.isArray(data.features)) throw new Error('Invalid provider response');
      const results: AddressResult[] = [];
      for (const feature of data.features.slice(0, 5)) {
        if (!feature || typeof feature !== 'object') continue;
        const point = feature.geometry?.coordinates;
        if (feature.geometry?.type !== 'Point' || !Array.isArray(point) || point.length < 2 || typeof point[0] !== 'number' || typeof point[1] !== 'number' || !Number.isFinite(point[0]) || !Number.isFinite(point[1]) || Math.abs(point[0]) > 180 || Math.abs(point[1]) > 90) continue;
        const properties = feature.properties ?? {};
        const parts = ['name', 'housenumber', 'street', 'city', 'state', 'country'].map(key => properties[key]).filter((part): part is string => typeof part === 'string' && !!part.trim());
        const label = [...new Set(parts)].join(', ').slice(0, 250);
        if (label) results.push({ label, longitude: point[0], latitude: point[1] });
      }
      if (this.cache.size >= 100) this.cache.delete(this.cache.keys().next().value!);
      this.cache.set(query, { expires: Date.now() + 86_400_000, results });
      return results;
    } catch { throw new RegistryError(502, 'Address provider unavailable. Try later or choose a point on the map.'); }
    finally { this.busy = false; }
  }
}
