package deploy

// deploy_node_carry.go — the `charly deploy add` NODE CARRY (opencharly/plugin-fleet#42, #43):
// what a deploy node declares, or the operator flags, that the per-host entry must keep.
//
// A project's deploy node may author a `security:` block (`cap_add`, `privileged`, `cgroupns`,
// `security_opt`, `ipc_mode`, `shm_size`, `group_add`, `devices`, …) and `disposable:`; the operator
// may pass `--disposable`. `charly config` derives an entry's `security:` from the IMAGE LABELS plus
// auto-detected devices, so without this carry an operator deploy runs with a narrower boundary
// than its tree declares and forgets that it is disposable. `charly config` unions the detected
// devices into the carried block afterwards (`deploykit.AppendUnique`, so a device the tree already
// listed is never emitted twice).
//
// Three boundaries:
//   - MERGE, never replace. An entry may already carry state another writer produced (detected
//     devices from a previous `charly config`, a tunnel, volumes). Authored list fields are
//     UNIONED into the existing block; an authored scalar/bool overrides the existing value;
//     a field the tree does not declare keeps whatever is already there. `disposable` is written
//     only when the flag or the node states it, so a re-run without either keeps the entry's.
//   - NO fabrication outside the pod image case. A pod entry with an `image:` is the one fresh
//     shape `charly config` can adopt; any other target must already have an entry (fabricating a
//     `vm:`/`local:` entry without its identifying cross-ref would fail the next load).
//   - A flag is never dropped silently. When `--disposable` has no entry to be written on, the
//     command fails naming why; a node's own `disposable:` stays declared where it is written.

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/opencharly/sdk/deploykit"
	"github.com/opencharly/spec/deploy"
	"github.com/opencharly/spec/spec"
)

// mergeAuthoredSecurity folds an authored deploy node's security block into the per-host entry's
// existing block. List fields (cap_add / devices / security_opt / group_add / mount) are UNIONED
// with deploykit.AppendUnique, so an authored device that detection already recorded appears once;
// an authored scalar or `privileged: true` overrides the entry's value; a field the tree leaves
// unset falls through to the entry's. It mirrors the merge direction of
// deploykit.MergeDeployOntoMetadata (overlay fields win, unset fields fall through) while keeping
// the union semantics deploykit.MergeCandySecurity already established for the list fields.
func mergeAuthoredSecurity(existing, authored *spec.Security) *spec.Security {
	if authored == nil {
		return existing
	}
	out := spec.Security{}
	if existing != nil {
		out = *existing
	}
	if authored.Privileged {
		out.Privileged = true
	}
	out.CapAdd = deploykit.AppendUnique(out.CapAdd, authored.CapAdd...)
	out.Devices = deploykit.AppendUnique(out.Devices, authored.Devices...)
	out.SecurityOpt = deploykit.AppendUnique(out.SecurityOpt, authored.SecurityOpt...)
	out.GroupAdd = deploykit.AppendUnique(out.GroupAdd, authored.GroupAdd...)
	out.Mounts = deploykit.AppendUnique(out.Mounts, authored.Mounts...)
	if authored.CgroupNS != "" {
		out.CgroupNS = authored.CgroupNS
	}
	if authored.IpcMode != "" {
		out.IpcMode = authored.IpcMode
	}
	if authored.ShmSize != "" {
		out.ShmSize = authored.ShmSize
	}
	if authored.MemoryMax != "" {
		out.MemoryMax = authored.MemoryMax
	}
	if authored.MemoryHigh != "" {
		out.MemoryHigh = authored.MemoryHigh
	}
	if authored.MemorySwapMax != "" {
		out.MemorySwapMax = authored.MemorySwapMax
	}
	if authored.Cpus != "" {
		out.Cpus = authored.Cpus
	}
	return &out
}

// disposableCarry is the `disposable:` value to record on the entry: nil when neither the flag nor
// the node states one. flagged marks an operator's explicit --disposable.
type disposableCarry struct {
	value   *bool
	flagged bool
}

