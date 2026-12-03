package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/opencharly/sdk"
	"github.com/opencharly/sdk/deploykit"
	pb "github.com/opencharly/spec/proto"
	"github.com/opencharly/spec/spec"
	"google.golang.org/grpc"
)

// remoteAddCandyRef is a remote add_candy outside the project closure, as a deploy authors it.
const remoteAddCandyRef = "@github.com/opencharly/vm-k3s-server:v2026.278.2001"

// projectStubClient answers build:project like the host does: the envelope holds the remote
// add_candy's candy ONLY when the request's ExtraCandyRefs name it (it is not in the project closure).
type projectStubClient struct {
	nopSeamExecutorClient
	lastReq spec.ResolvedProjectRequest
}

func (e *projectStubClient) InvokeProvider(_ context.Context, in *pb.InvokeProviderRequest, _ ...grpc.CallOption) (*pb.InvokeReply, error) {
	if in.GetClass() != "build" || in.GetReserved() != "project" {
		return nil, fmt.Errorf("projectStubClient: unexpected InvokeProvider %s:%s", in.GetClass(), in.GetReserved())
	}
	if err := json.Unmarshal(in.GetParamsJson(), &e.lastReq); err != nil {
		return nil, err
	}
	rp := spec.ResolvedProject{CandyModels: map[string]spec.CandyModel{}, Candies: map[string]spec.CandyView{}}
	for _, r := range e.lastReq.ExtraCandyRefs {
		if r.Ref == remoteAddCandyRef {
			rp.CandyModels["k3s-server"] = spec.CandyModel{Name: "k3s-server", SecretRequire: []spec.EnvDependency{{Name: "K3S_CLUSTER_TOKEN"}}}
			rp.Candies["k3s-server"] = spec.CandyView{Name: "k3s-server"}
		}
	}
	out, err := json.Marshal(rp)
	if err != nil {
		return nil, err
	}
	return &pb.InvokeReply{ResultJson: out}, nil
}

// TestCandiesForPlansReachesARemoteAddCandy pins opencharly/plugin-fleet#70: the secret/artifact
// selection must fetch its envelope WITH the plans' add_candy refs, so a remote add_candy's candy
// (and its secret_require) is selected. Without the refs the candy is absent and was silently
// skipped, so its K3S_CLUSTER_TOKEN was never resolved or injected.
func TestCandiesForPlansReachesARemoteAddCandy(t *testing.T) {
	stub := &projectStubClient{}
	setCommandContext(context.Background(), sdk.NewInProcExecutor(stub))
	t.Cleanup(func() { setCommandContext(context.TODO(), nil) })

	plans := []*deploykit.InstallPlan{{Box: "vm-adhoc", Candy: "k3s-server", AddCandies: []string{"k3s-server", remoteAddCandyRef}}}
	got, err := candiesForPlans("/project", plans)
	if err != nil {
		t.Fatalf("candiesForPlans: %v", err)
	}
	if len(got) != 1 || got[0].GetName() != "k3s-server" || len(got[0].SecretRequire()) != 1 {
		t.Fatalf("candiesForPlans = %d candies; want k3s-server with its secret_require (the envelope was fetched with %v)", len(got), stub.lastReq.ExtraCandyRefs)
	}
}

// TestCandiesForPlansRefusesAMissingCandy pins the control: an add_candy plan whose candy the envelope does not
// hold is an error naming it, never a silent skip that drops its secrets.
func TestCandiesForPlansRefusesAMissingCandy(t *testing.T) {
	setCommandContext(context.Background(), sdk.NewInProcExecutor(&projectStubClient{}))
	t.Cleanup(func() { setCommandContext(context.TODO(), nil) })

	_, err := candiesForPlans("/project", []*deploykit.InstallPlan{{Candy: "not-in-the-envelope", AddCandies: []string{"not-in-the-envelope"}}})
	if err == nil || !strings.Contains(err.Error(), "not-in-the-envelope") {
		t.Fatalf("candiesForPlans error = %v; want one naming not-in-the-envelope", err)
	}
}
