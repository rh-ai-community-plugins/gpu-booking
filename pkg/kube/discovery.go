package kube

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

var (
	DiscoveryEnabled  bool
	DiscoveryInterval int // seconds between re-discoveries
)

type discoveredNode struct {
	Name          string
	GPUProduct    string
	GPUMemoryMiB  int
	GPUCount      int
	MIGStrategy   string
	Labels        map[string]string
	Allocatable   map[string]string
	Taints        []nodeTaint
	AllocCPU      int
	AllocMemoryGi int
}

type nodeTaint struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Effect string `json:"effect"`
}

// DiscoveredFlavor is a ResourceFlavor: listed from the cluster (Name,
// NodeLabels), or the flavor of one GPU model in a DiscoveryResult, which
// syncFlavors creates with NodeLabels and Tolerations when it does not
// exist.
type DiscoveredFlavor struct {
	Name        string            `json:"name"`
	Product     string            `json:"product"`
	NodeLabels  map[string]string `json:"nodeLabels,omitempty"`
	Tolerations []map[string]any  `json:"tolerations,omitempty"`
	Exists      bool              `json:"exists"`
	CPU         int               `json:"cpu"`
	Memory      int               `json:"memory"`
}

type DiscoveryResult struct {
	Resources   []database.GPUResourceSpec
	TotalCPU    int
	TotalMemory int
	FlavorName  string // the flavor on a single-model cluster, "" otherwise
	Flavors     []DiscoveredFlavor
	// Provisional: some GPU nodes had a known model and others not, so the
	// latter may sit in the wrong model for now.
	Provisional bool `json:"-"`
	// NodeFlavors maps each GPU node of a model group to its flavor; GPU
	// nodes left out of every group are absent.
	NodeFlavors map[string]string `json:"-"`
}

// lastFlavors holds the flavors of the last applied discovery, for
// syncFlavors.
var lastFlavors atomic.Pointer[[]DiscoveredFlavor]

// lastNodeFlavors holds the node -> flavor map of the last applied
// discovery, for the detection of GPUs in use outside Kueue.
var lastNodeFlavors atomic.Pointer[map[string]string]

func InitDiscovery() {
	if !DiscoveryEnabled {
		slog.Info("gpu discovery: disabled")
		return
	}
	if k8sHost == "" || k8sToken == "" {
		slog.Info("gpu discovery: no k8s client, skipping")
		return
	}

	result, err := RunDiscovery()
	if err != nil {
		slog.Error("gpu discovery: initial discovery failed, using static config", "error", err)
	} else if result != nil {
		ApplyDiscoveryResult(result)
		slog.Info("gpu discovery: initial config applied",
			"resources", len(result.Resources),
			"totalCPU", result.TotalCPU,
			"totalMemory", result.TotalMemory,
			"flavors", len(result.Flavors))
	} else {
		slog.Info("gpu discovery: no GPU nodes found, keeping static config")
	}

	go discoveryLoop()
}

// ApplyDiscoveryResult makes a discovery result the current GPU config.
func ApplyDiscoveryResult(result *DiscoveryResult) {
	totals := map[string]database.FlavorCapacity{}
	for _, f := range result.Flavors {
		totals[f.Name] = database.FlavorCapacity{CPU: f.CPU, Memory: f.Memory}
	}
	database.SetGPUConfig(&database.GPUConfig{
		Resources:    result.Resources,
		TotalCPU:     result.TotalCPU,
		TotalMemory:  result.TotalMemory,
		FlavorName:   result.FlavorName,
		FlavorTotals: totals,
		Provisional:  result.Provisional,
	})
	flavors := result.Flavors
	lastFlavors.Store(&flavors)
	nodeFlavors := result.NodeFlavors
	lastNodeFlavors.Store(&nodeFlavors)
	discoveryApplied.Store(true)
}

// discoveryApplied is set once a discovery has been applied. Until then, with
// discovery on, the reservation sync waits: the built-in fallback config's
// keys match no booking.
var discoveryApplied atomic.Bool

