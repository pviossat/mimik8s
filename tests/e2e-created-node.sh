#!/usr/bin/env bash
# End-to-end test of mimik8s on a node that it creates, without a kubelet: the node and
# its pods are Ready, the metrics are served, and changes of the manifests are applied.
# See lib.sh for the environment variables and the requirements.

set -euo pipefail

CLUSTER_SETUP=ensure_cluster
CONTEXT=created-node
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

SCHEDULED="e2e-scheduled"

# edit_manifest FILE SED_EXPR -> edits a watched manifest with an atomic rename.
edit_manifest() {
	sed "$2" "$MANIFESTS/$1" >"$TMP/edit.tmp"
	mv "$TMP/edit.tmp" "$MANIFESTS/$1"
}

log "mimik8s requests a serving certificate from the cluster"
start_mimik8s --listen "$LISTEN" --request-serving-cert
pending_csr() { grep -o "CSR mimik8s-serving-$NODE-[a-z0-9]* pending" "$LOG" | head -1 | cut -d' ' -f2; }
wait_change "pending CSR" "" 30 pending_csr
csr="$(pending_csr)"
kc certificate approve "$csr" >/dev/null
pass "$csr approved"

log "The node and the mirror pod are Ready"
wait_eq "node Ready" True 30 node_field "$READY"
expect_eq "node managed annotation and capacity" \
	"$(node_field '[.metadata.annotations["mimik8s.sh/managed"], .status.capacity.pods]')" '["owned","400"]'
wait_eq "mirror pod" '["Running","True","10.0.0.42"]' 30 pod_field "$POD" "[.status.phase, ($READY), .status.podIP]"
pass "node and mirror pod Ready"

log "A pod that the scheduler puts on the node is Ready"
kc apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $SCHEDULED
  namespace: $NS
  labels: {app: $SCHEDULED}
spec:
  nodeSelector: {node-type: mimik8s}
  containers:
    - name: main
      image: registry.k8s.io/pause:3.10
YAML
wait_eq "scheduled pod" "[\"$NODE\",\"Running\",\"True\"]" 60 \
	pod_field "$SCHEDULED" "[.spec.nodeName, .status.phase, ($READY)]"
pass "scheduled pod Ready"

log "The usage is served with a certificate that the cluster CA signed"
kc config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d >"$TMP/ca.crt"
# As metrics-server does, use the InternalIP of the node: the certificate must cover it.
summary="$(curl -sS --fail --max-time 10 --cacert "$TMP/ca.crt" --connect-to "10.0.0.10:10250:$LISTEN" \
	https://10.0.0.10:10250/stats/summary)" || fail "scrape /stats/summary failed"
expect_eq "node name and cpu usage" "$(jq -c '[.node.nodeName, .node.cpu.usageNanoCores]' <<<"$summary")" "[\"$NODE\",1500000000]"
expect_eq "pods in the summary" \
	"$(jq -c --arg ns "$NS" '[.pods[].podRef | select(.namespace==$ns) | .name] | sort' <<<"$summary")" "[\"$SCHEDULED\",\"$POD\"]"
pass "usage served"

log "A changed status is applied in place, a changed label recreates the mirror pod"
uid="$(pod_field "$POD" .metadata.uid)"
edit_manifest pod.yaml 's/10\.0\.0\.42/10.0.0.43/'
wait_eq "podIP, with the same UID" "[\"$uid\",\"10.0.0.43\"]" 10 pod_field "$POD" '[.metadata.uid, .status.podIP]'
edit_manifest pod.yaml 's/app: mimik8s-demo/app: e2e-changed/'
wait_change "mirror pod UID" "$uid" 30 pod_field "$POD" .metadata.uid
wait_eq "recreated mirror pod" '["e2e-changed","10.0.0.43","True",null]' 30 \
	pod_field "$POD" "[.metadata.labels.app, .status.podIP, ($READY), .metadata.deletionTimestamp]"
pass "manifest changes applied"

log "A PodPatch changes the scheduled pod, and is undone when its file is removed"
cat >"$TMP/edit.tmp" <<YAML
apiVersion: mimik8s.sh/v1alpha1
kind: PodPatch
metadata: {name: e2e}
spec:
  namespaces: [$NS]
  selector: {matchLabels: {app: $SCHEDULED}}
  patch:
    metadata:
      annotations: {e2e/added: "yes"}
      finalizers: [mimik8s.sh/e2e]
    status:
      containerStatuses:
        - name: "*"
          ready: false
          state: {waiting: {reason: CrashLoopBackOff}}
YAML
mv "$TMP/edit.tmp" "$MANIFESTS/e2e-patch.yaml"
patched="[($READY), .status.containerStatuses[0].state.waiting.reason, .metadata.annotations[\"e2e/added\"], .metadata.finalizers]"
wait_eq "patched pod" '["False","CrashLoopBackOff","yes",["mimik8s.sh/e2e"]]' 10 pod_field "$SCHEDULED" "$patched"
rm "$MANIFESTS/e2e-patch.yaml"
wait_eq "pod without the patch" '["True",null,null,null]' 10 pod_field "$SCHEDULED" "$patched"
pass "patch applied and undone"

log "A stop cordons and drains the node, deletes the mirror pod and the lease"
stop_mimik8s
expect_eq "exit code" "$STOP_CODE" "0"
expect_eq "mirror pod" "$(pod_field "$POD" .metadata.name)" ""
expect_eq "lease" "$(lease_field .metadata.name)" ""
# The node is kept, cordoned, without the annotations of mimik8s. The scheduled
# pod is drained, as kubectl drain does with the pods that are not mirror pods.
expect_eq "scheduled pod" "$(pod_field "$SCHEDULED" .metadata.name)" ""
expect_eq "node cordoned and cleaned" \
	"$(node_field "[.spec.unschedulable, $TAGS]")" '[true,[]]'
pass "node cordoned and drained, mirror pod and lease deleted"

check_log
log "All checks passed"
