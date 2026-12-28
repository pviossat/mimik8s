// Package kubelet serves the kubelet metrics endpoint.
package kubelet

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

// metricsServer serves the kubelet paths that metrics-server scrapes.
type metricsServer struct {
	manifests func() *manifests.Manifests
	pods      func() []*corev1.Pod
	meter     *cpuMeter
}

func (ms *metricsServer) sample() sample {
	return collect(ms.manifests(), ms.pods(), ms.meter, time.Now())
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		klog.V(2).Infof("Metrics request %s %q from %s", req.Method, req.URL.Path, req.RemoteAddr)
		h.ServeHTTP(w, req)
	})
}

// Serve serves the metrics of the node and of its pods on ln until ctx is done.
func Serve(ctx context.Context, ln net.Listener, cert tls.Certificate, current func() *manifests.Manifests, pods func() []*corev1.Pod) error {
	ms := &metricsServer{manifests: current, pods: pods, meter: newCPUMeter(time.Now())}

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics/resource", ms.handleResource)
	mux.HandleFunc("/stats/summary", ms.handleSummary)

	srv := &http.Server{
		Handler:           logRequests(mux),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 10 * time.Second,
	}

	stopped := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		stopped <- srv.Shutdown(shutCtx)
	})
	klog.Infof("Metrics endpoint serving on %s", ln.Addr())
	// Cert and key come from TLSConfig, so the file arguments are empty.
	err := srv.ServeTLS(ln, "", "")
	if stop() || !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}