// loggedWarnings holds the warnings already logged by warnOnce.
// ponytail: grows with each distinct warning (a handful per config change);
// reset it if configs churn for months without a restart.
var loggedWarnings sync.Map

// warnOnce logs a warning the first time this message and these attributes
// are seen: discovery and the sync run every few minutes.
func warnOnce(msg string, args ...any) {
	if _, seen := loggedWarnings.LoadOrStore(fmt.Sprint(msg, args), true); !seen {
		slog.Warn(msg, args...)
	}
}

func discoveryLoop() {
	interval := DiscoveryInterval
	if interval <= 0 {
		interval = 300
	}
	for {
		time.Sleep(time.Duration(interval) * time.Second)
		result, err := RunDiscovery()
		if err != nil {
			slog.Error("gpu discovery: periodic discovery failed", "error", err)
			continue
		}
		if result != nil {
			ApplyDiscoveryResult(result)
			slog.Info("gpu discovery: config updated",
				"resources", len(result.Resources),
				"flavors", len(result.Flavors))
		}
	}
}

func RunDiscovery() (*DiscoveryResult, error) {
	nodes, err := discoverGPUNodes()
	if err != nil {
		return nil, fmt.Errorf("discovering GPU nodes: %w", err)
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	flavors, _ := discoverResourceFlavors()
	result := discoverWith(nodes, flavors, &liveMemory)
	if !ManageBaseline {
		for _, f := range result.Flavors {
			if !f.Exists {
				warnOnce("gpu discovery: no Kueue ResourceFlavor matches this GPU model and kueue.manageBaseline is off; create it, or bookings of this model cannot be admitted",
					"flavor", f.Name, "product", f.Product, "nodeLabels", f.NodeLabels)
			}
		}
	}
	return result, nil
}

// discoveryMemory keeps what earlier discoveries saw, so a GPU node that
// briefly loses its product label or its allocatable GPUs (GPU feature
// discovery or device plugin restart) does not change the booking keys.
// ponytail: process memory only. After a restart during such a gap the
// affected keys are missing; bookings on them are held (their queue stays
// until it expires), not drained. Persist it if gaps outlive restarts.
type discoveryMemory struct {
	mu      sync.Mutex
	product map[string]string                     // node name -> last product label
	specs   map[string][]database.GPUResourceSpec // product -> last specs it advertised
}

var liveMemory discoveryMemory

// discoverFrom runs discoverWith without memory of earlier discoveries.
func discoverFrom(nodes []discoveredNode, flavors []DiscoveredFlavor) *DiscoveryResult {
	return discoverWith(nodes, flavors, &discoveryMemory{})
}

// discoverWith builds the GPU config from the GPU nodes and the existing
// ResourceFlavors: one group of specs per GPU model (nvidia.com/gpu.product),
// each on its own flavor, keyed "<model>/<resource>".
func discoverWith(nodes []discoveredNode, flavors []DiscoveredFlavor, mem *discoveryMemory) *DiscoveryResult {
	mem.mu.Lock()
	defer mem.mu.Unlock()
	if mem.product == nil {
		mem.product, mem.specs = map[string]string{}, map[string][]database.GPUResourceSpec{}
	}
	known, unknown := false, false
	seenNodes := map[string]bool{}
	nodes = append([]discoveredNode(nil), nodes...)
	for i, n := range nodes {
		seenNodes[n.Name] = true
		switch {
		case n.GPUProduct != "":
			mem.product[n.Name] = n.GPUProduct
			known = true
		case mem.product[n.Name] != "":
			nodes[i].GPUProduct = mem.product[n.Name]
			known = true
		default:
			unknown = true
		}
	}
	for name := range mem.product {
		if !seenNodes[name] {
			delete(mem.product, name)
		}
	}

	groups := map[string][]discoveredNode{}
	var unlabeled []string
	for _, n := range nodes {
		if n.GPUProduct != "" {
			groups[n.GPUProduct] = append(groups[n.GPUProduct], n)
		} else {
			unlabeled = append(unlabeled, n.Name)
		}
	}
	// Nodes without a product label (GPU feature discovery not done yet)
	// join the only model, or form the "GPU" group when no node has one.
	switch len(groups) {
	case 0:
		groups[""] = nodes
	case 1:
		for p := range groups {
			for _, n := range nodes {
				if n.GPUProduct == "" {
					groups[p] = append(groups[p], n)
				}
			}
		}
	default:
		if len(unlabeled) > 0 {
			warnOnce("gpu discovery: GPU nodes without nvidia.com/gpu.product are left out: their model is unknown on a cluster with several models", "nodes", unlabeled)
		}
	}
	products := make([]string, 0, len(groups))
	for p := range groups {
		products = append(products, p)
	}
	sort.Strings(products)
	single := len(products) == 1

	existing := map[string]bool{}
	for _, f := range flavors {
		existing[f.Name] = true
	}
	// Flavor per model: on a single-model cluster, the old choice (so
	// upgrades keep their flavor); otherwise a flavor selecting exactly the
	// model's nodes, else a new one named after the model.
	names := make([]string, len(products))
	taken := map[string]bool{}
	for i, product := range products {
		if single {
			names[i] = matchFlavorToNodes(flavors, groups[product])
			if names[i] == "" {
				names[i] = database.FlavorName()
			}
		} else {
			names[i] = matchGroupFlavor(flavors, product, nodes)
		}
		taken[names[i]] = names[i] != ""
	}
	models := map[string]bool{}

	result := &DiscoveryResult{NodeFlavors: map[string]string{}}
	var specs []database.GPUResourceSpec
	for i, product := range products {
		group := groups[product]
		// ponytail: the -2 suffix goes to the later product in sort order, so
		// it can move if the first one disappears; such collisions are unlikely.
		model := uniqueName(sanitizeK8sName(formatGPUProductName(product)), models, "model key", product)
		models[model] = true
		f := DiscoveredFlavor{Name: names[i], Product: product}
		if single {
			f.NodeLabels = map[string]string{"nvidia.com/gpu.present": "true"}
		} else {
			f.NodeLabels = map[string]string{"nvidia.com/gpu.product": product}
			if f.Name == "" {
				if existing[model] {
					warnOnce("gpu discovery: ResourceFlavor exists but its nodeLabels do not select exactly this GPU model's nodes; using another name",
						"flavor", model, "product", product)
				}
				inUse := map[string]bool{}
				for n := range existing {
					inUse[n] = true
				}
				for n, t := range taken {
					inUse[n] = inUse[n] || t
				}
				f.Name = uniqueName(model, inUse, "flavor name", product)
				taken[f.Name] = true
			}
		}
		f.Exists = existing[f.Name]
		for _, n := range group {
			result.NodeFlavors[n.Name] = f.Name
		}
		f.Tolerations = tolerationsFor(group)
		f.CPU, f.Memory = computeNodeTotals(group)
		result.Flavors = append(result.Flavors, f)

		var memMiB int
		for _, n := range group {
			if n.GPUMemoryMiB > 0 {
				memMiB = n.GPUMemoryMiB
				break
			}
		}
		groupSpecs := mem.carryOver(product, buildResourceSpecs(group, memMiB, product))
		for j := range groupSpecs {
			groupSpecs[j].Flavor = f.Name
			groupSpecs[j].Type = model + "/" + groupSpecs[j].Resource
			if !single && strings.HasPrefix(groupSpecs[j].Name, "MIG ") {
				groupSpecs[j].Name = formatGPUProductName(product) + " " + groupSpecs[j].Name
			}
		}
		specs = append(specs, groupSpecs...)
	}
	if single {
		result.FlavorName = result.Flavors[0].Name
	}
	for p := range mem.specs {
		if _, ok := groups[p]; !ok {
			delete(mem.specs, p) // the model's nodes are gone
		}
	}
	// Some nodes' model unknown while others' is known: the unknown ones may
	// be folded into the wrong model. A cluster without any product label
	// (no GPU feature discovery) is final, keyed gpu/<resource>.
	result.Provisional = known && unknown
	result.Resources = specs
	result.TotalCPU, result.TotalMemory = computeNodeTotals(nodes)
	return result
}

// carryOver returns the model's last specs with Count 0 while its nodes
// advertise no GPU at all (driver restart), so its keys and shares stay. As
// soon as the model advertises anything, that layout replaces the memory.
func (mem *discoveryMemory) carryOver(product string, specs []database.GPUResourceSpec) []database.GPUResourceSpec {
	if len(specs) > 0 {
		mem.specs[product] = append([]database.GPUResourceSpec(nil), specs...)
		return specs
	}
	last := append([]database.GPUResourceSpec(nil), mem.specs[product]...)
	for i := range last {
		last[i].Count = 0
	}
	return last
}

// uniqueName returns name, or name-2, name-3, ... when taken: two GPU products
// that sanitize to the same name, or a flavor name already in use.
func uniqueName(name string, taken map[string]bool, what, product string) string {
	if !taken[name] {
		return name
	}
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%s-%d", name, i); !taken[n] {
			warnOnce("gpu discovery: name already taken, using a suffixed one", "what", what, "name", name, "using", n, "product", product)
			return n
		}
	}
}

