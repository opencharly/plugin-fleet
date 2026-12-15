package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/opencharly/sdk/deploykit"
	"github.com/opencharly/sdk/kit"
	"github.com/opencharly/spec/spec"
)

// walk.go — the K4-C WALK PORT: `charly deploy add`/`del`'s tree-walk CONTROL FLOW now runs
// plugin-side (P13-KERNEL walk port). `add`'s tree resolution now runs loaderkit.LoadUnified
// PLUGIN-SIDE (K1-LOADER RELOCATION witness, load_executor.go: resolveTreeViaLoader over the
// reverse-channel LoaderExecutor) — the host keeps only the deploy-plugins-connect preamble
// (loadDeployPlugins + project dir). The del RESOLUTION is plugin-side (del_resolve.go, K-wave 2
// cone R2 bank C — the deploy-del-resolve seam is DELETED); deriveChildExecutorForPath
// (registry-coupled — deployTraitDescent needs the providerRegistry) stays host-side behind the
// resolve-target-add / deploy-node-del-dispatch seams. deploy-members-up/deploy-members-down DIED (#55 W3 A4): the
// plugin calls deploykit.BringUpMembers/TearDownMembers directly now — spec/proc + spec/hostenv +
// spec/exec fabric, no host-private state, no registry coupling (the R3 3-way audit's finding —
// see sdk/deploykit/deploy_members.go's header). The plugin COMPILES the
// InstallPlans IN-PROC (K4-C shape-2, dispatch.go) and the per-node terminal ResolveTarget+Add
// reconstructs its OWN parentExec executor chain HOST-side (resolve-target-add) from the ancestor
// path/node lists this walk sends — a live DeployExecutor never
// crosses the wire, so this file holds NO executor plumbing at all: it walks spec.DeployNode's
// ordered Member tree directly (the SAME pre-order shape deploykit.DeployWalkPreOrder drives —
// in-substrate members in authored order), threading ancestor context instead of an executor.

