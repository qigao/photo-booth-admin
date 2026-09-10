# Order and settlement action focus

Tracks #38/#41/#42/#49. Test-first inline fix, using accessibility focus-restoration guidance.

- [x] Extend existing Print remaining copies and Verify receipt Escape tests to require original opener focus; reproduce failures.
- [x] Capture the opener before closing detail, restore after reopening detail; preserve native dialogs and business forms.
- [x] Focused/type/build/full Chrome verification, independent review, bounded docs and draft PR on #87. Other keyboard paths and actual payment/printing remain open.

Evidence: both opener focus assertions failed before fix; focused2/2 and full Chrome26/26 plus build (including typecheck) pass. Independent review refinement waits for detail visibility and focused2/2 passed afterwards. Authenticated local order GET200 contains updated helper; shared templates need no restart.
