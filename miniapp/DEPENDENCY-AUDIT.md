# Miniapp dependency audit

2026-09-11: production audit 0; full audit 19 (1 critical, 12 high, 6 moderate).

Direct advisory-bearing development dependencies (propagated parent findings are omitted below):

- `adm-zip` (high): [adm-zip: Crafted ZIP file triggers 4GB memory allocation](https://github.com/advisories/GHSA-xcpc-8h2w-3j85); affected `<0.6.0`.
- `adm-zip` (moderate): [adm-zip extraction follows destination symlinks, allowing arbitrary file overwrite](https://github.com/advisories/GHSA-vwc7-r8mq-g2x9); affected `>=0.5.9 <=0.6.0`.
- `decode-uri-component` (moderate): [decode-uri-component: Denial of service via exponential decoding of malformed percent-encoded input](https://github.com/advisories/GHSA-vcc3-ghjq-m6fr); affected `<=0.4.2`.
- `decompress` (critical): [Decompress: Archive extraction can create files and links outside of the target directory](https://github.com/advisories/GHSA-mp2f-45pm-3cg9); affected `<=4.2.1`.
- `decompress` (moderate): [decompress: Arbitrary File Write via Archive Extraction (Zip Slip)](https://github.com/advisories/GHSA-h39j-r5qq-r9mm); affected `<=4.2.1`.
- `decompress` (moderate): [decompress allows arbitrary hardlink creation during archive extraction](https://github.com/advisories/GHSA-jwp9-9v96-94mx); affected `<=4.2.1`.
- `git-clone` (high): [Command injection in git-clone](https://github.com/advisories/GHSA-8jmw-wjr8-2x66); affected `<=0.2.0`.
- `got` (moderate): [Got allows a redirect to a UNIX socket](https://github.com/advisories/GHSA-pfrx-2q88-qq97); affected `<11.8.5`.
- `html-minifier` (high): [kangax html-minifier REDoS vulnerability](https://github.com/advisories/GHSA-pfq8-rq6v-vf5m); affected `<=4.0.0`.
- `http-cache-semantics` (high): [http-cache-semantics vulnerable to Regular Expression Denial of Service](https://github.com/advisories/GHSA-rc47-6667-2j5j); affected `<4.1.1`.
- `image-size` (high): [image-size: ICNS parser allows denial of service through an infinite loop](https://github.com/advisories/GHSA-w3rx-r6r6-pgpr); affected `<=2.0.2`.
- `image-size` (high): [image-size: JXL and HEIF parsers allow denial of service through infinite loops](https://github.com/advisories/GHSA-5p2g-fcmc-qvqq); affected `<=2.0.2`.

The package-lock pins the complete resolution. Build-only dependency findings remain disclosed; npm audit fix suggesting Taro downgrades is not applied. Both native production targets must be rebuilt after changing overrides.
