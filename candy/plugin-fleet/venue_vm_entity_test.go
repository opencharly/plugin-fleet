package deploy

import (
	"testing"

	"github.com/opencharly/spec/spec"
)

// TestVenueVmEntity pins which kind:vm entity a node's plans compile against: its own for a
// machine venue, and the venue it is applied into for a child node — the guest's distro, never
// the operator host's (opencharly/plugin-fleet#101).
func TestVenueVmEntity(t *testing.T) {
	vmNode := spec.DeployNode{Target: "vm", From: "runner-vm"}
	child := spec.DeployNode{Target: "local", From: "runner-profile"}
	standalone := spec.DeployNode{Target: "local", From: "standalone-profile"}
	podChild := spec.DeployNode{Target: "pod", From: "sidecar"}

	cases := []struct {
		name   string
		path   string
		node   *spec.DeployNode
		aPaths []string
		aNodes []spec.DeployNode
		want   string
	}{
		{"a vm node compiles against its own entity", "bed", &vmNode, nil, nil, "runner-vm"},
		{"a local child compiles against its parent's guest", "bed.member", &child, []string{"bed"}, []spec.DeployNode{vmNode}, "runner-vm"},
		{"a pod child compiles against its parent's guest", "bed.sidecar", &podChild, []string{"bed"}, []spec.DeployNode{vmNode}, "runner-vm"},
		{"a local node with no vm ancestor keeps its own reference", "standalone", &standalone, nil, nil, "standalone-profile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := venueVmEntity(tc.path, tc.node, tc.aPaths, tc.aNodes); got != tc.want {
				t.Fatalf("venueVmEntity = %q, want %q", got, tc.want)
			}
		})
	}
}