func discoverGPUNodes() ([]discoveredNode, error) {
	body, err := K8sGet("/api/v1/nodes?labelSelector=nvidia.com%2Fgpu.present%3Dtrue")
	if err != nil {
		return nil, fmt.Errorf("listing GPU nodes: %w", err)
	}

	var nodeList struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Taints []nodeTaint `json:"taints"`
			} `json:"spec"`
			Status struct {
				Allocatable map[string]string `json:"allocatable"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &nodeList); err != nil {
		return nil, fmt.Errorf("parsing node list: %w", err)
	}

	var nodes []discoveredNode
	for _, item := range nodeList.Items {
		n := discoveredNode{
			Name:        item.Metadata.Name,
			GPUProduct:  item.Metadata.Labels["nvidia.com/gpu.product"],
			MIGStrategy: item.Metadata.Labels["nvidia.com/mig.strategy"],
			Labels:      item.Metadata.Labels,
			Allocatable: item.Status.Allocatable,
			Taints:      item.Spec.Taints,
		}

		if memStr := item.Metadata.Labels["nvidia.com/gpu.memory"]; memStr != "" {
			n.GPUMemoryMiB, _ = strconv.Atoi(memStr)
		}
		if countStr := item.Metadata.Labels["nvidia.com/gpu.count"]; countStr != "" {
			n.GPUCount, _ = strconv.Atoi(countStr)
		}

		n.AllocCPU = parseCPU(item.Status.Allocatable["cpu"])
		n.AllocMemoryGi = parseMemoryGi(item.Status.Allocatable["memory"])

		nodes = append(nodes, n)
	}

	return nodes, nil
}

func discoverResourceFlavors() ([]DiscoveredFlavor, error) {
	body, err := K8sGet("/apis/kueue.x-k8s.io/v1beta1/resourceflavors")
	if err != nil {
		return nil, nil
	}

	var flavorList struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				NodeLabels map[string]string `json:"nodeLabels"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &flavorList); err != nil {
		return nil, nil
	}

	var flavors []DiscoveredFlavor
	for _, item := range flavorList.Items {
		flavors = append(flavors, DiscoveredFlavor{
			Name:       item.Metadata.Name,
			NodeLabels: item.Spec.NodeLabels,
		})
	}
	return flavors, nil
}