// disposableFor applies the flag > node precedence of the deploy-time overrides.
func disposableFor(node *spec.DeployNode, flag bool) disposableCarry {
	if flag {
		v := true
		return disposableCarry{value: &v, flagged: true}
	}
	if node != nil {
		return disposableCarry{value: node.Disposable}
	}
	return disposableCarry{}
}

// carryEntry returns the entry the carry writes on: the existing one, or the fresh
// {pod: {image: …}} shape `charly config` resolves. Nothing else is ever fabricated.
func carryEntry(dc *deploykit.DeployConfig, key string, node *spec.DeployNode) (spec.DeployNode, bool) {
	if entry, ok := dc.Deploy[key]; ok {
		return entry, true
	}
	if node == nil || node.Target != "pod" || node.Image == "" {
		return spec.DeployNode{}, false
	}
	return spec.DeployNode{Target: "pod", Image: node.Image}, true
}

// applyAuthoredSecurity writes the node's authored security block onto dc's entry for key, one
// locked read-modify-write cycle's mutation (deploykit.MutateDeployConfig). It reports whether the
// config changed, so a node with no `security:` (or one whose fields are already present) costs a
// read and never a rewrite — the device-detection path stays exactly as it was. Host-rooted and
// external in-place nodes are skipped: no `charly config` step consumes their entry (the mirrored
// guards are deploykit.PersistBedDeployOverrides').
func applyAuthoredSecurity(dc *deploykit.DeployConfig, key string, node *spec.DeployNode) bool {
	if dc == nil || dc.Deploy == nil || key == "" || node == nil || node.Security == nil {
		return false
	}
	if deploy.HostRooted(node) || deploy.ExternalInPlaceVenue(node) {
		return false
	}
	entry, ok := carryEntry(dc, key, node)
	if !ok {
		return false
	}
	merged := mergeAuthoredSecurity(entry.Security, node.Security)
	if entry.Security != nil && reflect.DeepEqual(*entry.Security, *merged) {
		return false
	}
	entry.Security = merged
	dc.Deploy[key] = entry
	return true
}

// applyDeployCarry applies the whole carry to key in one mutation, reporting whether the config
// changed. A dotted key is an in-substrate child: it deploys into its parent's venue and has no
// top-level entry of its own.
func applyDeployCarry(dc *deploykit.DeployConfig, key string, node *spec.DeployNode, d disposableCarry) (bool, error) {
	if dc == nil || key == "" {
		return false, nil
	}
	if strings.Contains(key, ".") {
		if d.flagged {
			return false, fmt.Errorf("--disposable not recorded: %q is a nested deployment, which inherits disposable from the deployment it is in", key)
		}
		return false, nil
	}
	if dc.Deploy == nil {
		dc.Deploy = map[string]spec.DeployNode{}
	}
	changed := applyAuthoredSecurity(dc, key, node)
	if d.value == nil {
		return changed, nil
	}
	entry, ok := carryEntry(dc, key, node)
	if !ok {
		if d.flagged {
			return false, fmt.Errorf("--disposable not recorded: %q was deployed but has no per-host entry, and only a pod deploy of a box can be given one", key)
		}
		return changed, nil
	}
	if entry.Disposable != nil && *entry.Disposable == *d.value {
		return changed, nil
	}
	v := *d.value
	entry.Disposable = &v
	dc.Deploy[key] = entry
	return true, nil
}

// persistDeployNodeCarry records the carry in the per-host charly.yml after a successful
// `deploy add` dispatch, in the same locked cycle as every other overlay writer. With nothing to
// carry it does not touch the document.
func persistDeployNodeCarry(ctx context.Context, name string, node *spec.DeployNode, d disposableCarry) error {
	if d.value == nil && (node == nil || node.Security == nil) {
		return nil
	}
	key, _ := spec.SplitVmAddress(name)
	_, err := deploykit.MutateDeployConfig(loadDeployConfig, saveDeployConfig, func(dc *deploykit.DeployConfig) (bool, error) {
		return applyDeployCarry(dc, key, node, d)
	}, ctx)
	return err
}
