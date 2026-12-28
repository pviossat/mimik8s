package kubelet

import (
	"encoding/json"
	"net/http"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
)

type summary struct {
	Node nodeStats  `json:"node"`
	Pods []podStats `json:"pods"`
}

type nodeStats struct {
	NodeName string      `json:"nodeName"`
	CPU      cpuStats    `json:"cpu"`
	Memory   memoryStats `json:"memory"`
}

type podStats struct {
	PodRef     podRef           `json:"podRef"`
	Containers []containerStats `json:"containers"`
	CPU        cpuStats         `json:"cpu"`
	Memory     memoryStats      `json:"memory"`
}

type podRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	UID       string `json:"uid"`
}

type containerStats struct {
	Name   string      `json:"name"`
	CPU    cpuStats    `json:"cpu"`
	Memory memoryStats `json:"memory"`
}

type cpuStats struct {
	Time                 metav1.Time `json:"time"`
	UsageNanoCores       uint64      `json:"usageNanoCores"`
	UsageCoreNanoSeconds uint64      `json:"usageCoreNanoSeconds"`
}

type memoryStats struct {
	Time            metav1.Time `json:"time"`
	WorkingSetBytes uint64      `json:"workingSetBytes"`
}

func newCPUStats(u usage, now metav1.Time) cpuStats {
	return cpuStats{
		Time:                 now,
		UsageNanoCores:       uint64(u.cpuCores * 1e9),
		UsageCoreNanoSeconds: uint64(u.cpuSeconds * 1e9),
	}
}

func newMemoryStats(u usage, now metav1.Time) memoryStats {
	return memoryStats{Time: now, WorkingSetBytes: uint64(max(0, u.memBytes))}
}

func (ms *metricsServer) handleSummary(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	s := ms.sample()
	if err := json.NewEncoder(w).Encode(newSummary(s)); err != nil {
		klog.Errorf("encode summary: %v", err)
	}
}

func newSummary(s sample) summary {
	now := metav1.NewTime(s.time)
	out := summary{Node: nodeStats{
		NodeName: s.nodeName,
		CPU:      newCPUStats(s.node, now),
		Memory:   newMemoryStats(s.node, now),
	}}
	for _, p := range s.pods {
		ps := podStats{
			PodRef: podRef{Name: p.pod.Name, Namespace: p.pod.Namespace, UID: string(p.pod.UID)},
			CPU:    newCPUStats(p.usage, now),
			Memory: newMemoryStats(p.usage, now),
		}
		for _, c := range p.containers {
			ps.Containers = append(ps.Containers, containerStats{
				Name:   c.name,
				CPU:    newCPUStats(c.usage, now),
				Memory: newMemoryStats(c.usage, now),
			})
		}
		out.Pods = append(out.Pods, ps)
	}
	return out
}
