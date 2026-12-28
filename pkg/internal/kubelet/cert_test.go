package kubelet

import (
	"context"
	"strings"
	"testing"

	certv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWaitForCertificate(t *testing.T) {
	csr := func(st certv1.CertificateSigningRequestStatus) *certv1.CertificateSigningRequest {
		return &certv1.CertificateSigningRequest{ObjectMeta: metav1.ObjectMeta{Name: "c"}, Status: st}
	}
	got, err := waitForCertificate(context.Background(), fake.NewSimpleClientset(csr(certv1.CertificateSigningRequestStatus{Certificate: []byte("pem")})), "c")
	if err != nil || string(got) != "pem" {
		t.Errorf("issued: got %q, %v", got, err)
	}
	for _, c := range []certv1.RequestConditionType{certv1.CertificateDenied, certv1.CertificateFailed} {
		cs := fake.NewSimpleClientset(csr(certv1.CertificateSigningRequestStatus{
			Conditions: []certv1.CertificateSigningRequestCondition{{Type: c, Message: "because"}},
		}))
		_, err := waitForCertificate(context.Background(), cs, "c")
		if err == nil || !strings.Contains(err.Error(), string(c)) || !strings.Contains(err.Error(), "because") {
			t.Errorf("%s: error = %v", c, err)
		}
	}
}
