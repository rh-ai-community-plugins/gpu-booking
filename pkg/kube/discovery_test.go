package kube

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

func TestBuildResourceSpecs_FullGPUOnly(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name:         "node-1",
			GPUProduct:   "NVIDIA-A100-SXM4-40GB",
			GPUMemoryMiB: 40960,
			GPUCount:     8,
			Allocatable: map[string]string{
				"nvidia.com/gpu": "8",
				"cpu":            "128",
				"memory":         "512Gi",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 40960, "NVIDIA-A100-SXM4-40GB")
	if len(specs) != 1 {
		t.Fatalf("expected 1 spec, got %d", len(specs))
	}

	s := specs[0]
	if s.Name != "NVIDIA A100 SXM4 40GB Full GPU" {
		t.Errorf("Name = %q", s.Name)
	}
	if s.Type != "nvidia.com/gpu" {
		t.Errorf("Type = %q", s.Type)
	}
	if s.Count != 8 {
		t.Errorf("Count = %d, want 8", s.Count)
	}
	if s.GPUEquivalent != 1.0 {
		t.Errorf("GPUEquivalent = %f, want 1.0", s.GPUEquivalent)
	}
	if s.Share == 0 {
		t.Error("Share should be non-zero")
	}
}

func TestBuildResourceSpecs_WithMIG(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name:         "node-1",
			GPUProduct:   "NVIDIA-H200",
			GPUMemoryMiB: 143360, // ~140 GiB
			GPUCount:     8,
			MIGStrategy:  "mixed",
			Allocatable: map[string]string{
				"nvidia.com/gpu":         "8",
				"nvidia.com/mig-3g.71gb": "8",
				"nvidia.com/mig-2g.35gb": "8",
				"nvidia.com/mig-1g.18gb": "16",
				"cpu":                    "128",
				"memory":                 "512Gi",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 143360, "NVIDIA-H200")
	if len(specs) != 4 {
		t.Fatalf("expected 4 specs, got %d: %+v", len(specs), specs)
	}

	// First should be full GPU
	if specs[0].Type != "nvidia.com/gpu" {
		t.Errorf("first spec should be full GPU, got %q", specs[0].Type)
	}
	if specs[0].Count != 8 {
		t.Errorf("full GPU count = %d, want 8", specs[0].Count)
	}

	// MIG specs sorted by memory descending
	if specs[1].Type != "nvidia.com/mig-3g.71gb" {
		t.Errorf("second spec should be mig-3g.71gb, got %q", specs[1].Type)
	}
	if specs[1].Name != "MIG 3g.71gb" {
		t.Errorf("MIG name = %q, want 'MIG 3g.71gb'", specs[1].Name)
	}
	if specs[2].Type != "nvidia.com/mig-2g.35gb" {
		t.Errorf("third spec should be mig-2g.35gb, got %q", specs[2].Type)
	}
	if specs[3].Type != "nvidia.com/mig-1g.18gb" {
		t.Errorf("fourth spec should be mig-1g.18gb, got %q", specs[3].Type)
	}

	// Verify gpuEquivalent ratios
	if specs[1].GPUEquivalent <= 0 || specs[1].GPUEquivalent >= 1.0 {
		t.Errorf("MIG 71gb gpuEquivalent should be between 0 and 1, got %f", specs[1].GPUEquivalent)
	}
	if specs[1].GPUEquivalent <= specs[2].GPUEquivalent {
		t.Errorf("MIG 71gb gpuEquiv (%f) should be > MIG 35gb gpuEquiv (%f)",
			specs[1].GPUEquivalent, specs[2].GPUEquivalent)
	}

	// Verify shares sum to ~1.0
	totalShare := 0.0
	totalEquivUnits := 0.0
	for _, s := range specs {
		totalShare += float64(s.Count) * s.Share
		totalEquivUnits += float64(s.Count) * s.GPUEquivalent
	}
	// Each spec.Share = spec.GPUEquivalent / totalEquivUnits
	// So sum(count * share) = sum(count * gpuEquiv) / totalEquivUnits = 1.0
	if totalShare < 0.99 || totalShare > 1.01 {
		t.Errorf("total share = %f, expected ~1.0", totalShare)
	}
}

