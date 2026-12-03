gomaxprocs-webhook
==================

A Kubernetes mutating admission webhook that sets the `GOMAXPROCS` environment
variable on containers in HyperShift hosted control plane namespaces, using
values from a configuration file.

This repository was extracted from `contrib/gomaxprocs-webhook` in
[openshift/hypershift](https://github.com/openshift/hypershift), with its git
history preserved. Pull request numbers such as `#1234` in commit messages from
before the extraction refer to openshift/hypershift. Continuous integration and
image build pipelines are not configured in this repository yet.


Why
---

The Go runtime sizes its scheduler (`GOMAXPROCS`) from the number of CPUs
available to the process, which is usually the node's CPU count. Before Go 1.25
the container's CPU limit is not considered. Go 1.25 and later take a
container's CPU limit into account, but containers without a CPU limit still
get the node-sized value, and many images are built with older toolchains. On large nodes a
Go program can run far more threads than its CPU share allows, which can cause
CPU throttling and higher latency.

This webhook lets cluster administrators set an explicit `GOMAXPROCS` value
per workload and container, without changing the images or workload
definitions that create the Pods.


Overview
--------

The webhook only acts on Pods created in namespaces labeled with
`hypershift.openshift.io/hosted-control-plane: "true"`, and only on Pod
`CREATE` admissions. There is no per-Pod opt-in annotation.

Behavior:
- It never overrides an existing `GOMAXPROCS` env var in a container.
- It applies to both `initContainers` and `containers`.
- It resolves the Pod's top-level owner (for example, it follows
  ReplicaSet → Deployment and Job → CronJob) so configuration entries can name
  the workload that users manage.
- It uses a YAML configuration file, mounted from a ConfigMap, to choose a
  default value, per-workload/container overrides, and explicit exclusions.
- If a container is excluded, no value is injected.
- If no override matches the container and the configuration file has no
  `default`, the process-wide `--default` flag is used when set. Otherwise, no
  value is injected.
- The webhook's failure policy is `Ignore`. If the webhook is unavailable, Pod
  creation proceeds without mutation.


Installation
------------

Prerequisites:
- An OpenShift management cluster running HyperShift, with an existing
  `hypershift` Namespace. The manifests rely on the OpenShift service CA for
  the serving certificate (`service.beta.openshift.io/serving-cert-secret-name`)
  and for the webhook CA bundle (`service.beta.openshift.io/inject-cabundle`).

1) Build and push the image (optional)

If you want to build your own image, run this from the repository root. The
`Dockerfile` uses a builder image from `registry.ci.openshift.org`, which may
require authentication to pull.

```bash
podman build -t <your-registry>/<your-namespace>/gomaxprocs-webhook:latest .
podman push <your-registry>/<your-namespace>/gomaxprocs-webhook:latest
```

2) Point the manifests at your image

The `images:` section of `manifests/kustomization.yaml` references
`quay.io/hypershift/gomaxprocs-webhook:latest`. To use a different image,
update that section, for example:

```bash
(cd manifests && kustomize edit set image gomaxprocs-webhook=<your-image-pull-spec>)
```

3) Edit the configuration

You can edit the initial configuration in `manifests/config.yaml`. See the
[Configuration](#configuration) section below.

4) Deploy with kustomize

```bash
oc apply -k manifests
```

This installs:
- ServiceAccount, ClusterRole, and ClusterRoleBinding
- Service with the serving certificate annotation
- Deployment for the webhook
- `MutatingWebhookConfiguration` targeting namespaces labeled as hosted control planes
- ConfigMap `gomaxprocs-webhook` holding the configuration

5) Verify

```bash
kubectl -n hypershift get deploy,svc,configmap
kubectl get mutatingwebhookconfiguration gomaxprocs-webhook -o yaml | grep namespaceSelector -A3
```


Uninstall
---------

```bash
kubectl delete -k manifests
```

Note: The `hypershift` Namespace is not managed by these manifests and is not
deleted.


Configuration
-------------

The webhook reads its configuration from a file mounted at
`/etc/config/config.yaml`, provided by the `gomaxprocs-webhook` ConfigMap. The
schema:

```yaml
default: "<string>"     # Optional default GOMAXPROCS for all matched containers
overrides:               # Optional per-workload/container overrides
  - workloadKind: Deployment
    workloadName: some-deployment
    containerName: some-container   # exact match
    value: "<string>"
  - workloadKind: Deployment
    workloadName: other-deployment
    containerName: "*"              # wildcard: applies to all containers in the workload
    value: "<string>"
exclusions:              # Optional explicit exclusions (take precedence)
  - workloadKind: Deployment
    workloadName: excluded-deployment
    containerName: excluded-container  # exact match
  - workloadKind: StatefulSet
    workloadName: excluded-statefulset
    containerName: "*"                # wildcard: exclude all containers in the workload
```