// Run executes `charly deploy add` (plugin-side walk; the deploy-add host-build seam it used to
// forward the WHOLE Run() to is retired).
func (c *DeployAddCmd) Run() error {
	// Unit D WITNESS: drive loaderkit.LoadUnified PLUGIN-SIDE (over the reverse-channel
	// execLoaderExecutor) to resolve the deploy tree, instead of the former host merged-tree read
	// seam — proving command:deploy → loaderkit.LoadUnified end-to-end. The host preamble only
	// connects out-of-tree deploy plugins + hands back the project dir; rootVenueSSH is read from
	// the loaded tree's stamped node.Descent (load_executor.go).
	tree, rootVenueSSH, dir, err := resolveTreeViaLoader(c.Name, c.AddCandy)
	if err != nil {
		return err
	}
	// Thread the project dir (host os.Getwd) + the loader-threaded ExternalDeploySubstrates DATA
	// snapshot onto the command so the per-node compile (dispatchOne → compileNodePlans) runs
	// entirely plugin-side — the K4-C shape-2 in-proc compile, no OpCompile round-trip. The read's
	// FAILURE is threaded too, so a target that needs a substrate reports it instead of silently
	// routing through a nil set (opencharly/plugin-fleet#10).
	c.dir = dir
	c.externalSubstrates, c.externalSubstratesErr = fetchExternalSubstrates()

	// Resolve the named root + any dotted-path subtree the user targeted. Supports three call
	// shapes: `charly deploy add host` (legacy; root = "host"), `charly deploy add
	// openclaw-stack` (v2 root with children), `charly deploy add openclaw-stack.web.db` (v2
	// subtree).
	rootNode, ancestors, resolveErr := deploykit.ResolveNodePath(tree, c.Name)
	var resolvedPath string
	var ancestorPaths []string
	var ancestorNodes []spec.DeployNode
	if resolveErr == nil {
		resolvedPath = c.Name
		segments := deploykit.SplitDottedPath(resolvedPath)
		for i, anc := range ancestors {
			ancestorPaths = append(ancestorPaths, strings.Join(segments[:i+1], "."))
			var n spec.DeployNode
			if anc != nil {
				n = *anc
			}
			ancestorNodes = append(ancestorNodes, n)
		}
	} else {
		rootNode = nil
	}

	// When rootNode is nil (ref-based deploy with no charly.yml entry, e.g. `charly deploy add
	// foo ./path/to/box.yml`, OR the literal "host" name, which never has a tree entry) fall
	// through to the single-dispatch path.
	//
	// R1 fix (found live while RDD-verifying an unrelated K5-A/W4 cutover): this used to pass
	// path="" unconditionally, on the claim that "deployName still resolves to c.Name host-side"
	// — FALSE: deployName is derived from the path (path, or c.Name at the root when path is empty),
	// so an empty path meant BOTH the deploy name AND classifyNodeTarget's "host"/"local" literal
	// check were lost — EVERY ref-based `charly deploy add <name> <ref>` with no existing charly.yml
	// entry (INCLUDING the literal `host` form) resolved target "pod" (the unconditional fallback)
	// and deployName "", then failed ResolveTarget with `deployment "": target "pod" ... not
	// connected` — a total block for this whole call shape. Reproduced live on this branch,
	// BEFORE this fix, for both `deploy add host <candy>` and `deploy add <fresh-name> <ref>`
	// (the repro is in the merging PR's body, at its tag). Passing c.Name as path lets
	// classifyNodeTarget's pathLeaf(path) check work (path="host" → target "local") and
	// dispatchOne's `if path != "" { deployName = path }` carry the real name through — node stays
	// nil (no charly.yml entry to resolve).
	if rootNode == nil {
		return c.dispatchOne(c.Name, nil, nil, nil)
	}

	// --node-only dispatches just the resolved node, skipping the nested tree walk. A VM root
	// is ALSO dispatched node-only: its nested target:pod children deploy IN the guest (the
	// host can't tree-walk a pod-in-VM), so the VM target's Add deploys them itself after the
	// VM is up (plugin-deploy-vm's PostApply). A host tree walk would wrongly try to deploy
	// them locally / double-deploy. rootVenueSSH is read plugin-side from the loaded root's
	// stamped node.Descent.Venue=="ssh" (loaderkit.LoadUnified stamps it — byte-identical to the
	// former host registry-backed nodeTraits(rootNode).Venue check); the legacy "vm:"-prefixed name
	// form is checked here too (a pure string check, no registry needed).
	if c.NodeOnly || rootVenueSSH || strings.HasPrefix(resolvedPath, "vm:") {
		return c.dispatchOne(resolvedPath, rootNode, ancestorPaths, ancestorNodes)
	}

	if err := c.walk(resolvedPath, rootNode, ancestorPaths, ancestorNodes); err != nil {
		return err
	}

	// Operator deploy path: bring up any sibling members (companion deployments) ALONGSIDE the
	// root on the shared `charly` network. A dry-run skips bring-up (nothing real was deployed).
	if c.DryRun {
		return nil
	}
	// Persist each sibling member's deploy-shaped overrides PLUGIN-SIDE BEFORE
	// deploykit.BringUpMembers runs (it no longer persists itself — #55 coneC-dsh β1), so the
	// member's declared port/volume/env + arbiter role are seeded by the time its own `charly
	// config`/`charly start` runs. Best-effort, mirroring the former bringUpMembers persist.
	persistMemberDeployOverrides(cmdCtx, rootNode)
	return deploykit.BringUpMembers(cmdCtx, rootNode, "")
}

// walk performs a pre-order traversal of node's Children, dispatching each position via dispatchOne
// (compile in-proc → resolve-target-add seam) and threading the growing ancestor path/node lists to
// its descendants — the plugin-side analogue of the OLD in-core WalkDeploymentTree callback, minus
// any executor plumbing (see the file header).
func (c *DeployAddCmd) walk(path string, node *spec.DeployNode, ancestorPaths []string, ancestorNodes []spec.DeployNode) error {
	if err := c.dispatchOne(path, node, ancestorPaths, ancestorNodes); err != nil {
		return err
	}
	if node == nil || !node.HasMembers() {
		return nil
	}
	// The IN-SUBSTRATE members deploy into this node's venue (dotted identity) and are
	// walked here pre-order; a deploy-level member is a folded top-level entry brought up
	// alongside by deploykit.BringUpMembers, never re-walked under its owner. Member entries
	// carry authored order — no key sort.
	childAncestorPaths := append(append([]string(nil), ancestorPaths...), path)
	childAncestorNodes := append(append([]spec.DeployNode(nil), ancestorNodes...), *node)
	for _, m := range node.InSubstrateMembers() {
		childPath := m.Name
		if path != "" {
			childPath = path + "." + m.Name
		}
		if err := c.walk(childPath, m.Node, childAncestorPaths, childAncestorNodes); err != nil {
			return err
		}
	}
	return nil
}

