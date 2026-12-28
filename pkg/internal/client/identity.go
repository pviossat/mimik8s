package client

import (
	"context"
	"fmt"
	"slices"
	"strings"

	authnv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

const (
	NodeUserPrefix = "system:node:"
	NodesGroup     = "system:nodes"
)

// CheckIdentity asks the API server for the identity of the credentials, and
// reports whether it is the identity of the node. It returns an error for the
// identity of another node. It accepts any other identity, but NodeRestriction
// does not apply to it.
func CheckIdentity(ctx context.Context, cs kubernetes.Interface, nodeName string) (asNode bool, err error) {
	review, err := cs.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authnv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return false, fmt.Errorf("check the identity of the credentials: %w", err)
	}
	user := review.Status.UserInfo
	name, ok := strings.CutPrefix(user.Username, NodeUserPrefix)
	if !ok || !slices.Contains(user.Groups, NodesGroup) {
		klog.Warningf("running as %q, not as the node: the API server does not restrict mimik8s as it does a kubelet", user.Username)
		return false, nil
	}
	if name != nodeName {
		return false, fmt.Errorf("the credentials belong to node %q, but the manifests describe node %q: select others with --kube-config or --context", name, nodeName)
	}
	klog.Infof("Running as %s", user.Username)
	return true, nil
}