// matchFlavorToNodes picks the flavor of a single-model cluster: the first
// flavor whose nodeLabels each match some GPU node, else the first flavor
// without nodeLabels.
func matchFlavorToNodes(flavors []DiscoveredFlavor, nodes []discoveredNode) string {
	if len(nodes) == 0 {
		return ""
	}

	var wildcard string
	for _, f := range flavors {
		if f.Name == "default-flavor" {
			continue
		}
		if len(f.NodeLabels) == 0 {
			if wildcard == "" {
				wildcard = f.Name
			}
			continue
		}
		matched := true
		for k, v := range f.NodeLabels {
			found := false
			for _, n := range nodes {
				if nodeHasLabel(n, k, v) {
					found = true
					break
				}
			}
			if !found {
				matched = false
				break
			}
		}
		if matched {
			return f.Name
		}
	}
	return wildcard
}

// matchGroupFlavor picks the flavor of one GPU model on a mixed cluster: a
// flavor whose nodeLabels match every node of the group and select no other
// GPU node, preferring one keyed on the exact nvidia.com/gpu.product. ""
// when none qualifies (flavors without nodeLabels select every model).
func matchGroupFlavor(flavors []DiscoveredFlavor, product string, all []discoveredNode) string {
	var found string
	for _, f := range flavors {
		if f.Name == "default-flavor" || len(f.NodeLabels) == 0 {
			continue
		}
		ok := true
		for _, n := range all {
			if selectsNode(f, n) != (n.GPUProduct == product) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if product != "" && f.NodeLabels["nvidia.com/gpu.product"] == product {
			return f.Name
		}
		if found == "" {
			found = f.Name
		}
	}
	return found
}

// selectsNode reports whether every nodeLabel of the flavor matches the node.
func selectsNode(f DiscoveredFlavor, n discoveredNode) bool {
	for k, v := range f.NodeLabels {
		if !nodeHasLabel(n, k, v) {
			return false
		}
	}
	return true
}

func nodeHasLabel(n discoveredNode, k, v string) bool {
	if nv, ok := n.Allocatable[k]; ok && nv == v {
		return true
	}
	nodeLabel, ok := getNodeLabel(n, k)
	return ok && nodeLabel == v
}

func getNodeLabel(n discoveredNode, key string) (string, bool) {
	switch key {
	case "nvidia.com/gpu.product":
		return n.GPUProduct, n.GPUProduct != ""
	case "nvidia.com/gpu.memory":
		if n.GPUMemoryMiB > 0 {
			return strconv.Itoa(n.GPUMemoryMiB), true
		}
		return "", false
	default:
		if v, ok := n.Labels[key]; ok {
			return v, true
		}
		return "", false
	}
}

// migResourceRegex matches the MIG resources the NVIDIA device plugin
// advertises: "nvidia.com/mig-<N>g.<M>gb" plus an optional attribute suffix.
// The plugin builds the name from the profile ("1g.10gb+me", "1g.10gb-me") and
// replaces only "+" with "." (k8s-device-plugin internal/rm/rm.go,
// strings.ReplaceAll("mig-"+p.String(), "+", ".")), so "+me" becomes ".me"
// and a negative attribute keeps its "-". Groups: 1 = "<N>g", 2 = GB,
// 3 = separator, 4 = attribute.
var migResourceRegex = regexp.MustCompile(`^nvidia\.com/mig-(\d+g)\.(\d+)gb(?:([.-])([a-z0-9]+(?:\.[a-z0-9]+)*))?$`)

// migProfileName shows a MIG resource as its NVIDIA profile: "1g.10gb",
// "1g.10gb+me", "1g.10gb-me".
func migProfileName(m []string) string {
	suffix := ""
	if m[4] != "" {
		suffix = m[4]
		if m[3] == "." {
			suffix = "+" + suffix
		} else {
			suffix = "-" + suffix
		}
	}
	return m[1] + "." + m[2] + "gb" + suffix
}

func buildResourceSpecs(nodes []discoveredNode, fullGPUMemoryMiB int, gpuProduct string) []database.GPUResourceSpec {
	type resInfo struct {
		count    int
		memoryGB int
	}

	totalFullGPU := 0
	migResources := map[string]*resInfo{}

	for _, n := range nodes {
		for key, valStr := range n.Allocatable {
			count, err := strconv.Atoi(valStr)
			if err != nil || count <= 0 {
				continue
			}

			if key == "nvidia.com/gpu" {
				totalFullGPU += count
				continue
			}

			if m := migResourceRegex.FindStringSubmatch(key); m != nil {
				memGB, _ := strconv.Atoi(m[2])
				if existing, ok := migResources[key]; ok {
					existing.count += count
				} else {
					migResources[key] = &resInfo{count: count, memoryGB: memGB}
				}
			} else if strings.HasPrefix(key, "nvidia.com/mig-") {
				warnOnce("gpu discovery: MIG resource with an unrecognised name is left out", "resource", key)
			}
		}
	}

	if totalFullGPU == 0 && len(migResources) == 0 {
		return nil
	}

	gpuName := formatGPUProductName(gpuProduct)

	var specs []database.GPUResourceSpec

	if totalFullGPU > 0 {
		specs = append(specs, database.GPUResourceSpec{
			Name:          gpuName + " Full GPU",
			Type:          "nvidia.com/gpu",
			Resource:      "nvidia.com/gpu",
			Count:         totalFullGPU,
			GPUEquivalent: 1.0,
			MemoryGB:      int(math.Round(float64(fullGPUMemoryMiB) / 1024.0)),
		})
	}

	var migKeys []string
	for k := range migResources {
		migKeys = append(migKeys, k)
	}
	sort.Slice(migKeys, func(i, j int) bool {
		mi, mj := migResources[migKeys[i]].memoryGB, migResources[migKeys[j]].memoryGB
		if mi != mj {
			return mi > mj
		}
		return migKeys[i] < migKeys[j]
	})

	fullMemGB := float64(fullGPUMemoryMiB) / 1024.0
	if fullMemGB <= 0 {
		fullMemGB = 1.0
	}

	for _, key := range migKeys {
		info := migResources[key]
		gpuEquiv := float64(info.memoryGB) / fullMemGB

		specs = append(specs, database.GPUResourceSpec{
			Name:          "MIG " + migProfileName(migResourceRegex.FindStringSubmatch(key)),
			Type:          key,
			Resource:      key,
			Count:         info.count,
			GPUEquivalent: math.Round(gpuEquiv*1000) / 1000,
			MemoryGB:      info.memoryGB,
		})
	}

	totalEquivUnits := 0.0
	for i := range specs {
		totalEquivUnits += float64(specs[i].Count) * specs[i].GPUEquivalent
	}
	if totalEquivUnits > 0 {
		for i := range specs {
			specs[i].Share = specs[i].GPUEquivalent / totalEquivUnits
		}
	}

	return specs
}

func formatGPUProductName(product string) string {
	if product == "" {
		return "GPU"
	}
	return strings.ReplaceAll(product, "-", " ")
}

func computeNodeTotals(nodes []discoveredNode) (totalCPU, totalMemGi int) {
	for _, n := range nodes {
		totalCPU += n.AllocCPU
		totalMemGi += n.AllocMemoryGi
	}
	return
}

func parseCPU(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if millis, ok := strings.CutSuffix(s, "m"); ok {
		m, _ := strconv.Atoi(millis)
		return m / 1000
	}
	v, _ := strconv.Atoi(s)
	return v
}

func parseMemoryGi(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if val, ok := strings.CutSuffix(s, "Ki"); ok {
		v, _ := strconv.ParseInt(val, 10, 64)
		return int(v / (1024 * 1024))
	}
	if val, ok := strings.CutSuffix(s, "Mi"); ok {
		v, _ := strconv.ParseInt(val, 10, 64)
		return int(v / 1024)
	}
	if val, ok := strings.CutSuffix(s, "Gi"); ok {
		v, _ := strconv.Atoi(val)
		return v
	}
	if val, ok := strings.CutSuffix(s, "Ti"); ok {
		v, _ := strconv.Atoi(val)
		return v * 1024
	}
	v, _ := strconv.ParseInt(s, 10, 64)
	return int(v / (1024 * 1024 * 1024))
}