// dispatchOne handles ONE tree position: it resolves the node's target/vmEntity/opts/ref/addCandies/
// tag PLUGIN-SIDE (classifyNodeTarget/resolveVmEntity/resolveNodeOverlays/resolveNodeTemplate —
// pure functions, node_resolve.go), COMPILES the InstallPlans IN-PROC (compileNodePlans →
// compilePlansForRequest, NO OpCompile round-trip), stamps the deployID + AddCandies plugin-side,
// and — unless --dry-run (which prints the plans plugin-side and returns) — ships the ALREADY-
// COMPILED plans to the host over the ONE thin HostBuild("resolve-target-add") seam. The host does
// only the floor-M residue a plugin cannot: reconstruct the ancestor executor chain,
// loadConfigForDeploy, ResolveTarget + Add. This is the K4-C shape-2 double-bounce elimination.
func (c *DeployAddCmd) dispatchOne(path string, node *spec.DeployNode, ancestorPaths []string, ancestorNodes []spec.DeployNode) error {
	target := deploykit.ClassifyNodeTarget(node, path)
	vmEntity := venueVmEntity(path, node, ancestorPaths, ancestorNodes)

	// The per-deploy selector flags (flag > deploy entity) are applied to the
	// node the substrate receives; validation runs even on --dry-run, and the
	// persistence write below waits for a successful dispatch (selectors.go).
	flags := selectorFlags{Engine: c.Engine, Backend: c.Backend, Namespace: c.Namespace, Rootful: c.Rootful}
	effectiveNode, err := applySelectorFlags(node, selectorTargetFor(target, vmEntity), flags, "")
	if err != nil {
		return err
	}

	opts, refStr, addCandies, tag, err := c.resolveNodeOverlays(path, node)
	if err != nil {
		return err
	}
	addCandies, opts, err = resolveNodeTemplate(target, path, node, addCandies, opts)
	if err != nil {
		return err
	}

	// Compile the InstallPlans IN-PROC (the shared compilePlansForRequest — no OpCompile hop).
	// The ref came from the node's authored `image:` (not from the operator's positional ref) when
	// the two agree — the one signal that decides whether a namespace qualification may be applied
	// to it (opencharly/opencharly#1316).
	refFromImage := node != nil && node.Image != "" && refStr == node.Image
	plans, base, candySet, boxName, err := c.compileNodePlans(target, refStr, tag, path, addCandies, vmEntity, opts.BuilderImageOverride, refFromImage)
	if err != nil {
		return err
	}

	// Stamp the deployID + union AddCandies (the former host dispatchNode tail — deploykit.
	// ComputeDeployID is pure; both fields round-trip through InstallPlanView to the host). Union —
	// don't clobber: the per-plan propagation already populated p.AddCandies with the overlay-candy
	// names (explicit add_candy + transitive deps); a plain overwrite with the user-facing addCandies
	// list would drop the transitive entries (an overlay declaring add_candy:[k3s-server] would ship
	// k3s-server but not its k3s base — runtime failure).
	deployID := deploykit.ComputeDeployID(base, candySet, addCandies)
	for _, p := range plans {
		if p == nil {
			continue
		}
		p.DeployID = deployID
		seen := make(map[string]bool, len(p.AddCandies))
		for _, al := range p.AddCandies {
			seen[al] = true
		}
		for _, al := range addCandies {
			if !seen[al] {
				p.AddCandies = append(p.AddCandies, al)
				seen[al] = true
			}
		}
	}

	if c.DryRun {
		return printPlans(plans, c.Format == "json")
	}

	// Ship the compiled plans (deployID/AddCandies already stamped) to the host for
	// ResolveTarget + DeployContext + Add. deployName is the node's identity (path, or c.Name at the
	// root when path is empty) — matching the former host dispatchNode.
	views := make([]spec.InstallPlanView, 0, len(plans))
	for _, p := range plans {
		if p != nil {
			views = append(views, deploykit.WireView(p))
		}
	}
	plansJSON, err := json.Marshal(views)
	if err != nil {
		return fmt.Errorf("deploy add: marshal compiled plans: %w", err)
	}
	deployName := c.Name
	if path != "" {
		deployName = path
	}

	// The operator's positional ref and --disposable are about the deployment they named; the
	// nodes walked beneath it keep their own image and inherit its classification (D-DEP-3).
	named := deployName == c.Name
	effectiveNode = venueNode(effectiveNode, target, boxName, named && c.Ref != "")

	req := spec.DeployResolveTargetAddRequest{
		Path:             path,
		DeployName:       deployName,
		Node:             effectiveNode,
		Target:           target,
		Dir:              c.dir,
		PlansJSON:        plansJSON,
		AncestorPaths:    ancestorPaths,
		AncestorNodes:    ancestorNodes,
		NodeOnly:         c.NodeOnly,
		Pull:             opts.Pull,
		Verify:           opts.Verify,
		WithServices:     opts.WithServices,
		AllowRepoChanges: opts.AllowRepoChanges,
		AllowRootTasks:   opts.AllowRootTasks,
		SkipIncompatible: opts.SkipIncompatible,
		AssumeYes:        c.AssumeYes,
		BuilderImage:     opts.BuilderImageOverride,
		DevLocalPkg:      opts.DevLocalPkg,
	}
	if err := hostDeploySeamJSON("resolve-target-add", req, nil); err != nil {
		return err
	}
	// Persist only AFTER a successful dispatch: the substrate creates the deploy
	// entry, and a fabricated pod entry (no `image:`) would fail the next load.
	// The carry runs first: it may seed the pod entry the selector flags then patch.
	disposable := disposableFor(effectiveNode, named && c.Disposable)
	if err := persistDeployNodeCarry(cmdCtx, deployName, effectiveNode, disposable); err != nil {
		return fmt.Errorf("deploy add: persisting the node's security and disposable: %w", err)
	}
	if err := persistDeploySelectors(deployName, flags); err != nil {
		return fmt.Errorf("deploy add: persisting selector flags: %w", err)
	}
	return nil
}

