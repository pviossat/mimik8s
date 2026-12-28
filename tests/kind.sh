# Helpers to manage the kind cluster, to be sourced. Shared by lib.sh and
# `make test-cluster`.

CLUSTER="${CLUSTER:-mimik8s-e2e}"
# The kind worker of ensure_cluster_with_node, named as the node of the examples to try them on it.
EXISTING_NODE="mimik8s-node-0"
# A node that only exists once mimik8s creates it.
CREATED_NODE="mimik8s-node-1"

# Pick a container runtime for kind. Prefer docker, fall back to podman.
if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
	if command -v podman >/dev/null 2>&1; then
		export KIND_EXPERIMENTAL_PROVIDER=podman
	fi
fi

cluster_exists() { kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; }

# The functions ensure_* also point kubectl at the cluster, with the contexts of
# set_contexts.

# install_test_addons: installs or updates the controllers used by the tests.
# Keep both workloads on the control-plane node: an emulated node cannot run containers.
install_test_addons() {
	helm repo add kubelet-csr-approver https://postfinance.github.io/kubelet-csr-approver --force-update
	helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server/ --force-update
	helm repo update

	# The test nodes have kind and mimik8s names and addresses, so allow those SANs and
	# skip DNS resolution checks. These settings are only for the disposable test cluster.
	helm upgrade --install kubelet-csr-approver kubelet-csr-approver/kubelet-csr-approver \
		--namespace kube-system \
		--set 'providerRegex=.*' \
		--set 'providerIpPrefixes[0]=172.16.0.0/12' \
		--set 'providerIpPrefixes[1]=10.0.0.0/8' \
		--set bypassDnsResolution=true \
		--set bypassHostnameCheck=true \
		--set allowedDnsNames=10 \
		--set replicas=1 \
		--set leaderElection=false \
		--set-json 'nodeSelector={"node-role.kubernetes.io/control-plane":""}'

	helm upgrade --install metrics-server metrics-server/metrics-server \
		--namespace kube-system \
		--set 'args[0]=--kubelet-insecure-tls' \
		--set-json 'nodeSelector={"node-role.kubernetes.io/control-plane":""}' \
		--set-json 'tolerations=[{"key":"node-role.kubernetes.io/control-plane","operator":"Exists","effect":"NoSchedule"}]'
}

# ensure_cluster: creates the kind cluster, unless it already exists.
ensure_cluster() {
	if ! cluster_exists; then
		kind create cluster --name "$CLUSTER" --wait 120s
	fi
	kind export kubeconfig --name "$CLUSTER"
	set_contexts
	install_test_addons
}

# ensure_cluster_with_node: same, but the cluster has a kind worker named $EXISTING_NODE, for
# mimik8s to adopt.
ensure_cluster_with_node() {
	local worker="$CLUSTER-worker"

	if ! cluster_exists; then
		kind create cluster --name "$CLUSTER" --wait 120s --config - <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
  - role: worker
    kubeadmConfigPatches:
      - |
        kind: JoinConfiguration
        nodeRegistration:
          name: $EXISTING_NODE
EOF
	elif ! kind get nodes --name "$CLUSTER" 2>/dev/null | grep -qx "$worker"; then
		# kind cannot add a node to an existing cluster.
		echo "kind cluster $CLUSTER exists without a worker: delete it first (kind delete cluster --name $CLUSTER)" >&2
		return 1
	fi
	kind export kubeconfig --name "$CLUSTER"
	set_contexts
	install_test_addons
}

# set_contexts: creates or refreshes the kubectl contexts, all with the admin credentials
# of the cluster, which change with each cluster:
#   admin           the admin itself, and the current context
#   created-node    impersonates $CREATED_NODE
#   existing-node   impersonates $EXISTING_NODE
# They replace the context kind-$CLUSTER, and any context of the same name.
set_contexts() {
	local target="${KUBECONFIG:-$HOME/.kube/config}" admin="kind-$CLUSTER" tmp
	target="${target%%:*}"
	tmp="$(mktemp -d)"

	# kubectl config cannot set as-groups: merge a kubeconfig that has it. The first
	# file wins. The users have the name of the cluster, to not replace unrelated ones.
	kubectl config view --raw --minify --flatten --context "$admin" -o json \
		| jq --arg admin "$admin" --arg created "$CREATED_NODE" --arg existing "$EXISTING_NODE" '
			.users[0].user as $creds
			| def node($context; $node):
				{context: $context, name: ($admin + "-" + $context),
				 user: ($creds + {as: ("system:node:" + $node), "as-groups": ["system:nodes"]})};
			[{context: "admin", name: $admin, user: $creds},
			 node("created-node"; $created), node("existing-node"; $existing)] as $ids
			| .users = [$ids[] | {name, user}]
			| .contexts = [$ids[] | {name: .context, context: {cluster: $admin, user: .name}}]
			| .["current-context"] = "admin"' >"$tmp/contexts"
	KUBECONFIG="$tmp/contexts:$target" kubectl config view --raw --flatten >"$tmp/merged"
	KUBECONFIG="$tmp/merged" kubectl config delete-context "$admin" >/dev/null
	cat "$tmp/merged" >"$target"
	rm -r "$tmp"
	echo "Set the kubectl contexts admin (current), created-node ($CREATED_NODE) and existing-node ($EXISTING_NODE)"
}

# delete_cluster: deletes the kind cluster, and the contexts and users of set_contexts
# that still belong to it. kind only removes the entries named kind-$CLUSTER.
delete_cluster() {
	local config context user
	config="$(kubectl config view -o json)"
	for context in $(jq -r --arg c "kind-$CLUSTER" '.contexts[]? | select(.context.cluster == $c) | .name' <<<"$config"); do
		if [ "$(jq -r '.["current-context"]' <<<"$config")" = "$context" ]; then
			kubectl config unset current-context >/dev/null
		fi
		kubectl config delete-context "$context" >/dev/null
	done
	for user in $(jq -r --arg c "kind-$CLUSTER" '.users[]?.name | select(. == ($c + "-created-node", $c + "-existing-node"))' <<<"$config"); do
		kubectl config delete-user "$user" >/dev/null
	done
	kind delete cluster --name "$CLUSTER"
}
