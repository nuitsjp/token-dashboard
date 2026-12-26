package fleet

import (
	"strconv"
	"testing"
)

func BenchmarkUpdatePlan(b *testing.B) {
	inv := inventory{Root: "root"}
	for i := range 50 {
		inv.Devices = append(inv.Devices, Device{ID: strconv.Itoa(i), Version: "1.2.3", Supported: true})
	}
	for b.Loop() {
		preview(inv, "root", "1.2.4")
	}
}
