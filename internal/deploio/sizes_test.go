package deploio

import "testing"

func TestSizeResources(t *testing.T) {
	memory, cpu, ok := SizeResources("Standard-1")
	if !ok || memory != "1 GiB" || cpu != "0.5 CPU" {
		t.Errorf("standard-1 = %q %q %v", memory, cpu, ok)
	}
	if memory, cpu, _ := SizeResources("micro"); memory != "256 MiB" || cpu != "0.125 CPU" {
		t.Errorf("micro = %q %q", memory, cpu)
	}
	if _, _, ok := SizeResources("huge"); ok {
		t.Error("huge is not a size")
	}
}
