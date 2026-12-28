package kubelet

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The resource metrics of a v1.37 Linux kubelet. Swap is reported as zero.
var (
	nodeCPUFamily = promFamily{"node_cpu_usage_seconds_total", "counter",
		"[STABLE] Cumulative cpu time consumed by the node in core-seconds"}
	nodeMemoryFamily = promFamily{"node_memory_working_set_bytes", "gauge",
		"[STABLE] Current working set of the node in bytes"}
	nodeSwapFamily = promFamily{"node_swap_usage_bytes", "gauge",
		"[ALPHA] Current swap usage of the node in bytes. Reported only on non-windows systems"}
	containerCPUFamily = promFamily{"container_cpu_usage_seconds_total", "counter",
		"[STABLE] Cumulative cpu time consumed by the container in core-seconds"}
	containerMemoryFamily = promFamily{"container_memory_working_set_bytes", "gauge",
		"[STABLE] Current working set of the container in bytes"}
	containerSwapFamily = promFamily{"container_swap_usage_bytes", "gauge",
		"[ALPHA] Current amount of the container swap usage in bytes. Reported only on non-windows systems"}
	containerSwapLimitFamily = promFamily{"container_swap_limit_bytes", "gauge",
		"[ALPHA] Current amount of the container swap limit in bytes. Reported only on non-windows systems"}
	containerStartFamily = promFamily{"container_start_time_seconds", "gauge",
		"[STABLE] Start time of the container since unix epoch in seconds"}
	podCPUFamily = promFamily{"pod_cpu_usage_seconds_total", "counter",
		"[STABLE] Cumulative cpu time consumed by the pod in core-seconds"}
	podMemoryFamily = promFamily{"pod_memory_working_set_bytes", "gauge",
		"[STABLE] Current working set of the pod in bytes"}
	podSwapFamily = promFamily{"pod_swap_usage_bytes", "gauge",
		"[ALPHA] Current amount of the pod swap usage in bytes. Reported only on non-windows systems"}
	scrapeErrorFamily = promFamily{"resource_scrape_error", "gauge",
		"[STABLE] 1 if there was an error while getting container metrics, 0 otherwise"}
)

func (ms *metricsServer) handleResource(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8; escaping=underscores")
	_, _ = io.WriteString(w, resourceMetrics(ms.sample()))
}

func resourceMetrics(s sample) string {
	ts := s.time.UnixMilli()
	out := promText{}

	out.add(nodeCPUFamily, nil, s.node.cpuSeconds, ts)
	out.add(nodeMemoryFamily, nil, float64(s.node.memBytes), ts)
	out.add(nodeSwapFamily, nil, 0, ts)

	for _, p := range s.pods {
		podLabels := map[string]string{"namespace": p.pod.Namespace, "pod": p.pod.Name}
		for _, c := range p.containers {
			labels := map[string]string{"container": c.name, "namespace": p.pod.Namespace, "pod": p.pod.Name}
			out.add(containerCPUFamily, labels, c.cpuSeconds, ts)
			out.add(containerMemoryFamily, labels, float64(c.memBytes), ts)
			out.add(containerSwapFamily, labels, 0, ts)
			out.add(containerSwapLimitFamily, labels, 0, ts)
			if !c.started.IsZero() {
				out.add(containerStartFamily, labels, float64(c.started.UnixNano())/float64(time.Second), 0)
			}
		}
		out.add(podCPUFamily, podLabels, p.cpuSeconds, ts)
		out.add(podMemoryFamily, podLabels, float64(p.memBytes), ts)
		out.add(podSwapFamily, podLabels, 0, ts)
	}
	out.add(scrapeErrorFamily, nil, 0, 0)
	return out.String()
}

type promFamily struct{ name, typ, help string }

type promSample struct {
	labelValues []string // in label name order
	line        string
}

// promText renders samples as the Prometheus client library does: each family
// once with its HELP and TYPE lines, families sorted by name, label names
// sorted, and samples sorted by label values.
type promText map[promFamily][]promSample

// A zero ts writes no timestamp.
func (p promText) add(f promFamily, labels map[string]string, value float64, ts int64) {
	names := slices.Sorted(maps.Keys(labels))
	values := make([]string, len(names))
	var b strings.Builder
	b.WriteString(f.name)
	for i, n := range names {
		values[i] = labels[n]
		if i == 0 {
			b.WriteByte('{')
		} else {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s=\"%s\"", n, labelValueEscaper.Replace(labels[n]))
	}
	if len(names) > 0 {
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(value, 'g', -1, 64))
	if ts != 0 {
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(ts, 10))
	}
	p[f] = append(p[f], promSample{labelValues: values, line: b.String()})
}

var (
	labelValueEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
	helpEscaper       = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

func (p promText) String() string {
	families := slices.SortedFunc(maps.Keys(p), func(a, b promFamily) int { return strings.Compare(a.name, b.name) })
	var b strings.Builder
	for _, f := range families {
		samples := p[f]
		slices.SortFunc(samples, func(x, y promSample) int { return slices.Compare(x.labelValues, y.labelValues) })
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, helpEscaper.Replace(f.help), f.name, f.typ)
		for _, s := range samples {
			b.WriteString(s.line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
