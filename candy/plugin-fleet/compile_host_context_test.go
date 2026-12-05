package deploy

import (
	"encoding/json"
	"testing"

	"github.com/opencharly/sdk/deploykit"
	"github.com/opencharly/spec/spec"
)

// A check instance's compile (dev_local_pkg) installs the build under test from the envelope's
// charly-packaging node (D-CHK-4); an operator deploy does not. The host-computed scalars still
// come from the opaque host_context.
func TestCheckInstanceCompilesForTheBuildUnderTest(t *testing.T) {
	hc, err := json.Marshal(deploykit.HostContext{MachineVenue: true, Distro: "cachyos"})
	if err != nil {
		t.Fatal(err)
	}
	rp := &spec.ResolvedProject{
		CandyModels: map[string]spec.CandyModel{
			"charly":                                 {Name: "charly"},
			"github.com/opencharly/charly/packaging": {Name: "charly-packaging", Packaging: &spec.Packaging{Name: "charly"}},
		},
		Candies: map[string]spec.CandyView{"charly": {Name: "charly"}, "github.com/opencharly/charly/packaging": {Name: "charly-packaging"}},
	}
	bed, err := requestHostContext(spec.DeployCompileRequest{Dir: ".", HostContextJSON: hc, DevLocalPkg: true}, rp)
	if err != nil {
		t.Fatalf("requestHostContext: %v", err)
	}
	if bed.DevPackaging == nil || bed.DevPackaging.GetName() != "charly-packaging" || !bed.MachineVenue || bed.Distro != "cachyos" {
		t.Errorf("check-instance compile context = %+v, want the charly-packaging node with the decoded host scalars", bed)
	}
	op, err := requestHostContext(spec.DeployCompileRequest{Dir: ".", HostContextJSON: hc}, rp)
	if err != nil || op.DevPackaging != nil {
		t.Errorf("an operator deploy compiled with DevPackaging=%v (err %v), want none", op.DevPackaging, err)
	}
	if _, err := requestHostContext(spec.DeployCompileRequest{Dir: ".", DevLocalPkg: true}, &spec.ResolvedProject{}); err == nil {
		t.Error("a check instance whose envelope holds no charly-packaging node compiled, want an error")
	}
}

// A substrate's OpExecute venue carries the deploy's own options, so its walk hands them to every
// host step: a --dev-local-pkg deploy's LocalPkgInstall step on a VM builds
// the in-development package instead of downloading the published one.
func TestSubstrateVenueCarriesTheDeploysOptions(t *testing.T) {
	v := substrateVenue(spec.DeployTargetDispatchRequest{Name: "check-cachyos-core"}, spec.LifecycleOpts{DevLocalPkg: true, AllowRepoChanges: true})
	if v.DeployName != "check-cachyos-core" || v.Opts == nil || !v.Opts.DevLocalPkg || !v.Opts.AllowRepoChanges {
		t.Errorf("substrate venue = %+v (opts %+v), want the deploy's name and options", v, v.Opts)
	}
}
