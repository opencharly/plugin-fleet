package deploy

import (
	"fmt"
	"os"
	"strings"

	"github.com/opencharly/sdk/kit"
	"github.com/opencharly/spec/spec"
)

// deploy_cmd.go — the command:deploy CLI GRAMMAR (P13). The `charly deploy …` Kong tree
// moved OUT of charly core into this plugin candy; the deploy ORCHESTRATION stayed core
// behind the resolve-target-add / deploy-config host-build seams (the deploy-del-resolve +
// deploy-from-box seams are DELETED — the del resolution + from-box pod path are plugin-side,
// K-wave 2 cone R2 banks B+C; mirroring how the box-build engine stayed core behind
// HostBuild("image") in P8; the VM-disk engine moved plugin-side to candy/plugin-vm/vm_build_resolve.go — the
// former HostBuild("vm-build") is DELETED). Every leaf here is THIN: it carries
// the authored Kong flags and forwards them, as the matching sdk/spec wire request, to its
// seam via hostDeploySeam — the host reconstructs the core orchestration struct and runs
// its Run() logic VERBATIM. The lone exception is `path`, which resolves entirely plugin-side
// via kit.DefaultDeployConfigPath (no host state needed, so no seam).

// DeployCmd is the `charly deploy …` command group — the CLI grammar the compiled-in
// command:deploy plugin contributes to charly's Kong tree (dispatched in-proc via
// Invoke(OpRun) → dispatchDeployCLI).
type DeployCmd struct {
	Add DeployAddCmd `cmd:"" help:"Apply a deploy: 'host' targets the local system; any other name targets a container"`
	Del DeployDelCmd `cmd:"" help:"Tear down a deploy by name"`

	FromImage DeployFromBoxCmd `cmd:"" name:"from-box" help:"Source-less deploy from a built image's baked OCI labels (no charly.yml project). Pod by default; --cluster targets Kubernetes"`

	Export DeployExportCmd `cmd:"" help:"Export effective config as charly.yml"`
	Import DeployImportCmd `cmd:"" help:"Import charly.yml file(s) into config"`
	Path   DeployPathCmd   `cmd:"" help:"Print charly.yml file path"`
	Reset  DeployResetCmd  `cmd:"" help:"Remove charly.yml overrides"`
	Show   DeployShowCmd   `cmd:"" help:"Show current charly.yml overrides"`
	Status DeployStatusCmd `cmd:"" help:"Show sync status between charly.yml and quadlet files"`
}

// DeployAddCmd is the `charly deploy add <name> [<ref>]` grammar; it forwards to the
// deploy-add host-build seam, which runs the core add orchestration VERBATIM.
type DeployAddCmd struct {
	Name string `arg:"" help:"Deploy name ('host' for local system; any other string is a container deploy name)"`
	Ref  string `arg:"" optional:"" help:"Box or candy reference (local name, ./path.yml, or github.com/org/repo[/box/<n>|/candy/<n>][@ref])"`

	// Candy overlays (repeatable).
	AddCandy []string `name:"add-candy" help:"Extra candy to apply on top of the base image (repeatable)"`

	// Plan-level flags.
	Tag      string `name:"tag" help:"Image CalVer tag (empty = newest local CalVer resolved via the ai.opencharly.version OCI label)"`
	DryRun   bool   `name:"dry-run" help:"Print the plan without executing"`
	NodeOnly bool   `name:"node-only" help:"Dispatch only the named node; do not descend into nested children (children of a pod can't deploy until the pod is started)"`
	Format   string `name:"format" default:"table" enum:"table,json" help:"Output format for --dry-run"`
	Pull     bool   `name:"pull" help:"Force re-fetch of remote refs / image pull"`
	Verify   bool   `name:"verify" help:"Re-run candy tests: on the host after install"`

	// Host-only gates.
	WithServices     bool   `name:"with-services" help:"Install systemd services (host target only)"`
	AllowRepoChanges bool   `name:"allow-repo-changes" help:"Allow repo config mutations (host target only)"`
	AllowRootTasks   bool   `name:"allow-root-tasks" help:"Allow arbitrary root cmd: tasks (host target only)"`
	SkipIncompatible bool   `name:"skip-incompatible" help:"Skip candies without host-matching format (host target only)"`
	BuilderImage     string `name:"builder-image" help:"Override the compile builder image"`
	DevLocalPkg      bool   `name:"dev-local-pkg" help:"Treat this as a disposable check-bed deploy: a localpkg candy whose package source cannot be found is a HARD FAILURE instead of a skip, so a bed can never silently install nothing, and a localpkg candy installs the in-development build even where its distro repo provides the package. The deploy-side twin of 'charly box build --dev-local-pkg'; set automatically by the check-bed runner, never on an operator deploy."`
	AssumeYes        bool   `name:"assume-yes" short:"y" help:"Assume yes; implies all allow-* gates plus skip sudo preflight"`

	// Disposable + lifecycle classification (see /charly-internals:disposable).
	Disposable bool   `name:"disposable" help:"Mark this deploy disposable (authorizes autonomous charly update; writes disposable: true into charly.yml)"`
	Lifecycle  string `name:"lifecycle" help:"Informational tier tag (scratch|dev|test|qa|staging|prod|custom). NO effect on disposability — use --disposable for that."`

	// Per-deploy selector overrides — the deploy-entity level of the W3.1
	// precedence chain (flag > deploy entity > env > settings file > default).
	// Validated against the schema-owned vocabularies and persisted onto the
	// deploy entry (selectors.go).
	Engine    string `name:"engine" help:"Container engine for this deploy (pod): overrides the deploy entity and every lower level"`
	Backend   string `name:"backend" help:"VM backend for this deploy (vm): overrides the deploy entity and every lower level"`
	Namespace string `name:"namespace" help:"containerd namespace for this deploy (pod): overrides the deploy entity and the settings file"`
	Rootful   string `name:"rootful" help:"Rootful-launch mode for this deploy (pod): overrides the deploy entity and every lower level"`

	// dir / externalSubstrates / externalSubstratesErr are INTERNAL (unexported — Kong ignores them),
	// populated once at the top of Run() from the deploy-plugins-connect preamble (dir = the host
	// os.Getwd) and the loader-threaded snapshot (externalSubstrates = the ExternalDeploySubstrates
	// DATA set, byte-exact to the host's isExternalDeploySubstrate; externalSubstratesErr = why it
	// could not be read). dispatchOne/compileNodePlans read them per node, and the substrate error is
	// REPORTED for the targets that need a substrate rather than degrading to a silent nil
	// (opencharly/plugin-fleet#10).
	dir                   string
	externalSubstrates    map[string]bool
	externalSubstratesErr error
}

