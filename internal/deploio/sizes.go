package deploio

import (
	"strconv"
	"strings"

	apps "github.com/ninech/apis/apps/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

// SizeResources returns what one replica of an app size gets, like
// "512 MiB" and "0.25 CPU". It reports false for a size Nine does not list.
func SizeResources(size string) (memory, cpu string, ok bool) {
	resources, ok := apps.AppResources[apps.ApplicationSize(strings.ToLower(size))]
	if !ok {
		return "", "", false
	}
	quantity := resources[corev1.ResourceMemory]
	memory = strings.NewReplacer("Mi", " MiB", "Gi", " GiB").Replace(quantity.String())
	quantity = resources[corev1.ResourceCPU]
	cpu = strconv.FormatFloat(float64(quantity.MilliValue())/1000, 'f', -1, 64) + " CPU"
	return memory, cpu, true
}
