# Photo claim browser acceptance

Tracks #38/#46/#49. Inline isolated store and Chrome contexts; injected image reader only, no existing S3 objects touched.

- [x] Scoped clerk creates view-only link from modal and chooses lifetime; verify one-time link and stored access metadata, hidden collection denied.
- [x] Anonymous browser loads actual thumbnails/preview bytes, switches two photos in modal, checks download absence, Escape focus and 390px viewer. Revoke from admin modal and verify new claim/preview access rejected.
- [x] Typecheck/focused/full browser tests, independent review, bounded documentation and draft PR on #83. Expiry clock, retention cleanup and production storage remain open.

Reproduced admin POST403 with matching CSRF and Origin:null. Fix admin header/meta to same-origin; public claim no-referrer and CSRF checks unchanged. Focused Chrome passed after fix.

Validation: full Chrome24/24, photo HTTP7/7, build/typecheck pass. Review refinements use exact saved120-second lifetime and distinct second-image bytes; focused Chrome/typecheck pass afterwards. Local authenticated GET200 verifies same-origin header/meta.
