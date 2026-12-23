# Changelog

All notable changes to the Pulse Operator are documented in this file.

Reconstructed from the tagged release history; entries describe what each tag
actually contains, taken from its commits.

## Unreleased

- **The bundle is ready for OpenShift's community catalog.** The CSV gains categories, a short description, architecture labels and an OpenShift version range (4.12 to 4.22), and its description now states the requirements up front: a Claude backend, cluster data sent to it, and default Secret read access. `scripts/community-bundle.py` builds the submission folder; it submits nothing.
- **Go 1.26.12 and `golang.org/x/net` v0.64.0.** `govulncheck` reported GO-2026-7037, -7039, -7049, -7051 and -7052 in Go 1.26.11's `net/http` and `mime/multipart` and in `x/net` v0.62.0, on code paths the operator reaches. The `x/net` upgrade raises `x/sys`, `x/term`, `x/text`, `x/tools`, `x/mod` and `x/sync` to the versions it and `x/text` require.
- **Pulse in Slack (`spec.slack`).** People can ask Pulse from Slack and get answers with their own OpenShift permissions. Pulse can also post notifications to a channel. With `enabled`, the operator creates:
  - an edge Route and Service to the agent's sign-in port only (8081), with the agent NetworkPolicy admitting the router to that port alone;
  - a generated Secret, kept across reconciles, holding the token-encryption key and the OAuthClient secret;
  - in `oauth` mode, a second OAuthClient that redirects only to the sign-in callback and prompts for consent, with an optional `tokenLifetimeSeconds`.

  The auth mode comes from the cluster's `Authentication` (`OIDC` means external OIDC) unless `spec.slack.authMode` sets it. Slack's own tokens come from a Secret you create (`existingSecret`). A `webhook-url` key there turns on notifications without chat. Installs that don't use Slack keep exactly the agent Deployment they had. Turning Slack off removes everything it created. The CR finalizer deletes the Slack OAuthClient. Needs pulse-agent with `sre_agent/slack` (pulse-agent#295).
- **Merging a release PR tags it.** `tag-release.yml` pushes `vX.Y.Z` when a `release: vX.Y.Z` commit lands on main and `OperatorVersion` in `internal/controller/compat.go` matches, using the `RELEASE_TAG_TOKEN` secret so the tag starts the release workflows as a hand-pushed tag does.
## v2.40.0 (2026-12-04)

