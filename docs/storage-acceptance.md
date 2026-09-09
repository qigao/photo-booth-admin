# Current S3 deployment evidence

Read-only operator inspection on 2026-09-09 used the previously supplied SSH host and the running RustFS container. Credentials stayed in remote process memory; reports contain only operation results and policy scope. No storage configuration, identity or photo object was changed.

## Bucket configuration

For the configured `picimpact-test` bucket, `GetBucketVersioning` returned200 with no `Status` or MFA-delete value. Under the [S3 API response semantics](https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetBucketVersioning.html), this is consistent with an unversioned bucket; no versioning protection can be assumed. `GetBucketLifecycleConfiguration` returned404 with `NoSuchLifecycleConfiguration`, so there is no bucket lifecycle configuration reported by this deployment.

Earlier application-credential probes returned403 because those credentials lack bucket-administration permissions. That restriction remains correct. The operator result supplies additional evidence; application403 did not establish the bucket's configuration.

These observations do not prove off-host backups, snapshots, replicas, historical copied photos or permanent erasure. No bucket-wide deletion, lifecycle change, versioning change or backup restore was performed. The production deletion/backup boundary remains open under #46/#49.

## Application credential scope

The [RustFS service-account inspection API](https://docs.rustfs.com/en/security-compliance/iam/sts) identified the configured read and delete credentials as dedicated accounts named `frame-admin-order-photos` and `frame-admin-photo-delete`. Both have explicit session policies rather than inherited unrestricted root policy. Their parent is the server root identity; each request is constrained by the explicit service policy.

| Credential purpose | Allow actions | Resources |
|---|---|---|
| Photo read | `s3:GetObject` | Only the configured demo dealer prefix in `picimpact-test` |
| Photo delete | `s3:DeleteObject` | The same dealer prefix |

No PutObject, ListBucket or bucket-administration action appears in either service policy. Neither account has an expiration configured. Matching their identifiers against environment values of the host's currently running containers found no consumers there. This is not an exhaustive inventory of other hosts or stopped deployments. The local admin environment is the confirmed consumer.

The policies demonstrate separation for the current demo scope; they do not automatically provision storage access for future dealers. A production rollout must explicitly cover its approved dealer prefixes without granting unrelated bucket access. Root credentials must remain outside the admin application and browser.

## Remaining rotation work

The admin APIs and dedicated-account mapping now provide a concrete path for rotation verification: create replacement application credentials with identical explicit policies, verify allowed and denied operations against an owned disposable probe, install the replacements into protected local configuration, restart/check photo access, then retire old credentials and verify rejection. Preserve rollback capability until the replacement is proven. This procedure has not yet been executed; current accounts and secret configuration remain unchanged.

The root RustFS credential, global bucket lifecycle/versioning and unrelated services are outside this application-key rotation. Actual independent photo-backup restore/erasure and confirmed production retention remain separate acceptance requirements.