func TestBuildResourceSpecs_MultiNode(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name:         "node-1",
			GPUProduct:   "NVIDIA-A100-SXM4-40GB",
			GPUMemoryMiB: 40960,
			GPUCount:     4,
			Allocatable: map[string]string{
				"nvidia.com/gpu": "4",
				"cpu":            "64",
				"memory":         "256Gi",
			},
		},
		{
			Name:         "node-2",
			GPUProduct:   "NVIDIA-A100-SXM4-40GB",
			GPUMemoryMiB: 40960,
			GPUCount:     4,
			Allocatable: map[string]string{
				"nvidia.com/gpu": "4",
				"cpu":            "64",
				"memory":         "256Gi",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 40960, "NVIDIA-A100-SXM4-40GB")
	if len(specs) != 1 {
		t.Fatalf("expected 1 spec, got %d", len(specs))
	}
	if specs[0].Count != 8 {
		t.Errorf("Count = %d, want 8 (aggregated from 2 nodes)", specs[0].Count)
	}
}

func TestBuildResourceSpecs_NoGPUs(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name: "node-1",
			Allocatable: map[string]string{
				"cpu":    "64",
				"memory": "256Gi",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 0, "")
	if specs != nil {
		t.Errorf("expected nil specs for no GPUs, got %+v", specs)
	}
}

func TestBuildResourceSpecs_MultiNodeWithMIG(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name:         "node-1",
			GPUProduct:   "NVIDIA-H100-80GB-HBM3",
			GPUMemoryMiB: 81920,
			GPUCount:     8,
			MIGStrategy:  "mixed",
			Allocatable: map[string]string{
				"nvidia.com/gpu":         "8",
				"nvidia.com/mig-3g.40gb": "16",
				"nvidia.com/mig-1g.10gb": "56",
			},
		},
		{
			Name:         "node-2",
			GPUProduct:   "NVIDIA-H100-80GB-HBM3",
			GPUMemoryMiB: 81920,
			GPUCount:     8,
			MIGStrategy:  "mixed",
			Allocatable: map[string]string{
				"nvidia.com/gpu":         "8",
				"nvidia.com/mig-3g.40gb": "16",
				"nvidia.com/mig-1g.10gb": "56",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 81920, "NVIDIA-H100-80GB-HBM3")
	if len(specs) != 3 {
		t.Fatalf("expected 3 specs, got %d: %+v", len(specs), specs)
	}

	// Full GPUs aggregated across nodes
	if specs[0].Type != "nvidia.com/gpu" || specs[0].Count != 16 {
		t.Errorf("full GPU: type=%q count=%d, want nvidia.com/gpu count=16", specs[0].Type, specs[0].Count)
	}

	// MIG aggregated across nodes
	for _, s := range specs[1:] {
		if s.Type == "nvidia.com/mig-3g.40gb" && s.Count != 32 {
			t.Errorf("mig-3g.40gb count=%d, want 32", s.Count)
		}
		if s.Type == "nvidia.com/mig-1g.10gb" && s.Count != 112 {
			t.Errorf("mig-1g.10gb count=%d, want 112", s.Count)
		}
	}
}

func TestBuildResourceSpecs_ZeroedAllocatable(t *testing.T) {
	nodes := []discoveredNode{
		{
			Name:         "node-1",
			GPUProduct:   "NVIDIA-L40S",
			GPUMemoryMiB: 49152,
			GPUCount:     8,
			Allocatable: map[string]string{
				"nvidia.com/gpu":         "8",
				"nvidia.com/mig-1g.18gb": "0",
				"nvidia.com/mig-3g.71gb": "0",
			},
		},
	}

	specs := buildResourceSpecs(nodes, 49152, "NVIDIA-L40S")
	if len(specs) != 1 {
		t.Fatalf("expected 1 spec (zeroed MIG should be skipped), got %d: %+v", len(specs), specs)
	}
	if specs[0].Type != "nvidia.com/gpu" {
		t.Errorf("expected nvidia.com/gpu, got %q", specs[0].Type)
	}
}