// DeployAddCmd's Run() (the plugin-side deploy-tree WALK) lives in walk.go (K4-C walk port).

// DeployDelCmd is the `charly deploy del <name>` grammar; Run() (walk.go) drives the
// deploy-del-resolve / deploy-node-del-dispatch seams plus a direct deploykit.TearDownMembers
// call (#55 W3 A4 — the former deploy-members-down HostBuild seam is deleted). The AssumeYes field
// renders as `--assume-yes`, stated by an explicit `name:` tag rather than left to Kong's
// derivation from the field, with `-y` as the short form — the exact contract spec.DeployDelArgv
// relies on.
type DeployDelCmd struct {
	Name string `arg:"" help:"Deploy name (literal 'host' or a container deploy name)"`

	AssumeYes       bool `name:"assume-yes" short:"y" help:"Skip confirmation prompts"`
	KeepRepoChanges bool `name:"keep-repo-changes" help:"Don't revert repo config even at zero refcount"`
	KeepServices    bool `name:"keep-services" help:"Don't disable systemd units (just stop tracking)"`
	KeepImage       bool `name:"keep-image" help:"Don't remove the synthesized overlay image (container target only)"`
	DryRun          bool `name:"dry-run" help:"Print the teardown plan without executing"`

	// RequireTimerUnit marks this invocation as TIMER-DRIVEN and names the incarnation it was
	// registered for. Set only by the ephemeral TTL reaper unit (candy/plugin-fleet/ephemeral.go);
	// a human `charly deploy del` never passes it and takes a byte-identical path to before.
	//
	// It is a FLAG rather than an environment variable on purpose, and that is load-bearing: the
	// identity guarantee is enforced by the binary that RUNS, not the one that registered, so a
	// binary predating this check must not be able to reap. An env var would be silently ignored by
	// such a binary and it would delete with no incarnation check at all — fail-OPEN on exactly the
	// case the guard exists for. An unknown flag is a Kong parse error instead: measured on an
	// installed 2026.223.1347 binary, `deploy del <name> --assume-yes --require-timer-unit=x` exits
	// 80 with usage and never enters the command body, while the same command without the flag
	// parses and proceeds. The flag is its own version gate — a binary that cannot enforce the
	// guarantee cannot run the command.
	RequireTimerUnit string `name:"require-timer-unit" hidden:"" help:"Internal: the TTL reaper's own systemd unit; refuses if the recorded registration differs"`
}

