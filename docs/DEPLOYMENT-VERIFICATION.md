# Verification profiles and release policy

## Local and CI integration

Use only dedicated disposable PostgreSQL and Redis services, never customer or
shared application databases. `scripts/test-db-up.sh` / `.bat` start both,
with loopback ports 15433/16379 by default. `scripts/run-postgres-tests.sh`
(the historical filename) or `.bat` runs both required profiles.
`scripts/test-db-down.sh` / `.bat` removes the test Compose project's services
and volumes. It must not be used on any other Compose project.

For explicit URLs use TEST_DATABASE_URL (database name ending in _test),
TEST_REDIS_URL (dedicated instance, databases 1-5) and REQUIRE_INTEGRATION=1.
Unconfigured dependencies may be skipped only in unit-only mode; required
CI fails on any missing required test, failure or skip, and archives raw Go
JSON test events and a summary with the actual checkout SHA. Race detection
runs on the hosted Linux runner; a Windows non-race run is distinct evidence.

## Static deployment profile

Run `bash scripts/validate-deploy.sh` with pinned Helm 3.19.0,
Kustomize 5.7.1 and kubeconform 0.7.0 (CI verifies archive SHA256).
It lints and renders Helm with existing Secret, explicit generated Secret
using synthetic values, and minimal optional components disabled; it also
renders Kustomize. The missing-secret configuration must fail. Strict
schema checking uses pinned Kubernetes 1.33.0 and ServiceMonitor schemas;
no resource may be skipped. This proves schema validity, not runtime health,
admission policy, image architecture compatibility or network reachability.
The default Helm variant references an existing Secret; explicitly opting
into generated Secret requires fresh credentials. A disabled ServiceAccount
requires a precreated account. A ServiceMonitor requires the CRD; Ingress,
TLS issuance, HPA metrics and NetworkPolicy enforcement require their
respective controllers/compatible CNI.

## Optional clean-cluster smoke (not executed by CI)

On a disposable kind/k3d cluster only: select a uniquely named namespace,
create a synthetic PostgreSQL and Redis instance with matching NetworkPolicy
labels, create an application Secret with a fresh JWT key and test database URLs,
choose the image by verified release digest, and install one variant.
Install required CRDs/controllers or disable their optional Helm options.
Check Deployment rollout, Pod readiness, Service endpoints, and /health/live
and /health/ready via a loopback port-forward. Exercise synthetic authenticated
CRUD and verify unavailable dependencies affect readiness as documented.
Capture kubectl events, pod logs, imageID and exact digest, then delete only
the disposable namespace/cluster. Do not grade static renders as a real deployment.

## Release evidence

Tag only a commit after its exact main-push CI succeeds. Release verification
checks the latest relevant CI run, required jobs (test, lint, secrets-scan,
deployment, build), and downloads its matching integration evidence artifact.
No missing/failed/skipped evidence is accepted. A historical green PR or a
different merge SHA is not sufficient. If the 7-day evidence artifact expired,
re-run all CI jobs on that commit. The tag workflow publishes and records the
image digest and CI URL only on a verified tag push; manual dispatch does
not publish. Offline policy tests simulate rejected SHA, PR, missing/failed
jobs and incomplete evidence. No new tag/release or live cluster is created
as part of repository maintenance.

Historical release v1.2.0 preceded this gate; the example image tag remains
available, but is not evidence of the new main profile.
