package deploio

import (
	"context"
	"fmt"
	"strconv"

	apps "github.com/ninech/apis/apps/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"
)

// Replica is what one replica of an app uses right now.
type Replica struct {
	Name          string
	Status        string
	CPU           string
	CPUPercent    float64
	Memory        string
	MemoryPercent float64
	Restarts      string
	ExitCode      string
}

// AppStats returns the replicas of the app, its worker jobs and scheduled
// jobs, with the CPU and memory they use.
func (c *Client) AppStats(project, app string) ([]Replica, error) {
	ctx := context.Background()
	client, err := c.in(project)
	if err != nil {
		return nil, err
	}
	release, err := c.latestRelease(ctx, client, project, app)
	if err != nil {
		return nil, failed(err)
	}

	config, err := runtimeConfig(ctx, client)
	if err != nil {
		return nil, failed(err)
	}
	scheme := runtime.NewScheme()
	if err := metricsv1beta1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	metrics, err := runtimeclient.New(config, runtimeclient.Options{Scheme: scheme})
	if err != nil {
		return nil, failed(err)
	}

	replicas := make([]Replica, 0)
	for _, item := range observedReplicas(release) {
		replica := Replica{Name: item.ReplicaName, Status: string(item.Status), CPU: "-", Memory: "-", Restarts: "0"}
		if item.RestartCount != nil {
			replica.Restarts = strconv.Itoa(int(*item.RestartCount))
		}
		if item.LastExitCode != nil {
			replica.ExitCode = strconv.Itoa(int(*item.LastExitCode))
		}
		pod := metricsv1beta1.PodMetrics{}
		key := types.NamespacedName{Name: item.ReplicaName, Namespace: project}
		if metrics.Get(ctx, key, &pod) == nil && len(pod.Containers) == 1 {
			limits := apps.AppResources[item.size]
			cpu := pod.Containers[0].Usage[corev1.ResourceCPU]
			memory := pod.Containers[0].Usage[corev1.ResourceMemory]
			replica.CPU = fmt.Sprintf("%dm", cpu.MilliValue())
			replica.CPUPercent = share(cpu.MilliValue(), limits.Cpu().MilliValue())
			replica.Memory = fmt.Sprintf("%dMiB", memory.Value()/(1024*1024))
			replica.MemoryPercent = share(memory.MilliValue(), limits.Memory().MilliValue())
		}
		replicas = append(replicas, replica)
	}
	return replicas, nil
}

type observed struct {
	size apps.ApplicationSize
	apps.ReplicaObservation
}

// observedReplicas lists the replicas of a release with the size each one
// runs with.
func observedReplicas(release *apps.Release) []observed {
	config := release.Spec.ForProvider.Configuration.WithoutOrigin()
	var all []observed
	add := func(size *apps.ApplicationSize, replicas []apps.ReplicaObservation) {
		if size == nil {
			size = &config.Size
		}
		for _, replica := range replicas {
			all = append(all, observed{*size, replica})
		}
	}
	add(nil, release.Status.AtProvider.ReplicaObservation)
	for _, status := range release.Status.AtProvider.WorkerJobStatus {
		var size *apps.ApplicationSize
		for _, job := range config.WorkerJobs {
			if job.Name == status.Name {
				size = job.Size
			}
		}
		add(size, status.ReplicaObservation)
	}
	for _, status := range release.Status.AtProvider.ScheduledJobStatus {
		var size *apps.ApplicationSize
		for _, job := range config.ScheduledJobs {
			if job.Name == status.Name {
				size = job.Size
			}
		}
		add(size, status.ReplicaObservation)
	}
	return all
}

func share(value, total int64) float64 {
	if total == 0 {
		return 0
	}
	return float64(value) / float64(total) * 100
}
