package deploy

// del_unrecorded_test.go — `charly deploy del` of an entry that only the per-host document holds:
// the tree `del` searches contains it (mergeLocalDocument), and a deploy with no ledger record
// still reaches the substrate's PostTeardown, the step that removes the entry (deleteUnrecordedDeploy).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"

	"github.com/opencharly/sdk"
	"github.com/opencharly/sdk/deploykit"
	pb "github.com/opencharly/spec/proto"
	"github.com/opencharly/spec/spec"
)

// withLoadDeployConfig points the package's per-host document read at read for one test.
func withLoadDeployConfig(t *testing.T, read func() (*deploykit.DeployConfig, error)) {
	t.Helper()
	prev := loadDeployConfig
	loadDeployConfig = read
	t.Cleanup(func() { loadDeployConfig = prev })
}

func TestMergeLocalDocument_KeepsAnEntryOnlyThePerHostDocumentHolds(t *testing.T) {
	withLoadDeployConfig(t, func() (*deploykit.DeployConfig, error) {
		return &deploykit.DeployConfig{Deploy: map[string]spec.DeployNode{
			"comfy-e2e": {Target: "pod", Image: "comfyui-shipping"},
		}}, nil
	})
	project := &deploykit.DeployConfig{Deploy: map[string]spec.DeployNode{
		"from-project": {Target: "pod", Image: "p"},
	}}

	merged, err := mergeLocalDocument(project)
	if err != nil {
		t.Fatalf("mergeLocalDocument: %v", err)
	}
	for _, name := range []string{"comfy-e2e", "from-project"} {
		if _, ok := merged.Deploy[name]; !ok {
			t.Errorf("merged tree lacks %q: %+v", name, merged.Deploy)
		}
	}
	// The tree `del` searches resolves the per-host entry with its target.
	node, ok := resolveDeployNodeByPath(merged.Deploy, "comfy-e2e")
	if !ok || node.Target != "pod" {
		t.Fatalf("resolveDeployNodeByPath(comfy-e2e) = %+v, %v; want a pod node", node, ok)
	}
}

func TestMergeLocalDocument_ReturnsTheReadError(t *testing.T) {
	boom := errors.New("document unreadable")
	withLoadDeployConfig(t, func() (*deploykit.DeployConfig, error) { return nil, boom })

	merged, err := mergeLocalDocument(&deploykit.DeployConfig{})
	if !errors.Is(err, boom) {
		t.Fatalf("mergeLocalDocument error = %v; want it to wrap %v", err, boom)
	}
	if merged != nil {
		t.Errorf("mergeLocalDocument returned a tree beside an error: %+v", merged)
	}
}

// delOpsClient answers a lifecycle substrate's InvokeProvider and records each (word, op).
type delOpsClient struct {
	nopSeamExecutorClient
	mu      *sync.Mutex
	calls   *[]string
	removes []string
}

func (c delOpsClient) InvokeProvider(_ context.Context, in *pb.InvokeProviderRequest, _ ...grpc.CallOption) (*pb.InvokeReply, error) {
	c.mu.Lock()
	*c.calls = append(*c.calls, in.GetReserved()+":"+in.GetOp())
	c.mu.Unlock()
	if in.GetOp() == sdk.OpPostTeardown {
		b, err := json.Marshal(spec.PostTeardownReply{RemoveEntries: c.removes})
		return &pb.InvokeReply{ResultJson: b}, err
	}
	return &pb.InvokeReply{}, nil
}

func newDelOps(removes ...string) (*sdk.Executor, *[]string) {
	calls := &[]string{}
	return sdk.NewInProcExecutor(delOpsClient{mu: &sync.Mutex{}, calls: calls, removes: removes}), calls
}

func delRequest(t *testing.T, name string, lifecycle bool, opts spec.DeployTargetDelOpts) spec.DeployTargetDispatchRequest {
	t.Helper()
	optsJSON, err := json.Marshal(opts)
	if err != nil {
		t.Fatalf("marshal opts: %v", err)
	}
	return spec.DeployTargetDispatchRequest{
		Op: "del", Name: name, Word: "pod", HasLifecycle: lifecycle,
		LedgerRoot: t.TempDir(), OptsJSON: optsJSON,
	}
}

func TestHandleDeployDel_NoRecordOnALifecycleSubstrateRunsPostTeardown(t *testing.T) {
	exec, calls := newDelOps()
	if _, err := handleDeployDel(context.Background(), exec, delRequest(t, "comfy-e2e", true, spec.DeployTargetDelOpts{})); err != nil {
		t.Fatalf("handleDeployDel: %v", err)
	}
	if got := strings.Join(*calls, ","); got != "pod:"+sdk.OpPostTeardown {
		t.Errorf("substrate calls = %q; want exactly the PostTeardown (no ledger record, nothing to replay)", got)
	}
}

func TestHandleDeployDel_NoRecordOnAHooklessSubstrateDoesNothing(t *testing.T) {
	exec, calls := newDelOps()
	if _, err := handleDeployDel(context.Background(), exec, delRequest(t, "plain", false, spec.DeployTargetDelOpts{})); err != nil {
		t.Fatalf("handleDeployDel: %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("substrate calls = %v; want none for an unrecorded deploy on a hookless substrate", *calls)
	}
}

func TestHandleDeployDel_DryRunWithNoRecordRunsNothing(t *testing.T) {
	exec, calls := newDelOps()
	req := delRequest(t, "comfy-e2e", true, spec.DeployTargetDelOpts{DryRun: true})
	if _, err := handleDeployDel(context.Background(), exec, req); err != nil {
		t.Fatalf("handleDeployDel: %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("a dry run reached the substrate: %v", *calls)
	}
}
