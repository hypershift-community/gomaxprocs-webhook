# gomaxprocs-webhook

A Kubernetes mutating admission webhook that sets `GOMAXPROCS` on containers
from their CPU limits.

> **Status:** early. This is a seed README describing the intended behavior;
> the API surface (annotations, defaults) is subject to change.

## Why

The Go runtime sizes its scheduler from the number of CPUs visible to the
process. In a container that means the node's CPU count, not the container's
limit, so Go programs routinely run far more OS threads than the limit allows.
The result is throttling, long GC pauses, and noisy tail latency.

Since Go 1.25 the runtime is cgroup-aware by default, but plenty of images are
built with older toolchains and plenty of clusters run them. This webhook
closes that gap for everything: it derives `GOMAXPROCS` from the container's
CPU limit and injects it as an environment variable.

## How it works

1. A `MutatingWebhookConfiguration` routes pod `CREATE` requests to the webhook.
2. For pods that opt in, the webhook computes the effective CPU limit per
   container.
3. If the container does not already set `GOMAXPROCS`, the webhook injects
   `GOMAXPROCS=<ceiling of cpu limit>`.

Opt-in is by annotation on the pod (or its workload template):

```yaml
metadata:
  annotations:
    gomaxprocs.hypershift.io/inject: "true"
```

Containers without a CPU limit are left untouched, and an explicitly set
`GOMAXPROCS` always wins.

## Install

```bash
kubectl apply -k deploy/
```

## Example

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: demo
  annotations:
    gomaxprocs.hypershift.io/inject: "true"
spec:
  containers:
  - name: demo
    image: example/demo:latest
    resources:
      limits:
        cpu: 500m
```

After admission, `demo` runs with `GOMAXPROCS=1`.

## Roadmap

- [ ] Configurable annotation key and default behavior
- [ ] Rounding strategy for fractional CPU limits
- [ ] Deployment manifests with TLS bootstrap
- [ ] Unit tests for the admission path
