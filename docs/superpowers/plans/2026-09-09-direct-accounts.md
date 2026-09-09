# Direct accounts implementation

1. Add failing HTTP coverage for direct creation, duplicate rejection, scoped grants, forced password change, CSRF and removed invitations.
2. Append migration 17 preserving existing identities and revoking pending invitations.
3. Create independent accounts atomically with fresh owner authorization and scoped grants; hash initial passwords server-side.
4. Replace invitation UI/routes with account creation and enforce first-login password replacement and session revocation.
5. Run focused tests and typecheck; retain owner protections and CLI compatibility.