// DeployFromBoxCmd is the `charly deploy from-box <ref> [name]` grammar. The pod path (default)
// runs ENTIRELY plugin-side (from_box_pod.go — a source-less deploy from an image's baked OCI
// labels, reaching deploy:pod's OpConfigSetup directly, no HostBuild round-trip); the --cluster
// path (Cone A shape 3) is handled plugin-side too — see deploy_from_box.go — reaching the kubernetes
// cluster lookup + the deploy:kubernetes substrate directly.
type DeployFromBoxCmd struct {
	Ref       string   `arg:"" help:"Full image ref (local or registry), e.g. ghcr.io/opencharly/selkies-kde-nvidia:latest"`
	Name      string   `arg:"" optional:"" help:"Deploy name (default: the image-ref basename without tag)"`
	Instance  string   `short:"i" name:"instance" help:"Instance name"`
	Env       []string `short:"e" name:"env" sep:"none" help:"Set container env var (KEY=VALUE)"`
	Publish   []string `name:"publish" help:"Publish an endpoint: <endpoint>=<port|auto>[@<address>]; <endpoint>= derives a port (D-PUB-1)"`
	Cluster   string   `name:"cluster" help:"Target a Kubernetes cluster profile instead of a local pod (emits Kustomize via the Kubernetes from-box path)"`
	Namespace string   `name:"namespace" help:"Kubernetes namespace override (--cluster only)"`
}

func (c *DeployFromBoxCmd) Run() error {
	if strings.HasPrefix(c.Ref, "vm:") {
		return runFromBoxVm(c)
	}
	if c.Cluster != "" {
		dir, _ := os.Getwd()
		out, err := DeployFromBox(cmdCtx, cmdExec, DeployFromBoxOpts{
			ImageRef:       c.Ref,
			DeploymentName: c.Name,
			Instance:       c.Instance,
			ClusterName:    c.Cluster,
			Namespace:      c.Namespace,
			ProjectDir:     dir,
		})
		if err != nil {
			return err
		}
		name := c.Name
		if name == "" {
			name = spec.DeriveDeploymentName(c.Ref)
		}
		fmt.Fprintf(os.Stderr, "Generated Kustomize overlay for %q at %s\n  apply with: kubectl apply -k %s\n", name, out, out)
		return nil
	}
	return runFromBoxPod(c)
}

// DeployShowCmd is the `charly deploy show [box]` grammar (K4-C: runs entirely plugin-side —
// deploykit.LoadDeployConfig/DeployKey are already sdk-portable, no seam needed).
type DeployShowCmd struct {
	Box      string `arg:"" optional:"" help:"Show overrides for a specific box"`
	Instance string `short:"i" name:"instance" help:"Instance name"`
}

func (c *DeployShowCmd) Run() error {
	return runFleetShow(c.Box, c.Instance)
}

// DeployExportCmd is the `charly deploy export [boxes…]` grammar (K4-C: runs plugin-side;
// --all reaches the project via the established InvokeProvider("build","project") seam).
type DeployExportCmd struct {
	Boxes  []string `arg:"" optional:"" help:"Boxes to export (default: all with overrides)"`
	Output string   `short:"o" help:"Write to file instead of stdout"`
	All    bool     `help:"Export all enabled boxes with all runtime fields"`
}

func (c *DeployExportCmd) Run() error {
	return runFleetExport(c.Boxes, c.Output, c.All)
}

// DeployImportCmd is the `charly deploy import <files…>` grammar (K4-C: runs plugin-side; the
// SAVE step writes plugin-side too — deploykit.SaveDeployConfig, #55 K4 config-write seam-collapse).
type DeployImportCmd struct {
	Files   []string `arg:"" help:"Deploy YAML files to import (merged left-to-right)"`
	Replace bool     `help:"Replace entire charly.yml instead of merging with existing"`
	Box     string   `name:"box" help:"Import only this box's config"`
}

func (c *DeployImportCmd) Run() error {
	return runFleetImport(c.Files, c.Replace, c.Box)
}

// DeployResetCmd is the `charly deploy reset [box]` grammar (K4-C: runs plugin-side; the SAVE
// step writes plugin-side too — deploykit.SaveDeployConfig, #55 K4 config-write seam-collapse).
type DeployResetCmd struct {
	Box      string `arg:"" optional:"" help:"Box to reset (omit to clear all)"`
	Instance string `short:"i" name:"instance" help:"Instance name"`
}

func (c *DeployResetCmd) Run() error {
	return runFleetReset(c.Box, c.Instance)
}

// DeployStatusCmd is the `charly deploy status` grammar (K4-C: runs entirely plugin-side).
type DeployStatusCmd struct{}

func (c *DeployStatusCmd) Run() error {
	return runFleetStatus()
}

// DeployPathCmd is the `charly deploy path` grammar. It resolves the per-host deploy-overlay
// path entirely plugin-side (kit.DefaultDeployConfigPath — the SAME resolver core's
// DeployConfigPath aliases, R3), so it needs no host seam.
type DeployPathCmd struct{}

func (c *DeployPathCmd) Run() error {
	path, err := kit.DefaultDeployConfigPath()
	if err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}
