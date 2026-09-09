# Platform dealer creation modal

Tracks #38/#39/#49. Inline test-first browser fixture; no live platform roles changed.

- [x] Chrome mismatch submission returns422, reopens create modal with error/name/email and blank passwords; correction creates independent owner requiring first password change.
- [x] Revoke platform permission with create modal open; submitted form403 creates no account/workspace.
- [x] Render creation errors within modal preserving only name/email. Focused/type/build/relevant backend/full Chrome checks, review and draft PR on #88. Full platform-role/browser matrix remains open.

Evidence: mismatch regression failed before fix; focused/full27 Chrome and7 platform backend tests,build/typecheck pass. Review refinement asserts exact owner grant and dealer name; focused passed. Local service refreshed; existing admin remains non-platform (/platform403).
