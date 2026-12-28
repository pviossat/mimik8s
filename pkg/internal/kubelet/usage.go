package kubelet

import (
	"cmp"
	"slices"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

var (
	defaultContainerCPU = resource.MustParse("10m")
	defaultContainerMem = resource.MustParse("16Mi")
)

type usage struct {
	cpuCores   float64
	cpuSeconds float64
	memBytes   int64
}

type containerSample struct {
	name string
	usage
	started time.Time // zero if the container is not running
}

type podSample struct {
	pod *corev1.Pod
	usage
	containers []containerSample
}

type sample struct {
	time     time.Time
	nodeName string
	node     usage
	pods     []podSample
}

// collect samples every pod on the node, with or without a manifest, and every
// other pod that has a PodMetrics manifest, even if the pod does not exist.
func collect(m *manifests.Manifests, pods []*corev1.Pod, meter *cpuMeter, now time.Time) sample {
	meter.mu.Lock()
	defer meter.mu.Unlock()
	defer meter.endScrape(now)

	out := sample{time: now, nodeName: m.Node.Name, node: nodeUsage(m)}
	out.node.cpuSeconds = meter.add("", out.node.cpuCores, meter.start, now)
	for _, pod := range slices.Concat(pods, metricsOnlyPods(m, pods, meter.start)) {
		ps := podSample{pod: pod}
		for _, c := range pod.Spec.Containers {
			cs := containerSample{name: c.Name, usage: containerUsage(m, pod, c), started: containerStartTime(pod, c.Name)}
			cs.cpuSeconds = meter.add(string(pod.UID)+"/"+c.Name, cs.cpuCores, cs.started, now)
			ps.cpuCores += cs.cpuCores
			ps.cpuSeconds += cs.cpuSeconds
			ps.memBytes += cs.memBytes
			ps.containers = append(ps.containers, cs)
		}
		out.pods = append(out.pods, ps)
	}
	slices.SortFunc(out.pods, func(a, b podSample) int {
		return cmp.Or(cmp.Compare(a.pod.Namespace, b.pod.Namespace), cmp.Compare(a.pod.Name, b.pod.Name))
	})
	return out
}

// metricsOnlyPods returns a placeholder pod for each PodMetrics whose pod is
// not on the node. Its containers are the containers of the PodMetrics, running
// since start.
func metricsOnlyPods(m *manifests.Manifests, pods []*corev1.Pod, start time.Time) []*corev1.Pod {
	onNode := make(map[string]bool, len(pods))
	for _, pod := range pods {
		onNode[manifests.PodKey(pod.Namespace, pod.Name)] = true
	}
	var out []*corev1.Pod
	for key, pm := range m.PodMetrics {
		if onNode[key] {
			continue
		}
		pod := &corev1.Pod{}
		pod.Namespace, pod.Name = manifests.SplitPodKey(key)
		pod.UID = types.UID(key) // unique, so that each pod has its own CPU counters
		for _, cm := range pm.Spec.Containers {
			pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: cm.Name})
			pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
				Name:  cm.Name,
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(start)}},
			})
		}
		out = append(out, pod)
	}
	return out
}

// cpuMeter converts CPU rates to cumulative counters. metrics-server calculates
// the CPU usage from the increase between two scrapes. Therefore, a new rate
// must apply only to the time since the last scrape.
type cpuMeter struct {
	start time.Time

	mu         sync.Mutex
	last       time.Time
	totals     map[string]float64
	nextTotals map[string]float64 // totals of the current scrape, without the deleted pods
}

func newCPUMeter(start time.Time) *cpuMeter {
	return &cpuMeter{start: start, last: start, nextTotals: map[string]float64{}}
}

// add updates and returns the counter of a series. For a new series, the rate
// applies from the time since.
func (c *cpuMeter) add(key string, cores float64, since, now time.Time) float64 {
	total, known := c.totals[key]
	from := c.last
	if !known {
		from = since
	}
	if !from.IsZero() {
		total += cores * max(0, now.Sub(from).Seconds())
	}
	c.nextTotals[key] = total
	return total
}

func (c *cpuMeter) endScrape(now time.Time) {
	c.totals, c.nextTotals = c.nextTotals, map[string]float64{}
	if now.After(c.last) {
		c.last = now
	}
}

func nodeUsage(m *manifests.Manifests) usage {
	st := m.Node.Status
	return newUsage(m.NodeUsage,
		firstNonZero(st.Allocatable.Cpu(), st.Capacity.Cpu()),
		firstNonZero(st.Allocatable.Memory(), st.Capacity.Memory()))
}

func containerUsage(m *manifests.Manifests, pod *corev1.Pod, c corev1.Container) usage {
	var declared v1alpha1.Usage
	if pm := m.PodMetrics[manifests.PodKey(pod.Namespace, pod.Name)]; pm != nil {
		for _, cm := range pm.Spec.Containers {
			if cm.Name == c.Name {
				declared = cm.Usage
			}
		}
	}
	return newUsage(declared,
		firstNonZero(c.Resources.Requests.Cpu(), c.Resources.Limits.Cpu(), &defaultContainerCPU),
		firstNonZero(c.Resources.Requests.Memory(), c.Resources.Limits.Memory(), &defaultContainerMem))
}

func containerStartTime(pod *corev1.Pod, name string) time.Time {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == name && cs.State.Running != nil {
			return cs.State.Running.StartedAt.Time
		}
	}
	return time.Time{}
}

// newUsage returns the declared usage. cpu and mem are the defaults for omitted
// resources. A declared zero is not replaced.
func newUsage(declared v1alpha1.Usage, cpu, mem *resource.Quantity) usage {
	cpu, mem = cmp.Or(declared.CPU, cpu), cmp.Or(declared.Memory, mem)
	return usage{cpuCores: cpu.AsApproximateFloat64(), memBytes: mem.Value()}
}

// firstNonZero returns the first nonzero quantity, or the last quantity if all
// are zero.
func firstNonZero(qs ...*resource.Quantity) *resource.Quantity {
	for _, q := range qs {
		if !q.IsZero() {
			return q
		}
	}
	return qs[len(qs)-1]
}