func TestComputeNodeTotals(t *testing.T) {
	nodes := []discoveredNode{
		{AllocCPU: 64, AllocMemoryGi: 256},
		{AllocCPU: 128, AllocMemoryGi: 512},
	}

	cpu, mem := computeNodeTotals(nodes)
	if cpu != 192 {
		t.Errorf("CPU = %d, want 192", cpu)
	}
	if mem != 768 {
		t.Errorf("Memory = %d, want 768", mem)
	}
}

func TestParseCPU(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"128", 128},
		{"64000m", 64},
		{"", 0},
		{"2", 2},
	}
	for _, tt := range tests {
		got := parseCPU(tt.input)
		if got != tt.want {
			t.Errorf("parseCPU(%q) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestParseMemoryGi(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"512Gi", 512},
		{"524288Mi", 512},
		{"536870912Ki", 512},
		{"549755813888", 512},
		{"1Ti", 1024},
		{"", 0},
	}
	for _, tt := range tests {
		got := parseMemoryGi(tt.input)
		if got != tt.want {
			t.Errorf("parseMemoryGi(%q) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestFormatGPUProductName(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"NVIDIA-A100-SXM4-40GB", "NVIDIA A100 SXM4 40GB"},
		{"NVIDIA-H200", "NVIDIA H200"},
		{"", "GPU"},
	}
	for _, tt := range tests {
		got := formatGPUProductName(tt.input)
		if got != tt.want {
			t.Errorf("formatGPUProductName(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestMatchFlavorToNodes(t *testing.T) {
	nodes := []discoveredNode{
		{
			GPUProduct:   "NVIDIA-H200",
			GPUMemoryMiB: 143360,
			Allocatable: map[string]string{
				"nvidia.com/gpu": "8",
			},
		},
	}

	flavors := []DiscoveredFlavor{
		{
			Name: "default-flavor",
			NodeLabels: map[string]string{
				"some-other-label": "value",
			},
		},
		{
			Name: "h200",
			NodeLabels: map[string]string{
				"nvidia.com/gpu.product": "NVIDIA-H200",
			},
		},
	}

	name := matchFlavorToNodes(flavors, nodes)
	if name != "h200" {
		t.Errorf("matchFlavorToNodes = %q, want 'h200'", name)
	}
}

func TestMatchFlavorToNodes_NoMatch(t *testing.T) {
	nodes := []discoveredNode{
		{GPUProduct: "NVIDIA-A100"},
	}
	flavors := []DiscoveredFlavor{
		{
			Name:       "h200",
			NodeLabels: map[string]string{"nvidia.com/gpu.product": "NVIDIA-H200"},
		},
	}
	name := matchFlavorToNodes(flavors, nodes)
	if name != "" {
		t.Errorf("expected empty, got %q", name)
	}
}

func TestMatchFlavorToNodes_EmptyFlavors(t *testing.T) {
	nodes := []discoveredNode{{GPUProduct: "NVIDIA-A100"}}
	name := matchFlavorToNodes(nil, nodes)
	if name != "" {
		t.Errorf("expected empty, got %q", name)
	}
}

// mixedClusterNodes is a cluster with three GPU models, all advertising
// nvidia.com/gpu: 3 L40S nodes (1+1+4 GPUs), 6 L4 nodes and 3 T4 nodes.
func mixedClusterNodes() []discoveredNode {
	node := func(name, product string, memMiB, gpus, cpu, memGi int, extra map[string]string) discoveredNode {
		labels := map[string]string{"nvidia.com/gpu.present": "true", "nvidia.com/gpu.product": product, "nvidia.com/gpu.count": strconv.Itoa(gpus)}
		for k, v := range extra {
			labels[k] = v
		}
		return discoveredNode{
			Name: name, GPUProduct: product, GPUMemoryMiB: memMiB, GPUCount: gpus, Labels: labels,
			Allocatable: map[string]string{"nvidia.com/gpu": strconv.Itoa(gpus)},
			Taints:      []nodeTaint{{Key: "nvidia.com/gpu", Value: strings.ToLower(product), Effect: "NoSchedule"}},
			AllocCPU:    cpu, AllocMemoryGi: memGi,
		}
	}
	pool := map[string]string{"pool": "big"}
	nodes := []discoveredNode{
		node("l40s-1", "NVIDIA-L40S", 46068, 1, 16, 64, pool),
		node("l40s-2", "NVIDIA-L40S", 46068, 1, 16, 64, pool),
		node("l40s-3", "NVIDIA-L40S", 46068, 4, 64, 256, pool),
	}
	for i := 1; i <= 6; i++ {
		nodes = append(nodes, node(fmt.Sprintf("l4-%d", i), "NVIDIA-L4", 23034, 1, 8, 32, nil))
	}
	for i := 1; i <= 3; i++ {
		nodes = append(nodes, node(fmt.Sprintf("t4-%d", i), "Tesla-T4", 15360, 1, 4, 16, nil))
	}
	return nodes
}

func TestDiscoverFrom_MixedModels(t *testing.T) {
	generic := DiscoveredFlavor{Name: "gpu", NodeLabels: map[string]string{"nvidia.com/gpu.present": "true"}}
	got := discoverFrom(mixedClusterNodes(), []DiscoveredFlavor{generic})

	want := []struct {
		name, typ, flavor string
		count, cpu, mem   int
	}{
		{"NVIDIA L4 Full GPU", "nvidia-l4/nvidia.com/gpu", "nvidia-l4", 6, 48, 192},
		{"NVIDIA L40S Full GPU", "nvidia-l40s/nvidia.com/gpu", "nvidia-l40s", 6, 96, 384},
		{"Tesla T4 Full GPU", "tesla-t4/nvidia.com/gpu", "tesla-t4", 3, 12, 48},
	}
	if len(got.Resources) != len(want) || len(got.Flavors) != len(want) {
		t.Fatalf("resources = %+v\nflavors = %+v", got.Resources, got.Flavors)
	}
	for i, w := range want {
		s, f := got.Resources[i], got.Flavors[i]
		if s.Name != w.name || s.Type != w.typ || s.Resource != "nvidia.com/gpu" || s.Flavor != w.flavor || s.Count != w.count {
			t.Errorf("spec %d = %+v, want %s %s count %d on %s", i, s, w.name, w.typ, w.count, w.flavor)
		}
		if s.Share != 1.0/float64(w.count) {
			t.Errorf("spec %d share = %v, want 1/%d (share within its flavor)", i, s.Share, w.count)
		}
		if f.Name != w.flavor || f.Exists || f.CPU != w.cpu || f.Memory != w.mem {
			t.Errorf("flavor %d = %+v, want %s (to create) cpu %d mem %d", i, f, w.flavor, w.cpu, w.mem)
		}
		if f.NodeLabels["nvidia.com/gpu.product"] != f.Product || len(f.NodeLabels) != 1 {
			t.Errorf("flavor %s nodeLabels = %v, want only the product", f.Name, f.NodeLabels)
		}
		if len(f.Tolerations) != 1 || f.Tolerations[0]["value"] != strings.ToLower(f.Product) {
			t.Errorf("flavor %s tolerations = %v, want its own nodes' taint only", f.Name, f.Tolerations)
		}
	}
	if got.FlavorName != "" || got.TotalCPU != 156 || got.TotalMemory != 624 {
		t.Errorf("flavorName=%q totalCPU=%d totalMemory=%d", got.FlavorName, got.TotalCPU, got.TotalMemory)
	}
}

func flavorNamesOf(r *DiscoveryResult) string {
	var names []string
	for _, f := range r.Flavors {
		names = append(names, f.Name)
	}
	return strings.Join(names, ",")
}

func typesOf(r *DiscoveryResult) string {
	var types []string
	for _, s := range r.Resources {
		types = append(types, fmt.Sprintf("%s:%d", s.Type, s.Count))
	}
	return strings.Join(types, ",")
}

func TestDiscoverFrom_MixedModelsUsesPerModelFlavor(t *testing.T) {
	flavors := []DiscoveredFlavor{
		{Name: "default-flavor"},
		{Name: "any-gpu"}, // no nodeLabels: selects every model
		{Name: "big-pool", NodeLabels: map[string]string{"pool": "big"}},
		{Name: "l40s", NodeLabels: map[string]string{"nvidia.com/gpu.product": "NVIDIA-L40S"}},
		{Name: "l4-and-t4", NodeLabels: map[string]string{"nvidia.com/gpu.count": "1"}}, // also selects 2 L40S nodes
	}
	got := discoverFrom(mixedClusterNodes(), flavors)
	if names := flavorNamesOf(got); names != "nvidia-l4,l40s,tesla-t4" {
		t.Errorf("flavors = %v, want nvidia-l4,l40s,tesla-t4 (exact product match preferred, generic and overlapping flavors skipped)", names)
	}
	if !got.Flavors[1].Exists || got.Flavors[0].Exists {
		t.Errorf("exists = %v/%v, want the existing l40s flavor only", got.Flavors[0].Exists, got.Flavors[1].Exists)
	}
	// The key follows the model, not its flavor.
	if got.Resources[1].Type != "nvidia-l40s/nvidia.com/gpu" || got.Resources[1].Flavor != "l40s" {
		t.Errorf("L40S spec = %+v", got.Resources[1])
	}

	// Without the product flavor, a flavor on another label selecting
	// exactly the model's nodes qualifies.
	got = discoverFrom(mixedClusterNodes(), flavors[:3])
	if got.Flavors[1].Name != "big-pool" {
		t.Errorf("L40S flavor = %q, want big-pool", got.Flavors[1].Name)
	}
}

func TestDiscoverFrom_SingleModelKeepsFlavor(t *testing.T) {
	var nodes []discoveredNode
	for _, n := range mixedClusterNodes() {
		if n.GPUProduct == "NVIDIA-L40S" {
			n.Allocatable["nvidia.com/mig-1g.12gb"] = "2"
			nodes = append(nodes, n)
		}
	}
	generic := DiscoveredFlavor{Name: "gpu-pool", NodeLabels: map[string]string{"nvidia.com/gpu.present": "true"}}
	got := discoverFrom(nodes, []DiscoveredFlavor{generic})
	if got.FlavorName != "gpu-pool" || len(got.Flavors) != 1 || !got.Flavors[0].Exists {
		t.Fatalf("flavorName = %q, flavors = %+v, want the existing generic flavor", got.FlavorName, got.Flavors)
	}
	if typesOf(got) != "nvidia-l40s/nvidia.com/gpu:6,nvidia-l40s/nvidia.com/mig-1g.12gb:6" || got.Resources[1].Name != "MIG 1g.12gb" {
		t.Errorf("resources = %+v, want model keys and unprefixed MIG names", got.Resources)
	}

	// A new node not yet labeled by GPU feature discovery joins the model:
	// nothing changes.
	joining := discoveredNode{Name: "new", Labels: map[string]string{"nvidia.com/gpu.present": "true"}, Allocatable: map[string]string{}}
	again := discoverFrom(append(nodes, joining), []DiscoveredFlavor{generic})
	if again.FlavorName != "gpu-pool" || typesOf(again) != typesOf(got) {
		t.Errorf("with a joining node: flavor %q, resources %s", again.FlavorName, typesOf(again))
	}

	// No matching flavor: the configured default, created on every GPU node.
	got = discoverFrom(nodes, nil)
	if f := got.Flavors[0]; f.Name != database.FlavorName() || f.Exists || f.NodeLabels["nvidia.com/gpu.present"] != "true" {
		t.Errorf("flavor = %+v, want %s on nvidia.com/gpu.present", f, database.FlavorName())
	}
}

func TestDiscoverFrom_NodesWithoutProduct(t *testing.T) {
	node := func(name, product, gpus string) discoveredNode {
		return discoveredNode{Name: name, GPUProduct: product, Labels: map[string]string{"nvidia.com/gpu.present": "true"},
			Allocatable: map[string]string{"nvidia.com/gpu": gpus}}
	}
	// No node labeled: one "GPU" model, as before.
	got := discoverFrom([]discoveredNode{node("a", "", "2"), node("b", "", "2")}, nil)
	if typesOf(got) != "gpu/nvidia.com/gpu:4" || got.Resources[0].Name != "GPU Full GPU" || got.FlavorName != database.FlavorName() {
		t.Errorf("unlabeled cluster: %s %+v", typesOf(got), got.Resources)
	}
	// One labeled model: unlabeled nodes join it.
	got = discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S", "4"), node("b", "", "2")}, nil)
	if typesOf(got) != "nvidia-l40s/nvidia.com/gpu:6" || got.FlavorName == "" {
		t.Errorf("one model: %s flavorName=%q", typesOf(got), got.FlavorName)
	}
	// Several models: unlabeled nodes are left out, no "gpu" flavor.
	got = discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S", "4"), node("b", "Tesla-T4", "1"), node("c", "", "2")}, nil)
	if typesOf(got) != "nvidia-l40s/nvidia.com/gpu:4,tesla-t4/nvidia.com/gpu:1" || flavorNamesOf(got) != "nvidia-l40s,tesla-t4" {
		t.Errorf("mixed: %s flavors %s", typesOf(got), flavorNamesOf(got))
	}
}

// sharesOf lists "type:share" for the specs, shares rounded to 3 decimals.
func sharesOf(r *DiscoveryResult) string {
	var out []string
	for _, s := range r.Resources {
		out = append(out, fmt.Sprintf("%s:%.3f", s.Type, s.Share))
	}
	return strings.Join(out, ",")
}

// Transient gaps (GPU feature discovery or device plugin restarting) keep the
// keys, with Count 0, and the shares of the last full discovery.
func TestDiscoverWith_TransientGapsKeepKeys(t *testing.T) {
	node := func(name, product string, alloc map[string]string) discoveredNode {
		return discoveredNode{Name: name, GPUProduct: product, Labels: map[string]string{"nvidia.com/gpu.present": "true"}, Allocatable: alloc}
	}
	gpus := func(n string) map[string]string { return map[string]string{"nvidia.com/gpu": n} }
	pool := []DiscoveredFlavor{{Name: "gpu-pool", NodeLabels: map[string]string{"nvidia.com/gpu.present": "true"}}}

	t.Run("single model, every node unlabeled", func(t *testing.T) {
		mem := &discoveryMemory{}
		before := discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4"))}, pool, mem)
		during := discoverWith([]discoveredNode{node("a", "", gpus("4"))}, pool, mem)
		if typesOf(during) != typesOf(before) || during.FlavorName != "gpu-pool" || during.Provisional {
			t.Errorf("during: %s flavor %q provisional %v, want %s", typesOf(during), during.FlavorName, during.Provisional, typesOf(before))
		}
		// No node with a product label at all (no GPU feature discovery):
		// final, keyed gpu/<resource>.
		if fresh := discoverFrom([]discoveredNode{node("a", "", gpus("4"))}, pool); fresh.Provisional || typesOf(fresh) != "gpu/nvidia.com/gpu:4" {
			t.Errorf("unlabeled cluster: provisional=%v %s", fresh.Provisional, typesOf(fresh))
		}
		// Restart with one node not labeled yet among labeled ones:
		// provisional (no key migration), unknown node folded for now.
		mixed := discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4")), node("bad", "", map[string]string{})}, pool)
		if !mixed.Provisional || typesOf(mixed) != "nvidia-l40s/nvidia.com/gpu:4" {
			t.Errorf("one unlabeled node: provisional=%v %s", mixed.Provisional, typesOf(mixed))
		}
	})

	t.Run("T4 node loses its label and its GPU", func(t *testing.T) {
		mem := &discoveryMemory{}
		before := discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4")), node("b", "Tesla-T4", gpus("1"))}, nil, mem)
		during := discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4")), node("b", "", gpus("0"))}, nil, mem)
		if typesOf(during) != "nvidia-l40s/nvidia.com/gpu:4,tesla-t4/nvidia.com/gpu:0" || flavorNamesOf(during) != flavorNamesOf(before) {
			t.Errorf("during: %s flavors %s", typesOf(during), flavorNamesOf(during))
		}
		if sharesOf(during) != sharesOf(before) {
			t.Errorf("shares %s, want %s", sharesOf(during), sharesOf(before))
		}
		// The T4 node is gone for good: so is its model.
		gone := discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4"))}, nil, mem)
		back := discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", gpus("4")), node("b", "Tesla-T4", gpus("0"))}, nil, mem)
		if typesOf(gone) != "nvidia-l40s/nvidia.com/gpu:4" || typesOf(back) != "nvidia-l40s/nvidia.com/gpu:4" {
			t.Errorf("after removal: %s, then %s (forgotten model, no GPU yet)", typesOf(gone), typesOf(back))
		}
	})

	t.Run("MIG-only model at zero", func(t *testing.T) {
		mem := &discoveryMemory{}
		mig := func(n string) map[string]string {
			return map[string]string{"nvidia.com/mig-1g.5gb": n, "nvidia.com/mig-3g.20gb": n}
		}
		l40s := node("a", "NVIDIA-L40S", gpus("4"))
		a100 := node("m", "NVIDIA-A100", mig("2"))
		a100.GPUMemoryMiB = 40960
		before := discoverWith([]discoveredNode{l40s, a100}, nil, mem)
		a100.Allocatable = mig("0")
		during := discoverWith([]discoveredNode{l40s, a100}, nil, mem)
		want := "nvidia-a100/nvidia.com/mig-3g.20gb:0,nvidia-a100/nvidia.com/mig-1g.5gb:0,nvidia-l40s/nvidia.com/gpu:4"
		if typesOf(during) != want || sharesOf(during) != sharesOf(before) {
			t.Errorf("during: %s / %s\nwant %s / %s", typesOf(during), sharesOf(during), want, sharesOf(before))
		}
	})
}

// A model that changes its layout (MIG reconfiguration) gets the new layout
// only: no ghost types from earlier layouts, shares of the current one.
func TestDiscoverWith_LayoutChangeNoGhosts(t *testing.T) {
	a100 := func(alloc map[string]string) []discoveredNode {
		return []discoveredNode{{Name: "a", GPUProduct: "NVIDIA-A100", GPUMemoryMiB: 40960, Allocatable: alloc,
			Labels: map[string]string{"nvidia.com/gpu.present": "true"}}}
	}
	mem := &discoveryMemory{}
	got := discoverWith(a100(map[string]string{"nvidia.com/mig-1g.5gb": "7"}), nil, mem)
	if typesOf(got) != "nvidia-a100/nvidia.com/mig-1g.5gb:7" {
		t.Fatalf("MIG layout: %s", typesOf(got))
	}
	for i := 0; i < 3; i++ {
		got = discoverWith(a100(map[string]string{"nvidia.com/gpu": "1"}), nil, mem)
	}
	if typesOf(got) != "nvidia-a100/nvidia.com/gpu:1" || sharesOf(got) != "nvidia-a100/nvidia.com/gpu:1.000" {
		t.Errorf("full GPU layout: %s / %s", typesOf(got), sharesOf(got))
	}
	got = discoverWith(a100(map[string]string{"nvidia.com/mig-2g.10gb": "3"}), nil, mem)
	if typesOf(got) != "nvidia-a100/nvidia.com/mig-2g.10gb:3" || sharesOf(got) != "nvidia-a100/nvidia.com/mig-2g.10gb:0.333" {
		t.Errorf("second MIG layout: %s / %s", typesOf(got), sharesOf(got))
	}
	// Driver restart: nothing advertised, the last layout stays at 0.
	got = discoverWith(a100(map[string]string{}), nil, mem)
	if typesOf(got) != "nvidia-a100/nvidia.com/mig-2g.10gb:0" || sharesOf(got) != "nvidia-a100/nvidia.com/mig-2g.10gb:0.333" {
		t.Errorf("during restart: %s / %s", typesOf(got), sharesOf(got))
	}
}

func TestDiscoverFrom_NameCollisions(t *testing.T) {
	node := func(name, product string) discoveredNode {
		return discoveredNode{Name: name, GPUProduct: product, Labels: map[string]string{"nvidia.com/gpu.present": "true"},
			Allocatable: map[string]string{"nvidia.com/gpu": "1"}}
	}
	// Two products that sanitize to the same name.
	got := discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S"), node("b", "NVIDIA_L40S")}, nil)
	if typesOf(got) != "nvidia-l40s/nvidia.com/gpu:1,nvidia-l40s-2/nvidia.com/gpu:1" || flavorNamesOf(got) != "nvidia-l40s,nvidia-l40s-2" {
		t.Errorf("sanitized collision: %s flavors %s", typesOf(got), flavorNamesOf(got))
	}
	// The generated name is an existing flavor that selects every GPU node,
	// or the flavor matched by another model.
	flavors := []DiscoveredFlavor{
		{Name: "tesla-t4", NodeLabels: map[string]string{"nvidia.com/gpu.present": "true"}},
		{Name: "nvidia-l4", NodeLabels: map[string]string{"nvidia.com/gpu.product": "NVIDIA-L40S"}},
	}
	got = discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S"), node("b", "Tesla-T4"), node("c", "NVIDIA-L4")}, flavors)
	if flavorNamesOf(got) != "nvidia-l4-2,nvidia-l4,tesla-t4-2" {
		t.Errorf("flavors = %s, want nvidia-l4-2,nvidia-l4,tesla-t4-2", flavorNamesOf(got))
	}
	if typesOf(got) != "nvidia-l4/nvidia.com/gpu:1,nvidia-l40s/nvidia.com/gpu:1,tesla-t4/nvidia.com/gpu:1" {
		t.Errorf("keys = %s, want one per model", typesOf(got))
	}
}

func TestBuildResourceSpecs_MemoryGB(t *testing.T) {
	nodes := []discoveredNode{{
		Name:        "node-1",
		Allocatable: map[string]string{"nvidia.com/gpu": "2", "nvidia.com/mig-1g.18gb": "4"},
	}}

	// Full GPU: label MiB rounded to GB (L40S reports 46068 MiB); MIG: size from the name.
	specs := buildResourceSpecs(nodes, 46068, "NVIDIA-L40S")
	if len(specs) != 2 {
		t.Fatalf("expected 2 specs, got %d", len(specs))
	}
	if specs[0].MemoryGB != 45 {
		t.Errorf("full GPU MemoryGB = %d, want 45", specs[0].MemoryGB)
	}
	if specs[1].MemoryGB != 18 {
		t.Errorf("MIG MemoryGB = %d, want 18", specs[1].MemoryGB)
	}

	// carryOver keeps the field.
	mem := &discoveryMemory{specs: map[string][]database.GPUResourceSpec{}}
	mem.carryOver("p", specs)
	if got := mem.carryOver("p", nil); got[0].MemoryGB != 45 || got[0].Count != 0 {
		t.Errorf("carryOver lost MemoryGB: %+v", got[0])
	}

	// No label: full GPU has no memory and the field is left out of the JSON.
	specs = buildResourceSpecs(nodes[:1], 0, "NVIDIA-L40S")
	if specs[0].MemoryGB != 0 {
		t.Errorf("MemoryGB without label = %d, want 0", specs[0].MemoryGB)
	}
	b, _ := json.Marshal(specs[0])
	if strings.Contains(string(b), "memoryGB") {
		t.Errorf("memoryGB should be omitted: %s", b)
	}
}

func TestBuildResourceSpecs_SuffixedMIG(t *testing.T) {
	nodes := []discoveredNode{{
		Name: "node-1", GPUProduct: "NVIDIA-A100-SXM4-40GB", GPUMemoryMiB: 40960, GPUCount: 1,
		Allocatable: map[string]string{
			"nvidia.com/mig-1g.5gb":        "2",
			"nvidia.com/mig-1g.5gb.me":     "1",
			"nvidia.com/mig-1g.5gb-me":     "1",
			"nvidia.com/mig-1g.5gb.me.all": "1",
			"nvidia.com/mig-1g.5gb+me":     "9", // "+" is not a valid resource name: ignored
		},
	}}
	got := map[string]database.GPUResourceSpec{}
	for _, s := range buildResourceSpecs(nodes, 40960, "NVIDIA-A100-SXM4-40GB") {
		got[s.Type] = s
	}
	if len(got) != 4 {
		t.Fatalf("want 4 specs, got %v", got)
	}
	for res, name := range map[string]string{
		"nvidia.com/mig-1g.5gb":        "MIG 1g.5gb",
		"nvidia.com/mig-1g.5gb.me":     "MIG 1g.5gb+me",
		"nvidia.com/mig-1g.5gb-me":     "MIG 1g.5gb-me",
		"nvidia.com/mig-1g.5gb.me.all": "MIG 1g.5gb+me.all",
	} {
		if got[res].Name != name || got[res].MemoryGB != 5 {
			t.Errorf("%s: got name %q memory %d", res, got[res].Name, got[res].MemoryGB)
		}
	}
}
