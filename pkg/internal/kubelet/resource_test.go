package kubelet

import (
	"math"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func testManifests() *manifests.Manifests {
	m := &manifests.Manifests{Node: testutil.Node()}
	m.Node.Status.Allocatable = corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("2"),
		corev1.ResourceMemory: resource.MustParse("1Mi"),
	}
	return m
}

func at(seconds float64) time.Time { return time.Unix(1700000000, int64(seconds*1e9)) }

func quantity(s string) *resource.Quantity {
	q := resource.MustParse(s)
	return &q
}

func podMetrics(containers ...v1alpha1.ContainerMetrics) *v1alpha1.PodMetrics {
	return &v1alpha1.PodMetrics{Spec: v1alpha1.PodMetricsSpec{Containers: containers}}
}

// livePod returns a Running pod that started at 0.5 s.
func livePod(ns, name string, extra ...corev1.Container) *corev1.Pod {
	p := testutil.Pod(name)
	p.Namespace, p.UID = ns, types.UID(ns+"-"+name)
	p.Spec.Containers = append(p.Spec.Containers, extra...)
	p.Status = podpatch.RunningAt(p, metav1.NewTime(at(0.5)))
	return p
}

// TestResourceMetricsFormat checks the values and the order: families sorted by
// name, label names sorted, and samples sorted by label values.
func TestResourceMetricsFormat(t *testing.T) {
	podB := livePod("kube-system", "b")
	podA := livePod("default", "a", corev1.Container{
		Name: "aux",
		Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("250m"),
			corev1.ResourceMemory: resource.MustParse("1Ki"),
		}},
	})
	s := collect(testManifests(), []*corev1.Pod{podB, podA}, newCPUMeter(at(0.5)), at(10.5))

	var samples []string
	for _, line := range strings.Split(resourceMetrics(s), "\n") {
		if !strings.HasPrefix(line, "#") && !strings.Contains(line, "swap") {
			samples = append(samples, line)
		}
	}
	got := strings.Join(samples, "\n")
	want := `container_cpu_usage_seconds_total{container="aux",namespace="default",pod="a"} 2.5 1700000010500
container_cpu_usage_seconds_total{container="main",namespace="default",pod="a"} 0.1 1700000010500
container_cpu_usage_seconds_total{container="main",namespace="kube-system",pod="b"} 0.1 1700000010500
container_memory_working_set_bytes{container="aux",namespace="default",pod="a"} 1024 1700000010500
container_memory_working_set_bytes{container="main",namespace="default",pod="a"} 1.6777216e+07 1700000010500
container_memory_working_set_bytes{container="main",namespace="kube-system",pod="b"} 1.6777216e+07 1700000010500
container_start_time_seconds{container="aux",namespace="default",pod="a"} 1.7000000005e+09
container_start_time_seconds{container="main",namespace="default",pod="a"} 1.7000000005e+09
container_start_time_seconds{container="main",namespace="kube-system",pod="b"} 1.7000000005e+09
node_cpu_usage_seconds_total 20 1700000010500
node_memory_working_set_bytes 1.048576e+06 1700000010500
pod_cpu_usage_seconds_total{namespace="default",pod="a"} 2.6 1700000010500
pod_cpu_usage_seconds_total{namespace="kube-system",pod="b"} 0.1 1700000010500
pod_memory_working_set_bytes{namespace="default",pod="a"} 1.677824e+07 1700000010500
pod_memory_working_set_bytes{namespace="kube-system",pod="b"} 1.6777216e+07 1700000010500
resource_scrape_error 0
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestCPUCountersFollowTheRate checks that a changed usage only counts since the
// last scrape: metrics-server derives the cores from the increase.
func TestCPUCountersFollowTheRate(t *testing.T) {
	m := testManifests()
	pod := livePod("default", "a")
	meter := newCPUMeter(at(0))
	setUsage := func(cores string) {
		m.NodeUsage = v1alpha1.Usage{CPU: quantity(cores)}
		m.PodMetrics = map[string]*v1alpha1.PodMetrics{"default/a": podMetrics(v1alpha1.ContainerMetrics{Name: "main", Usage: m.NodeUsage})}
	}
	setUsage("2")
	last := collect(m, []*corev1.Pod{pod}, meter, at(1000))
	for i, tt := range []struct {
		cores string
		want  float64
	}{{"2", 2}, {"4", 4}, {"1", 1}} {
		setUsage(tt.cores)
		got := collect(m, []*corev1.Pod{pod}, meter, at(1000+10*float64(i+1)))
		if rate := (got.node.cpuSeconds - last.node.cpuSeconds) / 10; math.Abs(rate-tt.want) > 1e-6 {
			t.Errorf("node at %s cores: rate = %v", tt.cores, rate)
		}
		if rate := (got.pods[0].cpuSeconds - last.pods[0].cpuSeconds) / 10; math.Abs(rate-tt.want) > 1e-6 {
			t.Errorf("pod at %s cores: rate = %v", tt.cores, rate)
		}
		last = got
	}
}

// TestPodMetricsWithoutPod checks that a PodMetrics is served when its pod is not
// on the node, and that a pod on the node is served once.
func TestPodMetricsWithoutPod(t *testing.T) {
	container := func(name, cpu string) v1alpha1.ContainerMetrics {
		return v1alpha1.ContainerMetrics{Name: name, Usage: v1alpha1.Usage{CPU: quantity(cpu), Memory: quantity("1Ki")}}
	}
	m := testManifests()
	m.PodMetrics = map[string]*v1alpha1.PodMetrics{
		"default/a": podMetrics(container("main", "1")),
		"other/x":   podMetrics(container("c", "2"), container("d", "1")),
		"other/y":   podMetrics(container("c", "4")),
	}
	pods := []*corev1.Pod{livePod("default", "a")}
	meter := newCPUMeter(at(0.5))
	collect(m, pods, meter, at(10.5))
	out := resourceMetrics(collect(m, pods, meter, at(20.5)))
	for _, want := range []string{
		`pod_cpu_usage_seconds_total{namespace="default",pod="a"} 20 `,
		`container_cpu_usage_seconds_total{container="c",namespace="other",pod="x"} 40 `,
		`container_start_time_seconds{container="c",namespace="other",pod="x"} 1.7000000005e+09`,
		`pod_cpu_usage_seconds_total{namespace="other",pod="x"} 60 `,
		`pod_memory_working_set_bytes{namespace="other",pod="x"} 2048 `,
		`pod_cpu_usage_seconds_total{namespace="other",pod="y"} 80 `,
	} {
		if n := strings.Count(out, "\n"+want); n != 1 {
			t.Errorf("%q served %d times, want once in:\n%s", want, n, out)
		}
	}
}

// TestPartialUsage checks that an omitted resource falls back to its default, and
// that a declared zero does not.
func TestPartialUsage(t *testing.T) {
	for _, tt := range []struct {
		name            string
		declared        v1alpha1.Usage
		node, container usage
	}{
		{"none", v1alpha1.Usage{}, usage{cpuCores: 2, memBytes: 1 << 20}, usage{cpuCores: 0.01, memBytes: 16 << 20}},
		{"cpu only", v1alpha1.Usage{CPU: quantity("3")}, usage{cpuCores: 3, memBytes: 1 << 20}, usage{cpuCores: 3, memBytes: 16 << 20}},
		{"zero memory", v1alpha1.Usage{Memory: quantity("0")}, usage{cpuCores: 2}, usage{cpuCores: 0.01}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testManifests()
			m.NodeUsage = tt.declared
			m.PodMetrics = map[string]*v1alpha1.PodMetrics{"default/a": podMetrics(v1alpha1.ContainerMetrics{Name: "main", Usage: tt.declared})}
			if got := nodeUsage(m); got != tt.node {
				t.Errorf("node = %+v, want %+v", got, tt.node)
			}
			pod := livePod("default", "a")
			if got := containerUsage(m, pod, pod.Spec.Containers[0]); got != tt.container {
				t.Errorf("container = %+v, want %+v", got, tt.container)
			}
		})
	}
}

func TestSummary(t *testing.T) {
	s := newSummary(collect(testManifests(), []*corev1.Pod{livePod("default", "a")}, newCPUMeter(at(0.5)), at(10.5)))
	if s.Node.NodeName != "n" || s.Node.CPU.UsageNanoCores != 2e9 || s.Node.CPU.UsageCoreNanoSeconds != 20e9 {
		t.Errorf("node = %+v", s.Node)
	}
	if len(s.Pods) != 1 || s.Pods[0].PodRef != (podRef{Name: "a", Namespace: "default", UID: "default-a"}) ||
		s.Pods[0].CPU.UsageNanoCores != 1e7 || s.Pods[0].Containers[0].Memory.WorkingSetBytes != 16<<20 {
		t.Errorf("pods = %+v", s.Pods)
	}
}
