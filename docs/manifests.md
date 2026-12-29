# Manifest reference

mimik8s reads its manifests from the directory given by `--manifests`. This page documents all
their fields. [examples](../examples) has a manifest of each kind to start from.

- [EmulatedNode](#emulatednode)
- [MirrorPod](#mirrorpod)
- [PodPatch](#podpatch)
- [PodMetrics](#podmetrics)
- [Pod status](#pod-status): how the `status` of a `MirrorPod` or a `PodPatch` is merged

## EmulatedNode

The node that mimik8s emulates. mimik8s creates it, or adopts it if it already exists.

| Field | Type | Description |
|---|---|---|
| `metadata.name` | string | **Required.** Name of the node. |
| `spec.usage.cpu` | Quantity | CPU usage to serve for the node. Default: the allocatable CPU, then the capacity. |
| `spec.usage.memory` | Quantity | Memory usage to serve for the node. Default: the allocatable memory, then the capacity. |
| `spec.template.metadata` | object | See [Node metadata](#node-metadata). |
| `spec.template.spec` | object | See [Node spec](#node-spec). |
| `spec.template.status` | NodeStatus | See [Node status](#node-status). |

A usage cannot be negative. A usage of `0` is served as zero, not replaced by the default.

### Node metadata

Fields of `spec.template.metadata`. mimik8s leaves the labels, annotations and finalizers that others
set on the node.

| Field | Type | Description |
|---|---|---|
| `labels` | map | Labels to set. See the restriction below. |
| `annotations` | map | Annotations to set. Reserved: `mimik8s.sh/*`, `kubernetes.io/config.mirror`, `kubernetes.io/config.hash`, `kubernetes.io/config.source` and `container.apparmor.security.beta.kubernetes.io/*`. |
| `finalizers` | list of strings | Finalizers to add. |

With the credentials of the node, mimik8s skips, with a warning, the labels that
[NodeRestriction](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#noderestriction)
does not let a node set on itself.

### Node spec

Fields of `spec.template.spec`.

| Field | Type | Description |
|---|---|---|
| `taints` | list of Taint | Applied only when mimik8s creates the node, as a node cannot change its own taints. If they differ later, mimik8s prints a warning. |
| `unschedulable` | boolean | Cordons (`true`) or uncordons (`false`) the node, and reverts the changes of others. Omit it to leave the node as `kubectl cordon` and `kubectl uncordon` set it. |
| `providerID` | string | Can be set only once: it can be filled in later, but not changed. |
| `podCIDRs` | list of strings | Can be set only once, like `providerID`. The first one is also set as `podCIDR`. |

### Node status

`spec.template.status` is a core `NodeStatus`. mimik8s reports the fields that it declares, and leaves
the others as they are. `capacity`, `allocatable` and `nodeInfo` merge by key. Any other field, such as
`addresses` or `images`, is replaced as a whole. The fields below have a particular behavior.

| Field | Behavior |
|---|---|
| `addresses` | metrics-server connects to one of these addresses, in the order of its `--kubelet-preferred-address-types`. The address must route to where mimik8s listens. |
| `daemonEndpoints.kubeletEndpoint.Port` | The port that metrics-server uses with `--kubelet-use-node-status-port`, which its official manifest sets. Otherwise, it uses its own `--kubelet-port`. Default: the port of `--listen`. Omit it with `--no-kubelet-server`, as nothing listens then. The `P` is a capital. |
| `allocatable` | The scheduler uses it, not `capacity`. With the default `LeastAllocated` scoring, a large `allocatable` makes this node the first choice of the scheduler. |
| `conditions` | Merged over healthy conditions, see below. |
| `nodeInfo.kubeletVersion` | Always `mimik8s-<version>`: a value in the manifest is ignored. |

By default, the node reports these conditions:

| Type | Status | Reason |
|---|---|---|
| `Ready` | `True` | `KubeletReady` |
| `MemoryPressure` | `False` | `KubeletHasSufficientMemory` |
| `DiskPressure` | `False` | `KubeletHasNoDiskPressure` |
| `PIDPressure` | `False` | `KubeletHasSufficientPID` |

A condition of the manifest replaces the default one of the same type, or is added. `type` and `status`
are required, and a type can appear only once.

mimik8s always sets `lastHeartbeatTime`. It sets `lastTransitionTime` when the status changes, unless
the manifest declares it.

## MirrorPod

A mirror pod that mimik8s creates on the node, as a kubelet does for a static pod.
[PodPatches](#podpatch) do not apply to it.

| Field | Type | Description |
|---|---|---|
| `metadata.name` | string | **Required.** Name of the pod. |
| `metadata.namespace` | string | Namespace of the pod. Default: `default`. |
| `spec.template.metadata.labels` | map | Labels of the pod. |
| `spec.template.metadata.annotations` | map | Annotations of the pod. Reserved: `mimik8s.sh/*`, `kubernetes.io/config.mirror`, `kubernetes.io/config.hash`, `kubernetes.io/config.source` and `container.apparmor.security.beta.kubernetes.io/*`. |
| `spec.template.metadata.finalizers` | list of strings | Finalizers of the pod. See [Finalizers](#finalizers). |
| `spec.template.spec` | object | **Required.** See [Mirror pod spec](#mirror-pod-spec). |
| `spec.template.status` | PodStatus | Merged over a Running status. See [Pod status](#pod-status). |

### Changing a MirrorPod

| Change | Effect |
|---|---|
| Labels or spec | The pod is deleted and created again, as a node cannot update a pod. |
| Annotations, finalizers or status | The pod is patched in place. What the `MirrorPod` does not declare is removed, whoever set it. |
| `MirrorPod` removed | The pod is deleted. |

A container that is reported as terminated, and that the `restartPolicy` does not let run again, also
makes mimik8s create the pod again when the `MirrorPod` no longer reports it terminated.

If a pod with this name already exists on the node and mimik8s did not create it, mimik8s only
applies the annotations, the finalizers and the status to it. If the pod is on another node, mimik8s
reports an error and tries again.

### Finalizers

`mimik8s.sh/prevent-deletion` keeps the pod Terminating when someone else deletes it. mimik8s removes
it when it deletes the pod itself: when it stops, when the `MirrorPod` is removed, or to create the pod
again. Any other finalizer holds the pod until it is removed from the pod or from the `MirrorPod`.

### Mirror pod spec

Fields of `spec.template.spec`. They have the names, the types and the meaning of the fields of a core
`PodSpec`, but only those that a node may set on a mirror pod exist.

| Field | Type | Description |
|---|---|---|
| `containers` | list | **Required**, at least one. See [Containers](#containers). |
| `initContainers` | list | Same fields as `containers`. A name must be unique across both lists. |
| `volumes` | list | See [Volumes](#volumes). |
| `restartPolicy` | string | `Always`, `OnFailure` or `Never`. |
| `terminationGracePeriodSeconds` | integer | |
| `activeDeadlineSeconds` | integer | |
| `readinessGates` | list of PodReadinessGate | |
| `priorityClassName` | string | Must exist in the cluster. |
| `runtimeClassName` | string | Must exist in the cluster. |
| `nodeSelector` | map | Does not affect the placement, see below. |
| `affinity` | Affinity | Does not affect the placement, see below. |
| `tolerations` | list of Toleration | Does not affect the placement, see below. |
| `topologySpreadConstraints` | list of TopologySpreadConstraint | Does not affect the placement, see below. |
| `schedulerName` | string | Does not affect the placement, see below. |
| `hostNetwork`, `hostPID`, `hostIPC`, `hostUsers` | boolean | |
| `shareProcessNamespace` | boolean | |
| `securityContext` | PodSecurityContext | |
| `os` | PodOS | |
| `hostname`, `subdomain` | string | |
| `setHostnameAsFQDN` | boolean | |
| `hostAliases` | list of HostAlias | |
| `dnsPolicy` | string | |
| `dnsConfig` | PodDNSConfig | |
| `enableServiceLinks` | boolean | |

The pod is already bound to the node, so the scheduling fields do not affect its placement. They still
have effects: the scheduler uses the anti-affinity of the pod when it places other pods, and a
`NoExecute` taint evicts the pod if it does not tolerate the taint.

These core fields do not exist here:

| Field | Reason |
|---|---|
| `nodeName` | mimik8s sets it. |
| `serviceAccountName`, `serviceAccount`, `automountServiceAccountToken` | A mirror pod cannot have a service account. |
| `imagePullSecrets` | A mirror pod cannot refer to a Secret, and mimik8s pulls no image. |
| `resourceClaims` | A mirror pod cannot refer to a claim. |
| `ephemeralContainers`, `schedulingGates` | The API server rejects them on a pod created with a node name. |
| `priority`, `preemptionPolicy` | Computed from `priorityClassName`. |
| `overhead` | Computed from `runtimeClassName`. |

The owner reference cannot be set either: the owner is always the node.

### Containers

Fields of an item of `containers` or `initContainers`.

| Field | Type | Description |
|---|---|---|
| `name` | string | **Required.** |
| `image` | string | **Required.** It is reported, but never pulled. |
| `command`, `args` | list of strings | |
| `workingDir` | string | |
| `ports` | list of ContainerPort | |
| `env[].name` | string | |
| `env[].value` | string | |
| `env[].valueFrom` | object | Only `fieldRef` (ObjectFieldSelector) and `resourceFieldRef` (ResourceFieldSelector). |
| `resources.requests` | map of Quantity | Also the default of the usage in the metrics, see [PodMetrics](#podmetrics). |
| `resources.limits` | map of Quantity | Default of the usage if there is no request. |
| `resizePolicy` | list of ContainerResizePolicy | |
| `restartPolicy` | string | `Always` makes an init container a sidecar. Older clusters reject it on the other containers. |
| `volumeMounts` | list of VolumeMount | |
| `livenessProbe`, `readinessProbe`, `startupProbe` | Probe | Never run. |
| `lifecycle` | Lifecycle | Never run. |
| `terminationMessagePath`, `terminationMessagePolicy` | string | |
| `imagePullPolicy` | string | |
| `securityContext` | SecurityContext | |
| `stdin`, `stdinOnce`, `tty` | boolean | |

These core fields do not exist here: `envFrom`, `secretKeyRef` and `configMapKeyRef`, which read a
Secret or a ConfigMap, and `volumeDevices` and `resources.claims`, which require a claim.

### Volumes

Fields of an item of `volumes`. Only the sources that do not refer to an API object exist.

| Field | Type | Description |
|---|---|---|
| `name` | string | |
| `emptyDir` | EmptyDirVolumeSource | |
| `hostPath` | HostPathVolumeSource | |
| `downwardAPI` | DownwardAPIVolumeSource | |
| `projected.sources[].downwardAPI` | DownwardAPIProjection | The only projected source. |
| `projected.defaultMode` | integer | |
| `nfs` | NFSVolumeSource | |
| `fc` | FCVolumeSource | |
| `image` | ImageVolumeSource | Requires the `ImageVolume` feature gate on older clusters. |

`secret`, `configMap`, `persistentVolumeClaim` and `ephemeral` do not exist here: use an `emptyDir` or a
`hostPath`. `iscsi` and the deprecated in-tree drivers are not supported.

## PodPatch

Changes what mimik8s reports for the pods of the node that match a selector. It does not apply to the
pod of a `MirrorPod`, which declares its own status.

| Field | Type | Description |
|---|---|---|
| `metadata.name` | string | **Required.** It also gives the order in which patches apply. |
| `spec.namespaces` | list of strings | Namespaces of the pods. Default: all. |
| `spec.selector` | LabelSelector | **Required.** `{}` matches every pod on the node without a `MirrorPod`. |
| `spec.patch.metadata.annotations` | map | Annotations to set. Reserved: `mimik8s.sh/*`, `kubernetes.io/config.mirror`, `kubernetes.io/config.hash`, `kubernetes.io/config.source` and `container.apparmor.security.beta.kubernetes.io/*`. |
| `spec.patch.metadata.finalizers` | list of strings | Finalizers to add, unless the pod is already being deleted. |
| `spec.patch.status` | PodStatus | Merged over a Running status. See [Pod status](#pod-status). |

A node can change neither the labels nor the spec of a pod, so a `PodPatch` cannot either.

If several patches match a pod, they apply in the alphabetical order of their names: the last one wins
for an annotation or a status field, and the finalizers add up.

The changes are undone when the `PodPatch` is removed or no longer matches the pod. One cannot be: a
container reported as terminated stays so if the `restartPolicy` of the pod does not let it run again.
Delete the pod to get a running one.

With the phase `Failed` or `Succeeded`, a controller such as a ReplicaSet replaces the pods, and the new
pods match again. mimik8s warns about it.

## PodMetrics

The CPU and memory usage to serve for a pod on the metrics endpoint. It is optional: every pod of the
node has metrics without it.

| Field | Type | Description |
|---|---|---|
| `metadata.name` | string | **Required.** Name of the pod. |
| `metadata.namespace` | string | Namespace of the pod. Default: `default`. |
| `spec.containers` | list | **Required**, at least one. |
| `spec.containers[].name` | string | **Required**, unique in the list. For a pod on the node, it must be the name of one of its containers, otherwise the usage is skipped. |
| `spec.containers[].usage.cpu` | Quantity | CPU usage. |
| `spec.containers[].usage.memory` | Quantity | Memory usage. |

For a container of a pod on the node, a CPU or a memory that is not declared falls back to the request,
then to the limit, then to `10m` of CPU or `16Mi` of memory. A usage cannot be negative. A usage of `0`
is served as zero, not replaced by the default.

The pod can be on another node, or not exist. The containers of the `PodMetrics` are then served as if
they ran since mimik8s started.

## Pod status

The `status` of a `MirrorPod` or a `PodPatch` is a core `PodStatus`. It only declares what to change: it
is merged over the status of a pod whose containers all run:

- `phase` is `Running`, and `startTime` is set.
- The conditions `Initialized`, `ContainersReady`, `Ready` and `PodScheduled` are `True`.
- Each container is running, started and ready.

An omitted field and a `null` keep the value of this status. A zero value, such as `ready: false`,
replaces it.

| Field | Merge |
|---|---|
| `containerStatuses`, `initContainerStatuses`, `ephemeralContainerStatuses` | By container `name`, see below. |
| `conditions` | By `type`. The declared fields replace those of the condition. |
| `podIP`, `podIPs` | Set one, and mimik8s sets the other. If both are set, the first item of `podIPs` must equal `podIP`. |
| `hostIP`, `hostIPs` | Same as `podIP` and `podIPs`. |
| Any other field | Replaced. |

### Container statuses

- `name` is required: the name of a container, or `"*"` for all the containers of the list. Quote it, as
  `*` starts an alias in YAML. The entry of a named container overrides the `"*"` entry.
- The declared fields replace those of the container. `state` is replaced as a whole, as a container has
  only one state.
- The status of a container that the pod does not have is skipped, with a warning.
- If a container is not `ready`, the conditions `Ready` and `ContainersReady` become `False`, unless the
  manifest declares them.

### Restrictions

- `qosClass` cannot be set, as it is immutable, nor can `resourceClaimStatuses`.
- `ephemeralContainerStatuses` cannot be set in a `MirrorPod`, which has no ephemeral container.
- A condition requires a `type`, which can appear only once.
- mimik8s warns about a `phase` other than `Pending`, `Running`, `Succeeded`, `Failed` or `Unknown`, and
  about a condition `status` other than `True`, `False` or `Unknown`.
