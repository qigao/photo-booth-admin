/** Require the exact serialized origin browsers send; never echo configuration in errors. */
export function validatePublicOrigin(value: string | undefined, requireHttps = false): void {
  const invalid = () => new Error('Invalid public origin: configure FRAME_PUBLIC_ORIGIN as a canonical HTTPS origin (no credentials, path, query or fragment)');
  if (value === undefined && !requireHttps) return;
  if (!value) throw invalid();
  let parsed: URL;
  try { parsed = new URL(value); } catch { throw invalid(); }
  if (!['https:', 'http:'].includes(parsed.protocol) || (requireHttps && parsed.protocol !== 'https:')
      || parsed.username || parsed.password || value !== parsed.origin) throw invalid();
}
