package deploy

import (
	"slices"
	"testing"

	"github.com/opencharly/spec/spec"
)

// closure builds the plans one add_candy entry compiles: its require closure in topo order.
func closure(candies ...string) []*spec.InstallPlan {
	out := make([]*spec.InstallPlan, 0, len(candies))
	for _, c := range candies {
		out = append(out, &spec.InstallPlan{Candy: c})
	}
	return out
}

func candyOrder(plans []*spec.InstallPlan) []string {
	out := make([]string, 0, len(plans))
	for _, p := range plans {
		out = append(out, p.Candy)
	}
	return out
}

// TestMergeAddCandyPlansPlansEachCandyOnce — the check-helm-vm shape (opencharly/plugin-fleet#72):
// three add_candy entries whose closures share k3s, k3s-kernel, plugin-kube and k3s-server. Each
// candy must be planned once, at its first position, so k3s-kernel's RebootStep runs once.
func TestMergeAddCandyPlansPlansEachCandyOnce(t *testing.T) {
	const (
		k3sRef  = "@github.com/opencharly/vm-k3s-server:v1"
		kubeRef = "kubernetes"
		chRef   = "@github.com/opencharly/layer-helm-chart:v1"
	)
	var plans []*spec.InstallPlan
	plans = mergeAddCandyPlans(plans, closure("k3s", "k3s-kernel", "plugin-kube", "k3s-server"), k3sRef)
	plans = mergeAddCandyPlans(plans, closure("kubernetes"), kubeRef)
	plans = mergeAddCandyPlans(plans, closure("k3s", "k3s-kernel", "plugin-helm", "plugin-kube", "k3s-server", "helm-chart"), chRef)

	want := []string{"k3s", "k3s-kernel", "plugin-kube", "k3s-server", "kubernetes", "plugin-helm", "helm-chart"}
	if got := candyOrder(plans); !slices.Equal(got, want) {
		t.Fatalf("plan order = %v, want each candy once in first-occurrence order %v", got, want)
	}

	byCandy := map[string]*spec.InstallPlan{}
	for _, p := range plans {
		byCandy[p.Candy] = p
	}
	// The dropped duplicates' overlay marking lands on the kept plan: k3s-kernel was first compiled
	// by the k3s-server entry but is ALSO part of the helm-chart entry's closure.
	for _, ref := range []string{k3sRef, chRef, "helm-chart"} {
		if !slices.Contains(byCandy["k3s-kernel"].AddCandies, ref) {
			t.Errorf("k3s-kernel AddCandies = %v, want it to carry %q", byCandy["k3s-kernel"].AddCandies, ref)
		}
	}
	// A plan that only one entry compiled carries only that entry's marking.
	if slices.Contains(byCandy["kubernetes"].AddCandies, chRef) {
		t.Errorf("kubernetes AddCandies = %v, must not carry the helm-chart entry's ref", byCandy["kubernetes"].AddCandies)
	}
	if !slices.Contains(byCandy["helm-chart"].AddCandies, chRef) {
		t.Errorf("helm-chart AddCandies = %v, want the authored ref %q", byCandy["helm-chart"].AddCandies, chRef)
	}
	// The marking is a set: re-merged names appear once.
	n := 0
	for _, v := range byCandy["k3s-kernel"].AddCandies {
		if v == "k3s-kernel" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("k3s-kernel AddCandies = %v, want k3s-kernel listed once", byCandy["k3s-kernel"].AddCandies)
	}
}

// TestMergeAddCandyPlansKeepsRefOfFullyDuplicateEntry — an entry whose whole closure was already
// compiled by an earlier entry still keeps its authored (possibly remote) ref on the kept plans, so
// the resolved-project re-fetch keyed on AddCandies still fetches it.
func TestMergeAddCandyPlansKeepsRefOfFullyDuplicateEntry(t *testing.T) {
	const ref = "@github.com/opencharly/vm-k3s-server:v1"
	plans := mergeAddCandyPlans(nil, closure("k3s", "k3s-server"), "@github.com/opencharly/layer-helm-chart:v1")
	plans = mergeAddCandyPlans(plans, closure("k3s", "k3s-server"), ref)
	if got := candyOrder(plans); !slices.Equal(got, []string{"k3s", "k3s-server"}) {
		t.Fatalf("plan order = %v, want [k3s k3s-server]", got)
	}
	if !slices.Contains(plans[1].AddCandies, ref) {
		t.Errorf("k3s-server AddCandies = %v, want the fully-duplicate entry's ref %q", plans[1].AddCandies, ref)
	}
}
