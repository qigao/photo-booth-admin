# Current S3 deployment evidence

Operator inspection and subsequent application credential rotation on 2026-09-09 used the previously supplied SSH host and the running RustFS container. Root credentials stayed in remote process memory. Replacement application secrets were stored only in protected local configuration and sent through SSH for provisioning; reports contain no credential values.

## Bucket configuration

For the configured `picimpact-test` bucket, `GetBucketVersioning` returned200 with no `Status` or MFA-delete value. Under the [S3 API response semantics](https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetBucketVersioning.html), this is consistent with an unversioned bucket; no versioning protection can be assumed. `GetBucketLifecycleConfiguration` returned404 with `NoSuchLifecycleConfiguration`, so there is no bucket lifecycle configuration reported by this deployment.

Earlier application-credential probes returned403 because those credentials lack bucket-administration permissions. That restriction remains correct. The operator result supplies additional evidence; application403 did not establish the bucket's configuration.

These metadata observations do not prove off-host backups, snapshots, replicas, historical copied photos or permanent erasure. A subsequent demonstration backup/restore is recorded below. No bucket-wide deletion, lifecycle change or versioning change was performed. The production deletion/backup boundary remains open under #46/#49.

## Application credential scope

The [RustFS service-account inspection API](https://docs.rustfs.com/en/security-compliance/iam/sts) identified the configured read and delete credentials as dedicated accounts named `frame-admin-order-photos` and `frame-admin-photo-delete`. Both have explicit session policies rather than inherited unrestricted root policy. Their parent is the server root identity; each request is constrained by the explicit service policy.

| Credential purpose | Allow actions | Resources |
|---|---|---|
| Photo read | `s3:GetObject` | Only the configured demo dealer prefix in `picimpact-test` |
| Photo delete | `s3:DeleteObject` | The same dealer prefix |

No PutObject, ListBucket or bucket-administration action appears in either service policy. Neither account has an expiration configured. Matching their identifiers against environment values of the host's currently running containers found no consumers there. This is not an exhaustive inventory of other hosts or stopped deployments. The local admin environment is the confirmed consumer.

The policies demonstrate separation for the current demo scope; they do not automatically provision storage access for future dealers. A production rollout must explicitly cover its approved dealer prefixes without granting unrelated bucket access. Root credentials must remain outside the admin application and browser.

## Completed application credential rotation

The running server is RustFS `1.0.0-beta.8`, commit `64c0ede0261eeb7ccd415221d6f102aa70829b6a`. Two replacements, `frame-admin-read-20260909` and `frame-admin-delete-20260909`, were created with policies equal to their respective predecessors. No action or resource scope was added.

| Actual operation | Result |
|---|---|
| New read credential: GET owned probe | 200 |
| New read credential: PUT / DELETE owned probe | 403 / 403 |
| New delete credential: GET / PUT owned probe | 403 / 403 |
| Both replacements: GET outside approved dealer prefix | 403 |
| New delete credential: DELETE owned probe | 204; root HEAD then 404 |
| Replacement read disabled, then re-enabled | Request rejected, then GET 200 |
| Old read GET and old delete DELETE after retirement | Both rejected with HTTP400, `InvalidRequest`, `ErrAccessKeyDisabled` |
| Local application after replacement and old-key retirement | Existing demonstration thumbnail and preview both 200 with image bodies; separate S3 HeadObject healthy |

The deployment returns a specific disabled-key error rather than HTTP403; verification checked both status and error content. Its [credential implementation](https://github.com/rustfs/rustfs/blob/64c0ede0261eeb7ccd415221d6f102aa70829b6a/crates/policy/src/auth/credentials.rs) also limits secret keys to40 characters and uses `InvalidAccessKeyLength` for an overlong secret. An initial creation attempt failed that validation; no local configuration was switched until replacement provisioning and permission checks succeeded.

Before switching the local server, SQLite backup verification passed at schema23 with66 tables. The original environment, replacement environment and rotation recovery state have the same restricted Windows DACL as the existing secret configuration: SYSTEM full access and the current operator read/write, with inherited access removed. They are outside tracked source. File ACL validation was performed before writing secrets; an initial PowerShell ACL setup failure stopped preparation without changing remote accounts.

The local service was restarted using the replacement configuration. Public health remained alive/ready and the ordinary dealer owner remained forbidden from platform diagnostics. After successful photo checks, both original application accounts were reversibly disabled and their rejection verified. Replacement access was checked again afterward. Temporary probe objects were removed; existing photos and collections were not modified. Old-account recovery state is protected and retained for operator rollback; no root secret is present in it.

The root RustFS credential, global bucket lifecycle/versioning and unrelated services are outside this application-key rotation. Production photo-backup coverage, erasure and confirmed retention remain separate acceptance requirements.

## Demonstration photo backup and restore

On 2026-09-09, all three photos in the existing demonstration order were read through the limited application read credential and backed up on the Windows operator host, separate from the RustFS host. The protected backup includes the original object mapping, content types, byte counts and per-file SHA256 manifest. Only SYSTEM and the current operator can access this directory and its files. Photos, the object mapping and credentials are not committed to source or posted to GitHub.

| Rehearsal measurement | Observed result |
|---|---|
| Photos / total size | 3 / 7,181,627 bytes |
| Download, local write and checksum verification | 11,585 ms |
| Restore through SSH to unique S3 probe keys, read/check/delete | 1,328 ms |
| Restored content verification | All three byte counts and SHA256 values match |
| Restore cleanup | Limited application delete credential succeeded; subsequent root HEAD returned404 for each probe |
| Original objects after rehearsal | All three reread; content types, byte counts and SHA256 values unchanged |

The restore wrote only fresh keys in a dedicated `.backup-rehearsal` directory under the existing approved demo dealer prefix. Root authentication was used remotely to upload these owned probes because application credentials intentionally have no PutObject permission. Restored bytes were read using the limited application read credential and deleted using the limited delete credential. No original object, order mapping, claim, account policy or bucket configuration was changed.

The protected local backup remains available at `data/backups/demo-photos-20260909` under the original local admin data directory. Deleting a collection in the application **does not erase this backup**. Its removal is a separate operator action; do not claim permanent photo erasure while it or other historical copies remain. Recovery must reconcile subsequent deletion/revocation evidence before restoring any original object mapping or public access.

This proves a manual cross-host backup/restore for this demonstration order. It does not establish an automatic production backup schedule, full-bucket coverage, independent backup-service availability, retention/erasure policy, disaster cutover, or agreed RPO/RTO. The measured elapsed times are observations for this small rehearsal, not recovery commitments.
