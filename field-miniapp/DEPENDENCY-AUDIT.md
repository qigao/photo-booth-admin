# Miniapp dependency audit

2026-09-12: after moving Taro configuration and platform plugins to `devDependencies`, production audit is clean; full audit remains 20 (1 critical, 10 high, 8 moderate, 1 low).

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
- `image-size` (high): [image-size: ICNS parser allows denial of service through an infinite loop](https://github.com/advisories/GHSA-w3rx-r6r6-pgpr); affected `<=2.0.2`.
- `image-size` (high): [image-size: JXL and HEIF parsers allow denial of service through infinite loops](https://github.com/advisories/GHSA-5p2g-fcmc-qvqq); affected `<=2.0.2`.

The package-lock pins the complete resolution. All remaining findings are in the development/build toolchain and are not shipped as miniapp runtime dependencies. `@tarojs/plugin-framework-react@4.2.1` still resolves Vite 4.5.14 during native builds. `npm audit fix --force` suggests a Taro downgrade and is not applied. Both native production targets must be rebuilt after changing overrides.

## Verified compatible fix

Pinned `http-cache-semantics` to4.2.0, removing its [cache-control parsing ReDoS advisory](https://github.com/advisories/GHSA-rc47-6667-2j5j). The legacy got8/cacheable-request2 consumer was exercised against a local HTTP server: the second request uses the stored response without another network request. UTF-8 query-string compatibility is also covered. Clean npm10 installation, all15 client tests, typecheck and both native builds are required for this override.

`decode-uri-component`0.5.0 cannot be directly substituted: its ESM export is incompatible with the existing CommonJS query-string consumer (`decodeComponent is not a function`), reproduced in a focused test. That override was removed. Resolving this remaining advisory needs a coordinated consumer upgrade, not a global override. Current registry versions of decompress, git-clone and image-size still fall in their reported affected ranges. No claim is made that the remaining findings are resolved.