`workloadKind` is the kind of the Pod's resolved top-level owner, for example:
- Deployment (for Pods owned by a ReplicaSet that a Deployment owns)
- StatefulSet
- DaemonSet
- Job (when the Job is not owned by a CronJob)
- CronJob (when the Job is owned by a CronJob)
- ReplicaSet (rare; when the ReplicaSet is not owned by a Deployment)

Pods without an owner resolve to an empty workload kind and name, so
overrides and exclusions that name a workload do not match them. In practice,
only the `default` value (or the `--default` flag) applies to them.

Notes:
- `workloadKind` is matched case-insensitively. `workloadName` is matched
  exactly. `containerName` supports exact match and the wildcard `"*"`.
- Matching precedence within a workload:
  - Exclusions win over overrides and defaults.
  - An exact `containerName` override beats a wildcard `"*"` override.
- If an override has an empty `value`, it inherits the `default` (if present).
- The process `--default` flag is used only when no override matches and the
  configuration has no `default`. An override that matches with an empty
  `value` while `default` is also empty results in no injection.
- At startup, the binary checks that the configuration file exists, is
  readable, and contains valid YAML. To run without a configuration file
  intentionally, set `--config-path` to an empty value and rely on `--default`.

The default manifests include this sample `manifests/config.yaml`:

```yaml
# Example configuration
default: "4"
overrides:
- workloadKind: Deployment
  workloadName: kube-apiserver
  containerName: kube-apiserver
  value: "8"
exclusions:
- workloadKind: Job
  workloadName: featuregate-generator
  containerName: "*"
```


Live reload behavior
--------------------

The server reads the configuration file from disk on demand, at most about
once per second. When you update the ConfigMap, the kubelet updates the mounted
file (this can take up to about a minute), and the new configuration is picked
up without restarting the Deployment.

If the file becomes unreadable or contains invalid YAML, the previous
configuration is not kept. Until the file is fixed, overrides and exclusions
are ignored and only the `--default` flag applies; the shipped manifests do not
set `--default`, so no values are injected.


Scope and opting out
--------------------

- The webhook only mutates Pods in namespaces labeled with
  `hypershift.openshift.io/hosted-control-plane: "true"`.
- To opt out at container granularity, either:
  - Set `GOMAXPROCS` explicitly on that container, or
  - Add an entry under `exclusions:` for the container.


CLI flags
---------

These are the most relevant flags for the `serve` command (see `cmd/serve.go`
for the full list and defaults):

- `--metrics-bind-address` (default `:8080`): Metrics endpoint bind address.
- `--health-probe-bind-address` (default `:8081`): Liveness/readiness probe bind address.
- `--cert-dir` (default `/var/run/secrets/serving-cert`): Directory containing TLS cert/key for the webhook server.
- `--port` (default `9443`): Webhook server port.
- `--config-path` (default `/etc/config/config.yaml`): Path to the YAML configuration file.
- `--default` (no default): Fallback `GOMAXPROCS` value when not specified in the config.
- `--log-dev` (default `false`): Enable development logging.
- `--log-level` (default `0`): Verbosity level (0=info, 1=verbose, 2=debug).


Testing in a labeled namespace
------------------------------

```bash
kubectl create ns hcp-test
kubectl label ns hcp-test hypershift.openshift.io/hosted-control-plane=true

cat <<'EOF' | kubectl -n hcp-test apply -f -
apiVersion: v1
kind: Pod
metadata:
  name: go-sleeper
spec:
  containers:
  - name: sleeper
    image: registry.access.redhat.com/ubi9/ubi-minimal
    command: ["bash", "-c", "echo GOMAXPROCS=$GOMAXPROCS; sleep 3600"]
EOF

kubectl -n hcp-test get pod go-sleeper -o jsonpath='{.spec.containers[0].env}' | jq .
```

This Pod has no owner, so only the default applies. With the sample
configuration, the container gets `GOMAXPROCS=4`.


Development
-----------

```bash
make build   # builds bin/gomaxprocs-webhook
make test    # runs go test ./...
make lint    # runs golangci-lint (must be installed separately)
```


License
-------

Apache License 2.0. See [LICENSE](LICENSE).