// venueNode returns the node the substrate receives, carrying as `image:` the box the ref
// resolved to — for a ref-based deploy (no node, or a node without an image), and whenever the
// operator's positional ref overrides the node's image. The substrate prepares its venue from this
// field and otherwise falls back to the deploy NAME, which is not a box. It copies; the walked tree
// node is never mutated.
func venueNode(node *spec.DeployNode, target, boxName string, refGiven bool) *spec.DeployNode {
	if boxName == "" || (node != nil && node.Image != "" && !refGiven) {
		return node
	}
	out := spec.DeployNode{Target: target}
	if node != nil {
		out = *node
	}
	out.Image = boxName
	return &out
}

// ledgerLockHeldEnv is the lock-INHERITANCE marker. An ancestor `deploy del <root>`
// holds the ledger transaction lock for the WHOLE del (resolve → members-down →
// node-del-dispatch) and forks nested `deploy del <member>` children via
// deploykit.TearDownMembers. Those children re-enter DeployDelCmd.Run(); without this
// marker they re-acquire the SAME ledger lock — and flock is per-open-file-description,
// so the child blocks forever on the lock its own ancestor still holds. The ancestor
// sets this on the child env (via the ctx RunEnv, which proc.RunCharlySubcommandCtx
// merges into the forked child's environment), so the child JOINS the ancestor's
// transaction instead of opening its own. Measured live: a group bed whose root is an
// external-in-place substrate (kindcluster) with a deploy-level member stalled 30 min
// on `waiting for file lock … .ledger.lock` (charly#680).
const ledgerLockHeldEnv = "CHARLY_LEDGER_LOCK_HELD"

// ledgerLockHeld reports whether THIS invocation runs inside an ancestor's ledger
// transaction (a forked nested `deploy del <member>`): if so it must NOT re-acquire the
// lock. Reads the ctx RunEnv first (the explicit-data carrier), then os.Getenv (the
// legacy single-invocation path).
func ledgerLockHeld(ctx context.Context) bool {
	v, _ := spec.RunEnvGet(ctx, ledgerLockHeldEnv)
	return v == "1"
}

// withLedgerLockHeld returns ctx carrying the lock-inheritance marker, MERGED over any
// existing RunEnv (a bed threads CHARLY_DEPLOY_CONFIG/CHARLY_REPO_OVERRIDE through ctx —
// clobbering them would break bed isolation). Threaded onto the ctx handed to
// deploykit.TearDownMembers so every forked nested member teardown joins this
// transaction.
func withLedgerLockHeld(ctx context.Context) context.Context {
	env := spec.RunEnv{}
	for k, v := range spec.RunEnvFrom(ctx) {
		env[k] = v
	}
	env[ledgerLockHeldEnv] = "1"
	return spec.WithRunEnv(ctx, env)
}

