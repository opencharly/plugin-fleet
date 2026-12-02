package deploy

import (
	"testing"

	"github.com/opencharly/sdk/deploykit"
	"github.com/opencharly/spec/spec"
)

// provides_test.go — relocated (in part) from charly/provides_test.go (#55 decoupling, Batch
// A): these 6 tests assert deploykit.RemoveBySource/PodAwareEnvProvides or
// kit.AllocateAutoPorts/ResolveDeployPorts/ParsePortMapping directly, zero charly dep. The 3
// TestPodAwareMCPProvides* tests (asserting spec.PodAwareMCPProvides, already pure spec — no
// sdk/kit or sdk/deploykit import needed) stay in charly.

func TestRemoveBySource(t *testing.T) {
	entries := []spec.MCPProvideEntry{
		{Name: "jupyter", URL: "http://charly-jupyter:8888/mcp", Source: "jupyter"},
		{Name: "code-search", URL: "http://charly-search:3100/mcp", Source: "search"},
	}

	got, removed := deploykit.RemoveBySource(entries, "jupyter")
	if !removed {
		t.Error("removeBySource should report removal")
	}
	if len(got) != 1 || got[0].Name != "code-search" {
		t.Errorf("removeBySource = %v, want only code-search", got)
	}

	got2, removed2 := deploykit.RemoveBySource(entries, "nonexistent")
	if removed2 {
		t.Error("removeBySource should not report removal for nonexistent source")
	}
	if len(got2) != 2 {
		t.Errorf("deploykit.RemoveBySource(nonexistent) should keep all entries, got %d", len(got2))
	}
}

func TestPodAwareEnvProvides(t *testing.T) {
	entries := []spec.EnvProvideEntry{
		{Name: "OLLAMA_HOST", Value: "http://charly-combined:11434", Source: "combined-image"},
		{Name: "PGHOST", Value: "charly-postgresql", Source: "postgresql-image"},
	}

	// Pod case: consumer IS the combined-image — own entries resolve to localhost
	got := deploykit.PodAwareEnvProvides(entries, "combined-image", "charly-combined")
	if len(got) != 2 {
		t.Fatalf("podAwareEnvProvides should return 2 entries, got %d", len(got))
	}
	// Local entry should use localhost
	if got[0].Name != "OLLAMA_HOST" || got[0].Value != "http://localhost:11434" {
		t.Errorf("pod-local entry: got %+v, want localhost URL", got[0])
	}
	// Remote entry should keep hostname
	if got[1].Name != "PGHOST" || got[1].Value != "charly-postgresql" {
		t.Errorf("cross-container entry: got %+v, want original value", got[1])
	}
}

func TestPodAwareEnvProvidesLocalPrecedence(t *testing.T) {
	// Both local and remote provide the same env var name
	entries := []spec.EnvProvideEntry{
		{Name: "OLLAMA_HOST", Value: "http://charly-combined:11434", Source: "combined-image"},
		{Name: "OLLAMA_HOST", Value: "http://charly-standalone:11434", Source: "standalone"},
	}

	got := deploykit.PodAwareEnvProvides(entries, "combined-image", "charly-combined")
	if len(got) != 1 {
		t.Fatalf("podAwareEnvProvides with name conflict: got %d entries, want 1 (local wins)", len(got))
	}
	if got[0].Value != "http://localhost:11434" {
		t.Errorf("local should win: got Value %q, want localhost", got[0].Value)
	}
}

func TestPodAwareEnvProvidesCrossContainer(t *testing.T) {
	// Consumer is a different image — all entries are remote
	entries := []spec.EnvProvideEntry{
		{Name: "OLLAMA_HOST", Value: "http://charly-ollama:11434", Source: "ollama-image"},
	}

	got := deploykit.PodAwareEnvProvides(entries, "hermes-image", "charly-hermes")
	if len(got) != 1 {
		t.Fatalf("cross-container: got %d entries, want 1", len(got))
	}
	if got[0].Value != "http://charly-ollama:11434" {
		t.Errorf("cross-container should keep original value: got %q", got[0].Value)
	}
}
