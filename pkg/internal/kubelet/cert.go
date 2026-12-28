package kubelet

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net"
	"time"

	certv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/client"
)

// CertOptions selects the serving certificate: either both files, or a request.
type CertOptions struct {
	CertFile             string
	KeyFile              string
	RequestFromAPIServer bool
}

const csrPollTimeout = 5 * time.Minute

// LoadCert requires valid opts.
func LoadCert(ctx context.Context, cs kubernetes.Interface, node *corev1.Node, opts CertOptions) (tls.Certificate, error) {
	if opts.RequestFromAPIServer {
		return requestServingCert(ctx, cs, node)
	}
	return tls.LoadX509KeyPair(opts.CertFile, opts.KeyFile)
}

func requestServingCert(ctx context.Context, cs kubernetes.Interface, node *corev1.Node) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate key: %w", err)
	}

	dnsNames, ipAddrs := nodeSANs(node)
	tmpl := &x509.CertificateRequest{
		Subject: pkix.Name{
			CommonName:   client.NodeUserPrefix + node.Name,
			Organization: []string{client.NodesGroup},
		},
		DNSNames:    dnsNames,
		IPAddresses: ipAddrs,
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create CSR: %w", err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})

	csr := &certv1.CertificateSigningRequest{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "mimik8s-serving-" + node.Name + "-"},
		Spec: certv1.CertificateSigningRequestSpec{
			Request:    csrPEM,
			SignerName: certv1.KubeletServingSignerName,
			Usages: []certv1.KeyUsage{
				certv1.UsageDigitalSignature,
				certv1.UsageKeyEncipherment,
				certv1.UsageServerAuth,
			},
		},
	}

	created, err := cs.CertificatesV1().CertificateSigningRequests().Create(ctx, csr, metav1.CreateOptions{})
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create CSR: %w", err)
	}
	csrName := created.Name
	klog.Infof("CSR %s submitted (signer %s)", csrName, certv1.KubeletServingSignerName)

	certPEM, err := waitForCertificate(ctx, cs, csrName)
	if err != nil {
		return tls.Certificate{}, err
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("marshal key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return tls.X509KeyPair(certPEM, keyPEM)
}

// waitForCertificate waits until the CSR is approved and the certificate is
// issued. By default, Kubernetes does not approve kubelet-serving CSRs
// automatically.
func waitForCertificate(ctx context.Context, cs kubernetes.Interface, csrName string) ([]byte, error) {
	deadline := time.Now().Add(csrPollTimeout)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	hinted := false
	for {
		got, err := cs.CertificatesV1().CertificateSigningRequests().Get(ctx, csrName, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("get CSR %s: %w", csrName, err)
		}
		if len(got.Status.Certificate) > 0 {
			klog.Infof("CSR %s approved and issued", csrName)
			return got.Status.Certificate, nil
		}
		for _, c := range got.Status.Conditions {
			if c.Type == certv1.CertificateDenied || c.Type == certv1.CertificateFailed {
				return nil, fmt.Errorf("CSR %s is %s: %s: %s", csrName, c.Type, c.Reason, c.Message)
			}
		}
		if !hinted {
			klog.Infof("CSR %s pending. Approve it: kubectl certificate approve %s", csrName, csrName)
			hinted = true
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("CSR %s not issued within %s", csrName, csrPollTimeout)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func nodeSANs(node *corev1.Node) (dnsNames []string, ipAddrs []net.IP) {
	dnsSeen := map[string]bool{}
	addDNS := func(s string) {
		if s != "" && !dnsSeen[s] {
			dnsSeen[s] = true
			dnsNames = append(dnsNames, s)
		}
	}
	addDNS(node.Name)
	for _, addr := range node.Status.Addresses {
		switch addr.Type {
		case corev1.NodeHostName:
			addDNS(addr.Address)
		case corev1.NodeInternalIP, corev1.NodeExternalIP:
			if ip := net.ParseIP(addr.Address); ip != nil {
				ipAddrs = append(ipAddrs, ip)
			}
		}
	}
	return dnsNames, ipAddrs
}