// acquireLedgerLockForDel takes the ledger transaction lock for a top-level
// `deploy del`, or returns a no-op release when this invocation is a forked nested
// member teardown whose ancestor already holds it (lock inheritance — see
// ledgerLockHeldEnv). Extracted so the inheritance decision is unit-testable without a
// full reverse-channel Run().
func acquireLedgerLockForDel(ctx context.Context) (func(), error) {
	if ledgerLockHeld(ctx) {
		return func() {}, nil
	}
	paths, err := kit.DefaultLedgerPaths()
	if err != nil {
		return nil, err
	}
	lock, err := kit.AcquireLedgerLock(paths)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Release() }, nil
}

// Run executes `charly deploy del` (plugin-side; the deploy-del host-build seam it used to
// forward the WHOLE Run() to is retired). The ledger lock spans resolve → members-down →
// node-del-dispatch — kit.AcquireLedgerLock is a pure sdk/kit filesystem primitive, so acquiring
// it plugin-side (the compiled-in placement shares charly's own process/filesystem) reproduces
// the SAME lock scope the OLD in-core Run() held. A forked nested member teardown inherits this
// lock instead of re-acquiring it (charly#680).
func (c *DeployDelCmd) Run() error {
	release, err := acquireLedgerLockForDel(cmdCtx)
	if err != nil {
		return err
	}
	defer release()

	// PRIMARY identity gate for the TTL reaper — BEFORE resolution, and gated entirely on the flag
	// so a human `charly deploy del` reads no overlay and behaves exactly as before.
	//
	// It must precede resolution because resolution is itself the hazard: with no project tree the
	// "vm:" fallback synthesises a node from the ADDRESS ALONE, needing no recorded registration,
	// so a superseded timer would resolve and delete whichever incarnation now holds the reused
	// entity name. Checking identity first makes that fallback safe, which is what lets every
	// registration use the "vm:" form instead of only the ones whose state outlives a session.
	//
	// This is also why the gate could not stay in teardownEphemeral: on a missing ephemeral record
	// dispatchVmEphemeralTeardown returns EARLY (prior == nil) and never dispatches, so the later
	// gate is never consulted — while the domain teardown has already run. That is a concrete
	// defect this relocation fixes, not a tidiness argument. The teardownEphemeral gate REMAINS as
	// defence-in-depth for non-timer callers, which never carry this flag.
	if refuse, reason := timerDrivenDelRefusal(c.Name, c.RequireTimerUnit); refuse {
		return fmt.Errorf("ephemeral reaper %q refusing to reap %q: %s", c.RequireTimerUnit, c.Name, reason)
	}

	// Resolve the merged deploy tree + the target node PLUGIN-SIDE (resolveTreeViaLoader also
	// connects the deployment's plugins; resolveDelNode is the del_resolve.go port of the deleted
	// host seam). A tree-absent project yields a nil tree, which resolveDelNode handles via its
	// non-tree fallbacks (vm-prefix / pod-artifact).
	tree, _, _, err := resolveTreeViaLoader(c.Name, nil)
	if err != nil {
		return err
	}
	node, _, err := resolveDelNode(c.Name, tree)
	if err != nil {
		return err
	}

	// Tear down any sibling members (companion deployments) FIRST — the reverse of
	// BringUpMembers (root up → members up; members down → root down). Best-effort. Skipped on
	// a dry-run. The ctx carries the lock-inheritance marker so each forked nested member
	// teardown JOINS this transaction rather than deadlocking on the ledger lock we hold
	// (charly#680).
	var memberErr error
	if !c.DryRun {
		memberErr = deploykit.TearDownMembers(withLedgerLockHeld(cmdCtx), node)
	}

	// "vm:" is a CLI ADDRESSING hint, never an identity — strip it (spec.SplitVmAddress) so the
	// host dispatch's ResolveTarget sees the clean deploy identity (the seam no longer strips).
	// delDispatchRequest also ships the target's ROOT-FIRST ancestor chain so the host can re-derive
	// the SAME parentExec the ADD half used and hand it to Del as the VENUE (opencharly/charly#765);
	// see that function for why the chain exists.
	targetErr := hostDeploySeamJSON("deploy-node-del-dispatch", delDispatchRequest(tree, node, c), nil)

	return errors.Join(memberErr, targetErr)
}
