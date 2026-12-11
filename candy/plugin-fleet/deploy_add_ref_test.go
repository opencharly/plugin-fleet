package deploy

// deploy_add_ref_test.go — `charly deploy add <name> <box>` driven through the walk's per-node
// dispatch (dispatchOne) against a stub reverse channel, asserting what the host RECEIVES and what
// the per-host document KEEPS (opencharly/plugin-fleet#39, #43, opencharly/plugin-deploy-pod#54).

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"google.golang.org/grpc"

	"github.com/opencharly/sdk"
	"github.com/opencharly/sdk/deploykit"
	pb "github.com/opencharly/spec/proto"
	"github.com/opencharly/spec/spec"
)

// refAddExecutorClient answers the three seams a ref-based pod add reaches: the resolved-project
// envelope, the loader-threaded vocabulary, and resolve-target-add (whose request it records).
type refAddExecutorClient struct {
	nopSeamExecutorClient
	project []byte
	sent    *spec.DeployResolveTargetAddRequest
}

func (c refAddExecutorClient) InvokeProvider(_ context.Context, in *pb.InvokeProviderRequest, _ ...grpc.CallOption) (*pb.InvokeReply, error) {
	if in.GetClass() == "build" && in.GetReserved() == "project" {
		return &pb.InvokeReply{ResultJson: c.project}, nil
	}
	return nil, fmt.Errorf("refAddExecutorClient: InvokeProvider(%s:%s) not implemented", in.GetClass(), in.GetReserved())
}

func (c refAddExecutorClient) HostBuild(_ context.Context, in *pb.HostBuildRequest, _ ...grpc.CallOption) (*pb.HostBuildReply, error) {
	if in.GetKind() == "resolve-target-add" {
		if err := json.Unmarshal(in.GetSpecJson(), c.sent); err != nil {
			return nil, err
		}
	}
	return &pb.HostBuildReply{ResultJson: []byte("{}")}, nil
}

func TestDeployAddRef_SendsTheBoxAndKeepsDisposable(t *testing.T) {
	// A box with no candies: the compile yields no plan, so nothing but the resolved ref can tell
	// the substrate which box this deploy runs.
	project, err := json.Marshal(spec.ResolvedProject{
		Boxes: map[string]spec.ResolvedBoxView{"openwebui": {Name: "openwebui"}},
		Init:  map[string]*spec.ResolvedInit{"systemd": {}},
	})
	if err != nil {
		t.Fatalf("marshal project: %v", err)
	}

	yes := true
	for _, tc := range []struct {
		title, name, ref string
		node             *spec.DeployNode
		disposableFlag   bool
		wantImage        string
		wantDisposable   bool
	}{
		{title: "ref deploy under a different name", name: "openwebui-lab", ref: "openwebui", disposableFlag: true, wantImage: "openwebui", wantDisposable: true},
		{title: "instance-style name", name: "openwebui/pinbed", ref: "openwebui", disposableFlag: true, wantImage: "openwebui", wantDisposable: true},
		{title: "authored disposable node", name: "lab", node: &spec.DeployNode{Target: "pod", Image: "openwebui", Disposable: &yes}, wantImage: "openwebui", wantDisposable: true},
		{title: "operator ref overrides the node's image", name: "lab", ref: "openwebui", node: &spec.DeployNode{Target: "pod", Image: "other"}, wantImage: "openwebui"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			seedPerHostOverlay(t, "")
			prevLoad, prevCtx, prevExec := loadDeployConfig, cmdCtx, cmdExec
			t.Cleanup(func() { loadDeployConfig, cmdCtx, cmdExec = prevLoad, prevCtx, prevExec })
			loadDeployConfig = bedTestLoadDeployConfig
			var sent spec.DeployResolveTargetAddRequest
			setCommandContext(context.Background(), sdk.NewInProcExecutor(refAddExecutorClient{project: project, sent: &sent}))

			c := &DeployAddCmd{Name: tc.name, Ref: tc.ref, Disposable: tc.disposableFlag}
			if err := c.dispatchOne(tc.name, tc.node, nil, nil); err != nil {
				t.Fatalf("dispatchOne: %v", err)
			}

			if sent.Node == nil || sent.Node.Image != tc.wantImage {
				t.Errorf("host received node %+v, want image %q", sent.Node, tc.wantImage)
			}
			dc, err := bedTestLoadDeployConfig()
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			var entry spec.DeployNode
			if dc != nil {
				entry = dc.Deploy[tc.name]
			}
			if got := entry.Disposable != nil && *entry.Disposable; got != tc.wantDisposable {
				t.Errorf("persisted disposable = %v, want %v (entry %+v)", got, tc.wantDisposable, entry)
			}
		})
	}
}

// A flag the per-host document cannot record is an error, never a silent drop: a nested child has
// no entry of its own, and a target that creates none has nothing to carry it.
func TestDeployAddRef_UnrecordableDisposableFlagFails(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{name: "nested child", key: "stack.web"},
		{name: "no entry and no box to seed one from", key: "fresh-vm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dc := &deploykit.DeployConfig{Deploy: map[string]spec.DeployNode{}}
			node := &spec.DeployNode{Target: "vm"}
			if _, err := applyDeployCarry(dc, tc.key, node, disposableFor(node, true)); err == nil {
				t.Fatalf("--disposable on %q was dropped without an error", tc.key)
			}
		})
	}
}