Pairs with pulse-agent and pulse-ui v2.40.0. Ships the agent grants held back from v2.39.0 (#135), so agent v2.40.0's `cloud_credentials` scanner and the Inbox's operator-approvals generator work on an operator install.

**Security.** Upgrading changes what the agent may read: new read-only grants on its ClusterRole: `installplans` and `subscriptions` in `operators.coreos.com` (`get`/`list`/`watch`), and `credentialsrequests` (`get`/`list`), `cloudcredentials` (`get`) and `authentications` (`get`) for the cloud-credentials scanner. No write verb is added. **On upgrade** the MCP server Deployment (when `spec.agent.mcp.enabled`) rolls once, because its config changes.

- **The agent can read CredentialsRequests and the credentials mode, to explain a Degraded cloud-credential operator.** pulse-agent#264 adds a scanner that names the failing CredentialsRequest, the cloud permissions it needs and the fix for the cluster's credentials mode. The agent ClusterRole (and the operator's own role, which must hold what it grants) gains read-only `get`/`list` on `cloudcredential.openshift.io` `credentialsrequests`, `get` on `operator.openshift.io` `cloudcredentials`, and `get` on `config.openshift.io` `authentications` (STS detection). No write verb, also with `allowWriteOperations`; Secret values are not read through these rules. Without them the scanner reports itself as not watching cloud credentials.
- **The agent can read InstallPlans and Subscriptions, for operator approvals.** pulse-agent#253 adds an Inbox generator that lists InstallPlans awaiting manual approval (and the Subscriptions that own them) as the agent's service account, so a stalled operator upgrade shows up in the Inbox; on an operator install it got 403. The agent's ClusterRole now carries `get`/`list`/`watch` on those two resources, and the operator's own ClusterRole (`config/rbac/role.yaml`, mirrored into `deploy/operator.yaml` and the CSV) holds the same, as the RBAC escalation check requires. Read-only: approving an InstallPlan is a patch and stays with a person, also with `allowWriteOperations`; tests assert it.
- **Fix: the default MCP sidecar may have been failing to start.** `defaultMCPToolsets`, used when `spec.agent.mcp.toolsets` is empty, included `openshift`, which openshift-mcp-server (0e36b24, the commit the MCP image is built from) does not register. The server validates the list at startup and exits with `invalid toolset name: openshift`. The name is removed and nothing replaces it; the other eleven defaults are unchanged. A CR that sets `toolsets` explicitly was not affected, but one that lists `openshift` itself still fails and should drop it. The CRD's list of available toolsets no longer names `openshift`. A test checks every default against upstream's registered names.
- **The MCP server is configured read-only, and hides its exec tools.** The generated TOML now sets `read_only = true` (already the downstream build's default; written out so it holds if that default changes) and `disabled_tools` with the 19 tools the server annotates read-only but which run a command inside a pod or start a privileged debug pod on a node: `pods_exec`, `nodes_debug_exec`, `exec_dns_in_pod`, `get_router_config`, `get_router_info`, `get_router_sessions`, `ovn_get`, `ovn_lflow_list`, `ovn_show`, `ovn_trace`, `ovs_appctl`, `ovs_ofctl`, `ovs_vsctl`, `get-conntrack`, `get-ip`, `get-iptables`, `get-nft`, `pwru`, `tcpdump`. This mirrors the exec and debug-pod entries pulse-agent#256 withholds on the agent side, so no other MCP client reaches them through the sidecar either. `configuration_view`, the server's own default for `disabled_tools`, stays in the list, since setting the key replaces that default. Names are exact (upstream does not expand globs) and were checked against openshift-mcp-server 0e36b24, the commit pulse-agent's MCP image is built from. Golden tests pin the file.
- **The manager runs on ubi9/ubi-micro instead of ubi-minimal.** ubi-minimal carried 14 HIGH CVEs in krb5-libs with no fixed package in the UBI repos yet; the manager is a static binary (CGO_ENABLED=0) that needs none of ubi-minimal's packages, and ubi-micro has no krb5-libs. Base-image fixes now arrive when Dependabot moves the digest (#138, #139).
- **CI hardening.** Docker actions are pinned to commit SHAs and secret scanning runs on every push (#137).

**Operands pinned by digest** (CSV `relatedImages`, the manager's `RELATED_IMAGE_*` and `deploy/operator.yaml`): agent `pulse-agent@sha256:c7dd8554`, UI `openshiftpulse@sha256:94c12bae`, MCP server `pulse-agent@sha256:47096c78` (mcp-server-v2.40.0), Helm runner `openshiftpulse-helm-runner@sha256:59d40ff2`, render `openshiftpulse-render@sha256:211f4f08`, all v2.40.0.

## v2.39.0 (2026-11-14)

Pairs with pulse-agent and pulse-ui v2.39.0. From this release the operator shares the agent/UI version number, so it follows v0.14.1 as v2.39.0 (the bundle's `replaces` chain is unchanged: v2.39.0 replaces v0.14.1). Only the operand pins change; no CRD, RBAC or controller changes. **On upgrade** the agent and console Deployments roll once, to the v2.39.0 images. Agent v2.39.0 has no database migrations since v2.38.1.

**Not in this release:** the agent grants in #135 (InstallPlans/Subscriptions reads, MCP sidecar without exec tools). Until they ship, agent v2.39.0's `cloud_credentials` scanner reports itself degraded and the Inbox's "operator updates awaiting approval" generator gets 403 with the agent service account; chat's `list_pending_installplans`/`approve_installplan` use the person's own token and work.

**Operands pinned by digest** (CSV `relatedImages`, the manager's `RELATED_IMAGE_*` and `deploy/operator.yaml`): agent `pulse-agent@sha256:3df698aa`, UI `openshiftpulse@sha256:e4caeae1`, MCP server `pulse-agent@sha256:c5632871` (mcp-server-v2.39.0), Helm runner `openshiftpulse-helm-runner@sha256:42301452`, render `openshiftpulse-render@sha256:3dfab6e7`, all v2.39.0.

## v0.14.1 (2026-11-12)

Pairs with pulse-agent and pulse-ui v2.38.1. Only the operand pins change; no CRD, RBAC or controller changes. **On upgrade** the agent and console Deployments roll once, to the v2.38.1 images. Agent v2.38.1 refuses every write in a turn that asks to delete a pod in a protected namespace (pulse-agent#245); it has no migrations.

**Operands pinned by digest** (CSV `relatedImages`, the manager's `RELATED_IMAGE_*` and `deploy/operator.yaml`): agent `pulse-agent@sha256:a3c56766`, UI `openshiftpulse@sha256:f5259ccc`, MCP server `pulse-agent@sha256:1da4d677` (mcp-server-v2.38.1), Helm runner `openshiftpulse-helm-runner@sha256:e4d84345`, render `openshiftpulse-render@sha256:282b945b`, all v2.38.1. Also: a new operator video on the docs site (#131).

## v0.14.0 (2026-11-12)

Pairs with pulse-agent and pulse-ui v2.38.0, whose Helm actions and RBAC change history need this release. **On upgrade** the agent and console Deployments roll once, to the v2.38.0 images.

**Security.** Upgrading changes what the agent may read: two new read-only grants on its ClusterRole, `securitycontextconstraints.security.openshift.io` and `validatingwebhookconfigurations`/`mutatingwebhookconfigurations` (`get`/`list`/`watch`). No write verb is added.

**Operands pinned by digest** (CSV `relatedImages`, the manager's `RELATED_IMAGE_*` and `deploy/operator.yaml`):
- agent `pulse-agent@sha256:b153cec6` (v2.38.0), UI `openshiftpulse@sha256:18ff35c0` (v2.38.0), MCP server `pulse-agent@sha256:46eb854a` (mcp-server-v2.38.0).
- **Helm runner `openshiftpulse-helm-runner@sha256:a7340595` (v2.38.0), pinned for the first time**, so Helm actions are on by default on operator installs.
- **Render `openshiftpulse-render@sha256:b47d8646` (v2.38.0).** It had stayed at v2.36.0's build through v0.13.0.

Also in this release: Dependabot updates to the Kubernetes libraries (#125) and Ginkgo 2.34.0 (#129).

- **Security: Go 1.26.10 → 1.26.11** for GO-2026-6859 (HTTP/1 server crash from a `MaxBytesReader` header race in `net/http`), which `govulncheck` began reporting after it was published. The operator serves HTTP (metrics, health probes) and calls the API server over HTTP, so it is reachable. `go.mod` now requires go 1.26.11; the UBI9 go-toolset builder fetches it through `GOTOOLCHAIN=auto` as before.
- **The agent can read SCCs and admission webhook configurations, for RBAC change history.** pulse-agent's RBAC change history (Wave 16) keeps an observed version history of Roles, ClusterRoles, RoleBindings, ClusterRoleBindings, SecurityContextConstraints and Validating/MutatingWebhookConfigurations by listing each kind as the agent's service account. The agent's ClusterRole granted no reads in `security.openshift.io` or `admissionregistration.k8s.io`, so on operator installs SCC and webhook history was always reported "unwatched". The agent's ClusterRole now carries `get`/`list`/`watch` on `securitycontextconstraints`, `validatingwebhookconfigurations` and `mutatingwebhookconfigurations`, and the operator's own ClusterRole (`config/rbac/role.yaml`, mirrored into `deploy/operator.yaml` and the CSV) holds the same, as the RBAC escalation check requires. Read-only and cluster-scoped: no write verbs (also with `allowWriteOperations`), no wildcards, no other resources; tests assert it. Upgrading the operator updates the role on the next reconcile.
- **Security: `golang.org/x/net` v0.60.0 → v0.62.0** for CVE-2026-78661 (HIGH, denial of service in `x/net/html`), which Trivy's container scan began reporting after it was published. `go mod tidy` also moves `x/sync` v0.24.0, `x/sys` v0.49.0, `x/term` v0.47.0, `x/text` v0.43.0 and `x/tools` v0.51.0, the versions x/net v0.62.0 and its dependencies require.
- **Helm actions work on operator installs: new `spec.ui.helmRunnerImage`.** The UI reads its Helm runner image from `window.__OPENSHIFTPULSE_CONFIG__.helmInstall.runnerImage` and refuses one that is not digest-pinned; the operator's `/config.js` assigned `window.__PULSE_CONFIG__={}`, a global the UI never reads, so every Helm install, upgrade, rollback and uninstall Job was refused. `/config.js` now assigns `window.__OPENSHIFTPULSE_CONFIG__`, and carries `helmInstall.runnerImage` from `spec.ui.helmRunnerImage`, else the new release pin `RELATED_IMAGE_HELM_RUNNER` on the manager (CSV and `deploy/operator.yaml`). A value that is not `<repository>@sha256:<64 hex>` is not served; a new `HelmRunnerImageConfigured` condition reports `Pinned`, `NotSet` or `NotDigestPinned`. Unset leaves Helm actions refused with the UI's existing "Helm runner image must be digest-pinned" error. The pin ships empty: pulse-ui's helm-runner image (pulse-ui#201) has no published build yet, and the README's release steps say how to pin it once it does. No RBAC change: the UI creates the Job, ServiceAccount, Role and RoleBinding as the signed-in user. New optional CRD field; the UI pods restart once on upgrade because the nginx config changes.

## v0.13.0 (2026-11-03)

Pairs with pulse-agent and pulse-ui v2.37.0. **Read the RBAC changes before upgrading:** unlike v0.12.1 and v0.12.2 this release grants the agent new permissions, and one of them is granted by a changed default rather than by anything you set. **On upgrade** the agent and the UI restart once, because this release pins the v2.37.0 operand images; the new RBAC takes effect without a restart. No CRD schema change. Pull requests #121–#124.

**Security.** Upgrading changes what the agent may read.
- **`spec.agent.allowSecretAccess` now defaults to true**, so a CR that does not set the field grants the agent read-only access to Secrets cluster-wide on upgrade. Set `allowSecretAccess: false` explicitly to opt out before upgrading if that is not what you want. The grant is `get`/`list`/`watch` and nothing more; what the agent may *change* is still governed by `allowWriteOperations` and `trustLevel`.
- Two new read-only grants on the agent's ClusterRole: `apirequestcounts.apiserver.openshift.io` (`get`/`list`) and `openshiftpulses` (`get`/`list`/`watch`). Neither carries a write verb, and a test asserts the `openshiftpulses` grant never gains one.

- **The agent can read `APIRequestCounts`.** pulse-agent#229 adds an inbox generator that reads `apirequestcounts.apiserver.openshift.io` to find APIs removed in the next minor release that are still being called, before an upgrade breaks them; on a default install it got 403. The agent's ClusterRole now carries `get`/`list` on that one resource, and the operator's own ClusterRole (`config/rbac/role.yaml`, mirrored into `deploy/operator.yaml` and the CSV) holds the same, as the RBAC escalation check requires. Read-only.
- **CI runs on the merge queue.** `main` merges through a merge queue, which waits for the required checks on `merge_group` events. `ci.yml` now triggers on `merge_group`, so `lint`, `test`, `security`, `rbac-and-crd-sync`, `container-scan`, `bundle-validate`, `scorecard` and `catalog-image-smoke-test` report on the queue's merge commit.
- **The agent can read its own `OpenShiftPulse`.** The agent reports how it is configured — most visibly which MCP toolsets are enabled — by reading its CR, but had no RBAC for it. The lookup returned 403, the agent could not tell "forbidden" from "no operator installed", and fell through to a Deployment-name path that cannot match an operator-created Deployment (it requires a name ending `-mcp`; the operator creates `<cr>-mcp-server`). The result was "MCP server deployment not found in cluster" on a cluster where it plainly exists, and a toolset list in the UI that disagreed with the CR. The agent's ClusterRole now carries `get`/`list`/`watch` on `openshiftpulses`. **Read-only, deliberately:** that CR carries `allowWriteOperations`, `trustLevel`, `adminUsers` and `allowSecretAccess`, so an agent able to patch it could raise its own privileges, and RBAC cannot restrict a patch to one field. A test asserts no write verb is ever granted, including when `allowWriteOperations` is on.

- **`spec.agent.allowSecretAccess` now defaults to true.** **This grants the agent read-only access to Secrets on upgrade for any CR that does not set the field.** The Security Posture and Certificate Expiry scanners both need it; without it they report themselves unavailable rather than clean, which on a dashboard reads as "fine". A cluster whose ACM webhook certificates had been expired for two months looked healthy because the only check that would have noticed was switched off — the webhooks were `failurePolicy: Ignore`, so nothing else complained either. An operator that silently does not perform its headline checks is the worse failure, so the default flips. The grant is `get`/`list`/`watch` on secrets and nothing more; what the agent may *change* is still governed by `allowWriteOperations` and `trustLevel`. Set `allowSecretAccess: false` explicitly to opt out. The field is now `*bool` so that an explicit `false` survives serialisation — with a plain `bool` defaulted to true, `omitempty` made opting out unexpressible through a typed Go client.

## v0.12.2 (2026-10-30)

Pairs with pulse-agent and pulse-ui v2.36.0. Fixes from a full review of the operator. **Read the security changes before upgrading:** only one `OpenShiftPulse`, in `openshiftpulse`, is reconciled; UI users need `view` on that namespace and approve an OAuth consent screen once. **On upgrade** PostgreSQL, the agent, the UI and (if enabled) Temporal restart once. New optional status fields (`agentRollback`, `uiRollback`); no RBAC changes. Pull requests #115–#119.

**Security.** Upgrading changes who can use Pulse.
- **One OpenShiftPulse per cluster, in `openshiftpulse`.** Any OpenShift user can create a project, and OLM lets project admins create this operator's resources there. The operator acted on every `OpenShiftPulse`, and with `allowSecretAccess`/`allowWriteOperations` bound the agent's ServiceAccount in that user's project to cluster-wide Secret read and Deployment patch: a path to cluster-admin. Only the oldest `OpenShiftPulse` in `PULSE_NAMESPACE` (default `openshiftpulse`, set on the operator through the Subscription) is now reconciled. Any other is rejected (`Phase: Rejected`, an `Accepted=False` condition and a Warning event), and the cluster-scoped roles, bindings and OAuthClient it holds are removed; its namespaced objects and data are left alone.
- **Signing in to the UI requires view access to the Pulse namespace** (`--openshift-sar`, `get services`). Every session carries the agent's shared token, so any OpenShift user could sign in and approve a fix in a namespace they cannot touch. Grant access with `oc adm policy add-role-to-user view <user> -n openshiftpulse`.
- **The OAuth grant is no longer silent** (`grantMethod: prompt`). Each user approves it once. With `auto`, whoever could set the proxy image could collect an admin's full-scope token from a link.
- **nginx no longer forwards a browser-supplied `X-Forwarded-User`.** The agent trusts that header ahead of the token, and oauth-proxy does not set it, so any signed-in user could claim to be an admin.
- **Temporal accepts connections only from the agent.** It has no authentication; any pod could approve a pending fix or start one with approval off.
- **Turning render off deletes only render objects this resource created.** It deleted anything with those names, every reconcile.

**Rollback and upgrades**
- **Automatic rollback works.** An image counted as healthy when any pod was ready, and during a rollout the old pod still is, so every new image was recorded as healthy in the pass that applied it and rollback never fired; the UI's, whose old pods stay up through its rolling update, never could. An image is now healthy only once its Deployment has rolled out (caught up with its spec, every replica updated and ready, no old pod). A UI rollout that never completes shows `Upgrading` and is rolled back like the agent's.
- **Rollback no longer edits the spec.** It is recorded in `status.agentRollback` / `status.uiRollback` and the operator runs the last healthy image while the CR asks for the bad one. Writing the old image into the spec pinned an operator-defaulted image for good (later operator upgrades stopped moving the agent), and with a GitOps tool re-applying the bad image it rolled back again every five minutes. Changing the image clears the record. An image held back by `spec.agent.minOperatorVersion` is not rolled back.
- **The operator's own Deployment uses `Recreate`.** An OLM upgrade ran the old and new manager together, each setting the agent image from its own pins, restarting the agent on every flip.
- **`oc rollout restart` sticks.** The agent and UI pod templates are rebuilt each reconcile, which dropped the restart annotation: a second agent outage, or a UI restart undone part way.
- **`AgentVersion` is readable again**: a tag, or `sha256:` and 12 hex digits for a digest-pinned image, instead of the 64-character hash.

**Data safety**
- **PostgreSQL shuts down cleanly.** postgres answers SIGTERM with a shutdown that waits for clients, and the agent and Temporal hold pooled connections, so every restart ended in SIGKILL after 30s and crash recovery. A `preStop` fast shutdown and a 60s grace period now run first. Existing databases restart once to pick it up.
- **A PostgreSQL major-version change is refused** (`PostgreSQLMajorVersionChangeBlocked` event; the running image is kept). The new server crash-loops on the old data directory, and putting the old image back did not recover it.
- **Changed database credentials take effect.** PostgreSQL, the agent and Temporal restart when the credentials Secret changes; the database used to keep the old password while the agent used the new one. The agent restarts once on upgrade.
- **Temporal uses `Recreate`.** Its rolling update ran schema setup from the new pod while the old server was live.
- **`spec.database.storageSize`**: a typo on an existing install is reported (`InvalidStorageSize`) instead of failing the whole reconcile, and an increase now grows the volume (`StorageResized`, or `StorageResizeFailed` when the storage class cannot expand) instead of being ignored.
- **A deleted instance stops exporting metrics.** Its `component_ready` and memory series lingered until the operator restarted.
- **`scripts/olm-uninstall.py`** stops when a CR is still terminating (the operator must stay to finish it; `--force` overrides), waits up to 120s, and treats an `oc` error (an RBAC denial, say) as an error instead of "nothing found".

**Releases**
- **Releases no longer roll `catalog:latest` back.** Each release run renders a catalog containing only versions up to its own tag, then published it as `:latest`. A hotfix on an older line, a re-run of an old tag, or two tags finishing out of order replaced `catalog:latest` with an older catalog, and every cluster polling it lost the newer releases. The `:latest` tags on the operator, bundle and catalog images now move only when the tag being released is the newest released version, and only as the last step, once every image of the release has been pushed. Release runs are also serialized instead of racing each other.
- **A registry error no longer drops a version from the upgrade graph.** Any failure to render a previous release's bundle (a Quay 5xx or rate limit, for example) silently left that version out of the catalog, stranding clusters running it with no upgrade path. Rendering is now retried, a version is skipped only when its bundle image does not exist, and any other failure stops the release.
- **The bundle that ships is validated before anything is pushed.** The release bumped the CSV after already pushing the operator image (and `:latest`), and the bumped CSV was never validated; PR CI only ever validated the committed v0.1.0 CSV. The release now bumps and runs `operator-sdk bundle validate` first and pushes nothing if it fails. PR CI also runs the bump script on a scratch copy, so a CSV edit that breaks it fails in review instead of at release time.
- **`deploy/operator.yaml` runs a pinned operator version.** It used `pulse-operator:latest` next to operand digests frozen at one release, so a manifest install could run one release's operator with another's operands. It now names `v0.12.1`, and CI (`scripts/check-deploy-sync.py`) fails if that tag differs from `OperatorVersion` in `compat.go`, or if its `RELATED_IMAGE_*` digests differ from the CSV's. Releasing now means bumping the image line in `deploy/operator.yaml` together with `OperatorVersion`.
- Operand image digests are updated by hand for each release; nothing resolves them at release time. The CSV comment that claimed otherwise is corrected, and README's "Releasing a new version" now lists where to change them.
- CI hardening: the release workflow runs with read-only repository permissions; the gosec and Trivy actions are pinned to release commits instead of `@master`; the catalog smoke test uses the same digest-pinned `opm` as the release instead of `opm:latest`.

**OperatorHub**
- **Pulse has an icon in OperatorHub.** The CSV had no `spec.icon`, so the catalog tile showed a generic placeholder; it now carries the Pulse logo (`docs/assets/pulse-icon.svg`, from pulse-ui).
- **The console's example resource no longer sets `:latest` images.** The OperatorHub "Create OpenShiftPulse" form starts from `alm-examples`, which set `spec.agent.image` and `spec.ui.image` to `:latest`. An image in the CR wins over the digest this release pins, so a resource created from the default example ran `:latest` and lost both the pin and automatic rollback.

## v0.12.1 (2026-10-30)

Pairs with pulse-agent and pulse-ui v2.36.0. No CRD schema or RBAC changes. Fixes the MCP server, which exits at startup (`unknown flag: --port`) whenever its pod is rescheduled onto a node without a cached copy of the old image, for example during a cluster upgrade (#113). **On upgrade** every component the operator deploys, PostgreSQL included, restarts once: its image changes from a tag to the digest this release pins. Pull requests #112–#113.

- **MCP server reads a TOML config instead of flags.** `kubernetes-mcp-server` removed `--port` and `--toolsets` in favour of `--config`/`--config-dir`, but the operator kept passing the old flags, so the server exited at startup with `unknown flag: --port`. Because the published image is referenced by the mutable tag `pulse-agent:mcp-server`, and Kubernetes gives any non-`latest` tag `imagePullPolicy: IfNotPresent`, a running pod kept working off its node's cached copy and only broke the first time it was rescheduled onto a node without one — which is exactly what a node drain during a cluster upgrade does. The operator now renders the port and toolset list into a `<name>-mcp-server-config` ConfigMap, mounts it at `/etc/mcp`, and passes `--config`. A hash of the rendered file is annotated on the pod template so changing `spec.agent.mcp.toolsets` rolls the Deployment instead of leaving the running server on the old list. `spec.agent.mcp.toolsets` is unchanged for users.
- **Operand images are digest-pinned and actually wired to `spec.relatedImages`.** The CSV listed related images that nothing consumed: the manager container had no matching env, so the operator used the mutable tags compiled into each reconciler and the list was documentation that could drift — and had, with render and both Temporal images missing entirely. All eight operands are now pinned by digest in `spec.relatedImages`, set as `RELATED_IMAGE_*` env on the manager (and in `deploy/operator.yaml`, so a non-OLM install deploys the same operands), and read by the operator, with the compiled tags kept only as a `make run` fallback. A release therefore deploys the operands it was tested against, `oc adm catalog mirror` can see every image for disconnected installs, and a tag moving under a running deployment can no longer change what a pod runs. Precedence is unchanged where a user has an opinion: an explicit image in the CR still wins over both. Two tests enforce the invariants — every `RELATED_IMAGE_*` the code reads must be present in the CSV with a matching `relatedImages` entry, and every entry must be a digest.

## v0.12.0 (2026-10-30)

Pairs with pulse-agent and pulse-ui v2.36.0 (and runs v2.34.0–v2.35.0). No CRD or RBAC changes. **Behaviour change on upgrade:** stuck agent and UI pods are no longer deleted; the reason is reported on the `AgentReady`/`UIReady` condition and a `PodNotHealthy` event instead (#109). Pull requests #101–#110. Tagging this release also publishes a GitHub Release from this section (new in the release workflow; tags v0.6.0–v0.11.0 have no Release page).

- Docs: v0.11.0 also runs pulse-agent and pulse-ui v2.36.0 with no operator change. The agent applies migration 041 (`investigations.evidence_detail`, forward-only) on start. Background investigation plans are no longer offered write tools, which the operator's read-only default RBAC already implied.
- **Self-heal only deletes a pod when that can fix it.** Agent and UI pods were deleted on every reconcile when `Pending` for 2 minutes or in `ImagePullBackOff`/`CrashLoopBackOff`. None of these is fixed by recreating the pod, and the deletion did harm: a large image still pulling was cancelled and restarted every 2 minutes, a crashlooping container lost `oc logs --previous` and its restart backoff, a bad tag re-pulled every 30 seconds, and every pass logged a `SelfHealed` event for nothing healed. These pods are now left alone and diagnosed: the `AgentReady`/`UIReady` condition carries the pod's reason and message (exit code and termination message for a crashloop, the image for a pull failure, the scheduler's message for an unschedulable pod), with a `Warning PodNotHealthy` event. A bad image during an upgrade is still reverted by automatic rollback. The PostgreSQL pod-0 is deleted only when it is `Pending` on an outdated StatefulSet revision (the blocked-rollout case the rule was written for), not when it is unschedulable on the current spec, which deleted it every 2 minutes forever.
- Docs: v0.11.0 runs pulse-agent and pulse-ui v2.35.0 with no operator change. The agent applies migrations 038–040 on start (forward-only), and `adminUsers` now also gates monitor resume and memory import, correction and deletion.

## v0.11.0 (2026-10-22)

Paired with pulse-agent v2.34.0 and pulse-ui v2.34.0. No CRD or RBAC changes. **Behaviour changes on upgrade:** the PostgreSQL NetworkPolicy now applies (its selector used to match no pod), admitting only the agent and, when enabled, the Temporal server; and turning off `spec.agent.mcp.enabled`, `spec.temporal.enabled` or `spec.temporal.ui` now removes those components instead of leaving them running. Pull requests #89–#99.

### Security
- Built with Go 1.26.10 for the `crypto/x509` advisory GO-2026-6809, flagged by govulncheck and the image scan in 1.26.9

### Fixed
- The PostgreSQL NetworkPolicy selected pods by an `app` label the StatefulSet never sets, so it isolated nothing. It now selects the StatefulSet's own `app.kubernetes.io/*` labels, and a test checks the selector against the pod template the operator actually renders
- The UI NetworkPolicy no longer admits `openshift-user-workload-monitoring` on 8080/8443; nothing there scrapes the UI
- The UI NetworkPolicy admits a router running on the host network (`policy-group.network.openshift.io/host-network`), the default IngressController setup on bare metal, vSphere and single-node clusters. Only the pod-network router namespace was admitted, so on those clusters the Route reached the UI pod and was dropped
- Scaling the UI to one replica deletes the PodDisruptionBudget it no longer needs (a one-replica PDB with `minAvailable: 1` blocks node drains)
- Turning `spec.agent.mcp.enabled` off removes the MCP server's Deployment, Service, NetworkPolicy, ServiceAccount, ClusterRole and ClusterRoleBinding. They previously kept running, with cluster-wide read still bound
- Turning `spec.temporal.enabled` off removes the Temporal server and Web UI; turning `spec.temporal.ui` off removes the Web UI. History is in PostgreSQL and survives
- CR deletion no longer hangs on clusters without the OAuthClient API: "no such kind" is treated as already gone instead of holding the finalizer
- The finalizer no longer deletes a same-named cluster-scoped object whose owner annotation names a different CR

## v0.10.0 (2026-10-18)

Paired with pulse-agent v2.33.0 and pulse-ui v2.33.0. RBAC-only release: no CRD changes.

### Fixed
- The agent's ClusterRole also grants read-only `get`/`list` on ControllerRevisions, Argo CD Applications and MachineConfigPools: StatefulSet/DaemonSet rollouts and GitOps syncs in "what changed before this incident" (pulse-agent #164), and the maintenance-blocker scanner (pulse-agent #165)
- The agent's ClusterRole grants read-only `get`/`list` on ClusterOperators and ClusterVersions (`config.openshift.io`), CustomResourceDefinitions and Routes. Without them the monitor's degraded-operators scanner, stuck-CRD check and upgrade and route-certificate inbox generators got 403 on every scan of a default install. The operator's own role gains read on CRDs so it can grant it without `escalate`. Secrets stay opt-in (`spec.agent.allowSecretAccess`)

## v0.9.0 (2026-10-17)

### Added
- `spec.render` (off by default) deploys the dashboard preview service from pulse-ui v2.32.0. The agent's view designer uses it to see a draft dashboard, rendered with the requesting user's own token, before saving it (#92). It creates:
  - a `{name}-render` Deployment and Service, with no ServiceAccount token mounted
  - a `{name}-render-token` Secret shared with the agent (`PULSE_AGENT_RENDER_URL`/`PULSE_AGENT_RENDER_TOKEN`)
  - a render-only nginx listener on the UI pod (port 8081): static UI and user-token proxies only, with `/api/agent/` returning 404
  - NetworkPolicies limiting the render pod to agent ingress and UI-render-port plus DNS egress

  Turning it off removes all of it. With render off the generated nginx config is unchanged, so upgrading does not roll the UI pods.

### Changed

- Require Go 1.26.9 and update `golang.org/x/net` to 0.60.0 with its required dependencies to address the October HTTP/TLS security findings. Source changes and CI are not evidence of a published image or a deployed upgrade.
- Integrate controller-runtime 0.25.2 and coordinated dependency/image updates; group Kubernetes module updates in Dependabot.
- Permit enabled Temporal pods through the scoped PostgreSQL ingress policy and avoid nginx Secret updates for unchanged configuration.
- Add an explicit-context cluster acceptance runner with optional disposable-namespace probes and mocked runner tests. Real cluster acceptance remains a separate required observation.

- The Temporal config init container copies with `cp -r` rather than `cp -a`. An arbitrary UID cannot chown the copies, so `-a` fails to preserve ownership on every file; busybox only warns, but GNU coreutils exits non-zero — which would hard-fail the init container under a `spec.temporal.image` override built on a coreutils base
- The envtest for that Deployment now asserts the two halves are wired *to each other* — the server container mounts the same volume the init container populates, over the path it reads — instead of checking each half in isolation, which is how a disconnected pair passed CI
- The same by-name assertion applied to the Temporal UI Deployment (v0.8.3), which was pinned by index and length: a volume renamed on one side alone leaves the mount pointing at nothing and the pod unschedulable, and "one volume, one mount, right path" is satisfied by two halves that never refer to each other

## v0.8.3 (2026-09-01)

### Fixed
- The Temporal UI pod crash-looped on OpenShift with `unable to create open ./config/docker.yaml: permission denied` — the image renders its config into a directory owned by its own UID while OpenShift assigns an arbitrary one, the same first-boot failure the server had in v0.6.0. The directory ships empty (the server's holds templates), so a writable emptyDir at `/home/ui-server/config` is the whole fix; no init container needed. Found by enabling `ui: true` on dev05, which is where all three of this family's boot failures have been found

## v0.8.2 (2026-09-01)

### The catalog now carries the whole upgrade graph
- The rendered catalog held a single entry — this release, with one `replaces` edge to the previous tag. That works only if every cluster installs every release: dev05 sat on v0.7.0, was offered a v0.8.1-only catalog whose one edge said "replaces v0.8.0", and OLM correctly reported `AtLatestKnown` at v0.7.0 forever. An upgrade graph with one edge is a graph for exactly one cluster state
- The release workflow now renders every released bundle that exists in the registry, oldest first, and chains `replaces` between consecutive rendered entries (`--print-chain` on the bump script). Bundles predating bundle publishing are skipped with a notice; failing to render the release's own bundle fails the job

## v0.8.1 (2026-09-01)

### Fixed
- `OperatorVersion` in compat.go said `0.7.0` inside the v0.8.0 image — the tag shipped before the constant was bumped, the second time this exact drift has happened (v0.4.0 was the first). The in-repo guard test can only compare against tags that already exist, so by construction it fires one release too late
- The release workflow now refuses to build any image when the constant does not match the tag. The guard test still catches drift on main between releases; the workflow gate catches it at the moment that matters

## v0.8.0 (2026-09-01)

### `spec.temporal.ui` — the workflow audit trail, visible
- `ui: true` under `spec.temporal` deploys the Temporal Web UI (`{name}-temporal-ui`, pinned image) pointed at the CR's own server. Every run's full history — each activity attempt, retry with its backoff, durable timer, approval signal — becomes inspectable without a CLI. Off by default: it is an extra surface, and the agent does not need it to run workflows
- A Service but deliberately **no Route**, with a test asserting none is created. The Temporal UI ships with no authentication and offers a terminate button to anyone who can load it; on a cluster with public Routes that would be an unauthed kill switch for every in-flight fix. `oc port-forward svc/{name}-temporal-ui 8080:8080`, or front it with an oauth-proxy first

### Fixed
- `durableAutoFix` moved to its generated (alphabetical) position in the CRD — hand-placed after the resources block, `make generate manifests` produced a diff and the CRD-sync CI job went red. The generator's output is the spec, not a starting point

## v0.7.0 (2026-09-01)

### `spec.agent.durableAutoFix` — route auto-fix through the durable workflow
- Sets `PULSE_AGENT_DURABLE_AUTOFIX` on the agent Deployment, routing the monitor's autonomous fixes through the agent's Temporal incident workflow (agent v2.29.0). Off by default; requires `spec.temporal.enabled`, and the agent falls back to inline execution when the server is unreachable
- Also resolves the v0.6.0 known-issue note: the "mounts no volumes" symptom was version skew between the deployed operator and a live prototype, not a reconciler bug

## v0.6.1 (2026-09-01)

### `spec.temporal` boots on OpenShift
- Codifies the two first-boot fixes discovered live on dev05 (see v0.6.0's known issue): the config-template init container with its emptyDir mount is now set by the reconciler as one atomic container-list write, and the `CREATEDB` grant ships as a `postgresql-start` script for fresh installs

## v0.6.0 (2026-09-01)

### `spec.temporal` — an operator-managed Temporal for durable plan runs
- The agent gained a Temporal-backed plan execution path (its `docs/TEMPORAL.md`): runs survive pod restarts and `approval_required` phases genuinely wait for a human. That path is inert without a server, and a hand-deployed server is exactly the unmanaged state this operator exists to remove
- `spec.temporal.enabled` provisions `temporalio/auto-setup` (pinned — an unpinned server image would run schema migrations on a reschedule at a moment nobody chose) against the operator's own PostgreSQL: same service, credentials from the same `{name}-pg-auth` secret, `temporal` and `temporal_visibility` databases created on first start
- The agent Deployment receives `PULSE_AGENT_TEMPORAL_HOST={name}-temporal:7233` only when enabled, so the default stays fully inert
- Dev-grade topology by design: one replica, one container, TCP probes with a generous first-boot window for cold schema setup

### Two first-boot failures, found on a live cluster
- The auto-setup image renders config into `/etc/temporal/config`, owned by UID 1000 in the image, while OpenShift assigns an arbitrary UID — the pod crash-looped on "permission denied". A `config-template` init container copies the shipped templates into an `emptyDir` any UID can write
- The app PostgreSQL user has no `CREATEDB`, so schema setup died with `pq: permission denied to create database`. Fixed with a `postgresql-start` script
- Both were prototyped live on the Deployment before being codified, and both are now covered rather than left as tribal knowledge
- Verified end to end on dev05 on 2026-09-01: `pulse-temporal` reaches `1/1 Running`, auto-setup creates `temporal` and `temporal_visibility`, and the frontend, matching and worker services start
- The `CREATEDB` grant rides the PostgreSQL pod template, which is create-only. **Enabling Temporal on an install that already has a PostgreSQL pod needs the one-time grant from the README** — without it the server clears the config-permission error and then crash-loops on `permission denied to create database` instead, which reads like the same bug and is not

> **Known issue (resolved in v0.6.1):** the symptom above was observed on dev05
> while the *live prototype* Deployment patch coexisted with the deployed
> v0.6.0 operator: the operator's reconcile owns the container list and kept
> rewriting it, wiping the prototype's main-container mount while leaving the
> init container and volume — hence "mounts no volumes at all" on the cluster.
> The codified reconciler (10ca82a, shipped in v0.6.1) sets all three pieces:
> the volume, the init container, and the server mount at
> `/etc/temporal/config`, so the deployed operator produces the complete spec.

## v0.5.1 (2026-08-25)

### Two healthy Deployments reporting different versions to users
- The agent and the UI are released as a coordinated pair carrying one version number — pulse-agent v2.26.1 ships alongside pulse-ui v2.26.1 — and nothing enforced that on a cluster. The operator faithfully reconciles whatever `spec.agent.image` and `spec.ui.image` say and had no opinion about whether they agree
- Measured on dev05: `spec.agent.image` v2.25.0 ran against `spec.ui.image` v2.24.0 for weeks. Both Deployments healthy, CI green, CR `Ready`, two surfaces reporting different versions. Nothing was wrong enough to notice
- New `AgentUIVersionsMatch` condition (`internal/controller/skew.go`) compares the two pinned tags. Deliberately a comparison *between the two images*, not against the newest published release: asking "is this the latest?" would put a registry call in the reconcile path, make the answer depend on network reachability, and flag clusters that have legitimately stayed on an older version. Asking "do these two agree?" needs no network and encodes the actual project invariant
- It reports; it does not block. A rollout patches the two images at slightly different moments, so a transient mismatch is normal and clears itself — blocking would wedge the upgrade that resolves the condition. Digest-pinned and untagged references are skipped rather than guessed at, and a registry port (`registry.local:5000/pulse-agent`) is not mistaken for a tag

## v0.5.0 (2026-08-25)

### The CR's trust level never reached the agent
- `spec.agent.trustLevel` had been a no-op on every deployment since the knob shipped: the operator injected `PULSE_AGENT_TRUST_LEVEL`, the agent's settings only bound `PULSE_AGENT_MAX_TRUST_LEVEL`, and both sides defaulting to 2 kept the mismatch invisible. Verified live: CR patched to `trustLevel: 3`, new pod running with `PULSE_AGENT_TRUST_LEVEL=3` in its environment, agent still gating every fix at trust 2
- The operator now emits **both** names from the same CR field, so an older agent image keeps seeing the name it always saw and a fixed agent (>= v2.24.0, which accepts either) finally sees the CR's value
- `OperatorVersion` synced to the released tag; the version-guard test catches the drift on the next push rather than at the next release

## v0.4.2 (2026-08-22)

- Let the agent authenticate the caller so admin endpoints work (#59)

## v0.4.1 (2026-08-21)

- CI builds the OLM catalog, so a tag is a release people can actually install (#57), with the `opm` signature-policy fix that made pulls work (#58)
- `spec.agent.adminUsers`: the CR can name who may change how the agent behaves (#55)
- Base image pinned to a digest predating two curl CVEs (#56)
- Docs: state plainly that this is OpenShift-only, and name one canonical install path (#54)
- `OperatorVersion` constant synced to the released v0.4.0 (#53)

## v0.4.0 (2026-08-19)

- Deployment-lifecycle autonomy: self-heal, agent-version compatibility gate, memory metrics, and upgrade-duration tracking (#49)
- `operator-sdk scorecard` actually runs in CI; CSV spec/status descriptors added (#48)
- `alm-examples` status block no longer shows values the controller never emits (#50)

## v0.3.0 (2026-08-19)

- Per-component status conditions (`AgentReady`, `DatabaseReady`, `UIReady`), self-heal Events, and automatic rollback to the last known-healthy image (#46)
- CI guards for the two live-cluster incidents from that day's OLM rollout (#44)
- `pulse-operator-bundle` and `-catalog` published as public quay.io repos (#45)

## v0.2.0 (2026-08-19)

- Fixed the root cause of every WebSocket connection failure: oauth-proxy request logging (#39)
- Fixed the PostgreSQL pod-0 create/delete storm and the StatefulSet reconcile-conflict loop (#38)
- The agent WS token was readable cluster-wide via the nginx ConfigMap — moved into a Secret
- Leader election disabled: a single-replica Deployment gets no benefit from it (#40)
- `scripts/olm-uninstall.py` for properly uninstalling OLM operators (#41)

## v0.1.0 (2026-08-14)

Initial release: one `OpenShiftPulse` custom resource reconciles the full stack —
AI SRE agent, React UI, and PostgreSQL — on OpenShift 4.12+.
