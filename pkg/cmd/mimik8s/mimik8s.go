// Package mimik8s implements the mimik8s command-line interface.
package mimik8s

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/client"
	"github.com/pviossat/mimik8s/pkg/internal/kubelet"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/reconciler"
	"github.com/pviossat/mimik8s/pkg/internal/systemd"
)

type options struct {
	manifestsDir string
	kubeConfig   string
	context      string
	listen       string
	port         int32 // parsed from listen; 0 if the kubelet server is disabled
	cert         kubelet.CertOptions

	noKubeletServer bool
	stopKubeletUnit string // empty to leave the kubelet alone
}

func Main() {
	if len(os.Args) > 1 && os.Args[1] == "validate" {
		os.Exit(validate(os.Args[2:], os.Stdout, os.Stderr))
	}

	opts, err := parseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		// parseFlags has already printed the error and the usage.
		os.Exit(2)
	}

	if err := run(opts); err != nil {
		var invalid *manifests.InvalidError
		if errors.As(err, &invalid) {
			reconciler.LogLoadError(err, "")
		} else {
			klog.Errorf("%v", err)
		}
		os.Exit(1)
	}
}

func parseFlags(args []string, output io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("mimik8s", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&opts.manifestsDir, "manifests", "", "directory holding the EmulatedNode, MirrorPod, PodPatch and PodMetrics manifests (required)")
	fs.StringVar(&opts.kubeConfig, "kube-config", "", "path to a kubeconfig file (defaults to the standard loading rules)")
	fs.StringVar(&opts.context, "context", "", "kubeconfig context to use (required: the current context is never used)")
	fs.StringVar(&opts.listen, "listen", ":10250", "address the kubelet metrics endpoint listens on")
	fs.StringVar(&opts.cert.CertFile, "serving-cert", "", "PEM certificate for the metrics endpoint")
	fs.StringVar(&opts.cert.KeyFile, "serving-key", "", "PEM private key for the metrics endpoint")
	fs.BoolVar(&opts.cert.RequestFromAPIServer, "request-serving-cert", false, "request a kubelet-serving certificate from the cluster via the CSR API")
	fs.BoolVar(&opts.noKubeletServer, "no-kubelet-server", false, "do not serve the kubelet metrics endpoint: no serving certificate is needed, and --listen is ignored")
	fs.StringVar(&opts.stopKubeletUnit, "stop-kubelet-unit", "", "systemd `unit` of the kubelet of this machine, such as kubelet.service: stop it while mimik8s runs, and start it when mimik8s stops")
	addVerbosityFlag(fs)
	fs.Usage = func() {
		_, _ = fmt.Fprint(output, "Usage of mimik8s:\n  mimik8s --manifests DIR --context NAME [flags]\n    \tEmulate a node\n  mimik8s validate --manifests DIR [-o json]\n    \tCheck the manifests, without a cluster\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}

	err := opts.validate(fs.Args())
	if err != nil {
		_, _ = fmt.Fprintln(output, err)
		fs.Usage()
		return options{}, err
	}
	return opts, nil
}

// addVerbosityFlag registers only the -v flag of klog.
func addVerbosityFlag(fs *flag.FlagSet) {
	var klogFlags flag.FlagSet
	klog.InitFlags(&klogFlags)
	fs.Var(klogFlags.Lookup("v").Value, "v", "log verbosity `level`: 2 adds reloads, lease renewals and metrics requests, 4 each sync, 6 the API requests")
}

func (o *options) validate(extra []string) error {
	if len(extra) > 0 {
		return fmt.Errorf("unexpected arguments: %v", extra)
	}
	if o.manifestsDir == "" {
		return errors.New("--manifests is required")
	}
	if o.context == "" {
		// The current context can refer to a different cluster that has a real node with the same name.
		return errors.New("--context is required: kubectl config get-contexts lists the contexts")
	}
	if strings.ContainsAny(o.stopKubeletUnit, "*?[") {
		// systemctl would expand the pattern to several units.
		return fmt.Errorf("--stop-kubelet-unit %q: want the name of one unit, not a pattern", o.stopKubeletUnit)
	}
	if o.noKubeletServer {
		if o.cert != (kubelet.CertOptions{}) {
			return errors.New("--no-kubelet-server cannot be used with --serving-cert, --serving-key or --request-serving-cert")
		}
		return nil
	}
	port, err := listenPort(o.listen)
	if err != nil {
		return err
	}
	o.port = port
	return validateCert(o.cert)
}

func validateCert(o kubelet.CertOptions) error {
	fileGiven := o.CertFile != "" || o.KeyFile != ""
	switch {
	case fileGiven && o.RequestFromAPIServer:
		return errors.New("choose either --serving-cert/--serving-key or --request-serving-cert, not both")
	case fileGiven && (o.CertFile == "" || o.KeyFile == ""):
		return errors.New("both --serving-cert and --serving-key are required")
	case !fileGiven && !o.RequestFromAPIServer:
		return errors.New("a serving certificate is required when mimik8s serves the kubelet metrics endpoint: pass --serving-cert/--serving-key or --request-serving-cert, or --no-kubelet-server to not serve the endpoint")
	}
	return nil
}

const restoreTimeout = 30 * time.Second

func run(opts options) error {
	m, err := manifests.Load(opts.manifestsDir)
	if err != nil {
		return err
	}

	cs, err := client.New(opts.kubeConfig, opts.context)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// The first signal cancels ctx and restores the default signal handling.
	// A second signal then terminates the process, even during the restore.
	context.AfterFunc(ctx, stop)

	asNode, err := client.CheckIdentity(ctx, cs, m.Node.Name)
	if err != nil {
		return err
	}

	if opts.stopKubeletUnit != "" {
		// The kubelet holds the default port of the metrics endpoint, so stop it first.
		if err := systemd.Stop(opts.stopKubeletUnit); err != nil {
			// The unit may still stop, such as when Ctrl-C also interrupts systemctl.
			return errors.Join(fmt.Errorf("stop the kubelet: %w", err), startKubelet(opts))
		}
	}

	var ln net.Listener
	var cert tls.Certificate
	if !opts.noKubeletServer {
		ln, cert, err = openEndpoint(ctx, cs, m.Node, opts)
		if err != nil {
			return errors.Join(err, startKubelet(opts))
		}
		defer func() { _ = ln.Close() }()
	}

	r := reconciler.New(cs, m, opts.port, asNode)

	g, gctx := errgroup.WithContext(ctx)
	if !opts.noKubeletServer {
		g.Go(func() error {
			if err := kubelet.Serve(gctx, ln, cert, r.Manifests, r.Pods); err != nil {
				return fmt.Errorf("metrics endpoint: %w", err)
			}
			return nil
		})
	}
	g.Go(func() error { return r.Run(gctx, opts.manifestsDir) })
	err = g.Wait()
	if ctx.Err() != nil {
		err = nil // a signal cancelled ctx, so errors from in-progress calls are expected
	}

	restoreCtx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
	defer cancel()
	if restoreErr := r.Restore(restoreCtx); restoreErr != nil {
		err = errors.Join(err, fmt.Errorf("restore the node and its pods: %w", restoreErr))
	}
	// Start the kubelet last: it would revert changes during the restore.
	return errors.Join(err, startKubelet(opts))
}

// openEndpoint binds the port of the metrics endpoint, before any change to the
// cluster, then loads the serving certificate.
func openEndpoint(ctx context.Context, cs kubernetes.Interface, node *corev1.Node, opts options) (net.Listener, tls.Certificate, error) {
	ln, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("metrics endpoint: %w", err)
	}
	cert, err := kubelet.LoadCert(ctx, cs, node, opts.cert)
	if err != nil {
		_ = ln.Close()
		return nil, tls.Certificate{}, fmt.Errorf("serving certificate: %w", err)
	}
	return ln, cert, nil
}

// startKubelet starts the unit of --stop-kubelet-unit, if any. It does so even if
// the unit did not run before mimik8s: a former run may have been killed.
func startKubelet(opts options) error {
	if opts.stopKubeletUnit == "" {
		return nil
	}
	if err := systemd.Start(opts.stopKubeletUnit); err != nil {
		return fmt.Errorf("start the kubelet: %w", err)
	}
	return nil
}

func listenPort(listen string) (int32, error) {
	_, portStr, err := net.SplitHostPort(listen)
	if err != nil {
		return 0, fmt.Errorf("parse --listen %q: %w", listen, err)
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("parse --listen port %q: want a number from 1 to 65535", portStr)
	}
	return int32(port), nil
}
