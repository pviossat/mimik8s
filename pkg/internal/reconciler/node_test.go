package reconciler

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestSyncNodeAdoptsExistingNode checks that changes made to the file while
// mimik8s was stopped reach the node, and that other labels are kept.
func TestSyncNodeAdoptsExistingNode(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n", Labels: map[string]string{"ext": "keep"}}})
	if err := New(cs, testManifests(t), 10250, false).syncNode(ctx, "n"); err != nil {
		t.Fatal(err)
	}
	got, err := cs.CoreV1().Nodes().Get(ctx, "n", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Labels["k"] != "v" || got.Labels["ext"] != "keep" {
		t.Errorf("labels = %v, want k=v and ext=keep", got.Labels)
	}
}
