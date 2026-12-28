package client

import (
	"context"
	"strings"
	"testing"

	authnv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestCheckIdentity(t *testing.T) {
	tests := []struct {
		name    string
		user    authnv1.UserInfo
		want    bool
		wantErr string
	}{
		{"the node", authnv1.UserInfo{Username: "system:node:n", Groups: []string{"system:nodes"}}, true, ""},
		{"another node", authnv1.UserInfo{Username: "system:node:m", Groups: []string{"system:nodes"}}, false, `belong to node "m"`},
		{"node user without the group", authnv1.UserInfo{Username: "system:node:n"}, false, ""},
		{"admin", authnv1.UserInfo{Username: "kubernetes-admin", Groups: []string{"system:masters"}}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := fake.NewSimpleClientset()
			cs.PrependReactor("create", "selfsubjectreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, &authnv1.SelfSubjectReview{Status: authnv1.SelfSubjectReviewStatus{UserInfo: tt.user}}, nil
			})
			got, err := CheckIdentity(context.Background(), cs, "n")
			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("asNode = %v, want %v", got, tt.want)
			}
		})
	}
}
