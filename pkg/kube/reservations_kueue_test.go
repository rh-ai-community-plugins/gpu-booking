package kube

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

func setupGPUConfig(t *testing.T) {
	t.Helper()
	database.SetGPUConfig(&database.GPUConfig{
		Resources: []database.GPUResourceSpec{
			{Name: "H200 Full GPU", Type: "nvidia.com/gpu", Count: 8, Share: 0.0625, GPUEquivalent: 1.0},
			{Name: "MIG 3g.71gb", Type: "nvidia.com/mig-3g.71gb", Count: 8, Share: 0.03125, GPUEquivalent: 0.5},
			{Name: "MIG 2g.35gb", Type: "nvidia.com/mig-2g.35gb", Count: 8, Share: 0.015625, GPUEquivalent: 0.25},
			{Name: "MIG 1g.18gb", Type: "nvidia.com/mig-1g.18gb", Count: 16, Share: 0.0078125, GPUEquivalent: 0.125},
		},
		TotalCPU:    30,
		TotalMemory: 119,
		FlavorName:  "gpu-pool",
	})
}

func TestReservation_CoveredResources_IncludesAllGPUTypes(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation, got %d", len(res))
	}

	cfg := database.GetGPUConfig()
	allGPUTypes := map[string]bool{}
	for _, spec := range cfg.Resources {
		allGPUTypes[spec.Type] = false
	}

	for gpuType := range res[0].Resources {
		if _, ok := allGPUTypes[gpuType]; ok {
			allGPUTypes[gpuType] = true
		}
	}

	for gpuType, found := range allGPUTypes {
		if !found {
			t.Errorf("coveredResources missing GPU type %s — user only reserved nvidia.com/gpu but all types must be included for Kueue preemption to work", gpuType)
		}
	}
}

func TestReservation_CoveredResources_UnreservedTypesHaveZeroCount(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}

	if res[0].Resources["nvidia.com/gpu"] != 1 {
		t.Errorf("nvidia.com/gpu = %d, want 1", res[0].Resources["nvidia.com/gpu"])
	}
	if res[0].Resources["nvidia.com/mig-3g.71gb"] != 0 {
		t.Errorf("nvidia.com/mig-3g.71gb = %d, want 0", res[0].Resources["nvidia.com/mig-3g.71gb"])
	}
	if res[0].Resources["nvidia.com/mig-2g.35gb"] != 0 {
		t.Errorf("nvidia.com/mig-2g.35gb = %d, want 0", res[0].Resources["nvidia.com/mig-2g.35gb"])
	}
	if res[0].Resources["nvidia.com/mig-1g.18gb"] != 0 {
		t.Errorf("nvidia.com/mig-1g.18gb = %d, want 0", res[0].Resources["nvidia.com/mig-1g.18gb"])
	}
}

func TestReservation_CPUHeadroom_MinimumTwoCPU(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	// 1 GPU with share 0.0625 on 30 CPU cluster = ceil(1.875) = 2
	// Minimum is 2, so should be 2
	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if res[0].CPU < 2 {
		t.Errorf("CPU = %d, want >= 2 (minimum headroom for sidecar containers like kube-rbac-proxy)", res[0].CPU)
	}
}

func TestReservation_MemoryHeadroom_MinimumEightGi(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if res[0].Memory < 8 {
		t.Errorf("Memory = %dGi, want >= 8Gi (minimum headroom for sidecar containers)", res[0].Memory)
	}
}

func TestReservation_CPUHeadroom_SmallCluster(t *testing.T) {
	setupTestDB(t)

	// Very small cluster where share * totalCPU < 1
	database.SetGPUConfig(&database.GPUConfig{
		Resources: []database.GPUResourceSpec{
			{Name: "GPU", Type: "nvidia.com/gpu", Count: 8, Share: 0.0625, GPUEquivalent: 1.0},
		},
		TotalCPU:    10,
		TotalMemory: 32,
		FlavorName:  "gpu-pool",
	})

	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}

	// share * totalCPU = 0.0625 * 10 = 0.625, ceil = 1, but minimum is 2
	if res[0].CPU < 2 {
		t.Errorf("CPU = %d on small cluster, want >= 2 (minimum headroom)", res[0].CPU)
	}
	// share * totalMemory = 0.0625 * 32 = 2, ceil = 2, but minimum is 8
	if res[0].Memory < 8 {
		t.Errorf("Memory = %dGi on small cluster, want >= 8Gi (minimum headroom)", res[0].Memory)
	}
}

func TestReservation_CohortRemaining_SubtractsReservation(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}

	cfg := database.GetGPUConfig()
	remainingGPUs := map[string]int{}
	for _, spec := range cfg.Resources {
		remainingGPUs[spec.Type] = spec.Count
	}
	for gpuRes, count := range res[0].Resources {
		remainingGPUs[gpuRes] -= count
	}

	// Cohort should have totalGPU - reservedGPU
	if remainingGPUs["nvidia.com/gpu"] != 7 {
		t.Errorf("remaining nvidia.com/gpu = %d, want 7 (8 total - 1 reserved)", remainingGPUs["nvidia.com/gpu"])
	}
	// MIG types unreserved, should remain at full count
	if remainingGPUs["nvidia.com/mig-3g.71gb"] != 8 {
		t.Errorf("remaining mig-3g.71gb = %d, want 8", remainingGPUs["nvidia.com/mig-3g.71gb"])
	}
}

func TestReservation_MultipleGPUTypes_CoveredResourcesComplete(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)

	// User reserves both full GPU and MIG slices
	insertBooking(t, "b1", "user2", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b2", "user2", "nvidia.com/mig-3g.71gb", 0, "2026-05-04", 0, 24, 0)

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation (one user), got %d", len(res))
	}

	if res[0].Resources["nvidia.com/gpu"] != 1 {
		t.Errorf("nvidia.com/gpu = %d, want 1", res[0].Resources["nvidia.com/gpu"])
	}
	if res[0].Resources["nvidia.com/mig-3g.71gb"] != 1 {
		t.Errorf("nvidia.com/mig-3g.71gb = %d, want 1", res[0].Resources["nvidia.com/mig-3g.71gb"])
	}
	// Unreserved types still included with count 0
	if _, ok := res[0].Resources["nvidia.com/mig-2g.35gb"]; !ok {
		t.Error("nvidia.com/mig-2g.35gb missing from Resources — all GPU types must be included")
	}
	if _, ok := res[0].Resources["nvidia.com/mig-1g.18gb"]; !ok {
		t.Error("nvidia.com/mig-1g.18gb missing from Resources — all GPU types must be included")
	}
}

func mustParseTime(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return parsed
}

// captureApplies serves an API where no ClusterQueue exists yet, the
// namespaces hold the given plugin HardwareProfiles, and records the
// manifests applied (PATCH, keyed by path) and the paths deleted.
func captureApplies(t *testing.T, profiles ...string) (map[string]map[string]any, *[]string) {
	t.Helper()
	var mu sync.Mutex
	applied := map[string]map[string]any{}
	var deleted []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "PATCH":
			var m map[string]any
			json.Unmarshal(body, &m)
			applied[r.URL.Path] = m
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/hardwareprofiles"):
			var items []string
			if r.URL.Query().Get("labelSelector") == labelUntil {
				for _, p := range profiles {
					items = append(items, fmt.Sprintf(`{"metadata":{"name":%q}}`, p))
				}
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
			return
		case r.Method == "GET":
			w.WriteHeader(http.StatusNotFound)
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)
	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "test-token", ts.Client()
	t.Cleanup(func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient })
	return applied, &deleted
}

// quotas returns flavor -> resource -> nominalQuota of a manifest's single
// resourceGroup, failing unless there is exactly one.
func quotas(t *testing.T, manifest map[string]any) (covered []any, flavorOrder []string, q map[string]map[string]string) {
	t.Helper()
	rgs := manifest["spec"].(map[string]any)["resourceGroups"].([]any)
	if len(rgs) != 1 {
		t.Fatalf("resourceGroups = %v, want one", rgs)
	}
	rg := rgs[0].(map[string]any)
	q = map[string]map[string]string{}
	for _, fl := range rg["flavors"].([]any) {
		f := fl.(map[string]any)
		name := f["name"].(string)
		flavorOrder = append(flavorOrder, name)
		q[name] = map[string]string{}
		for _, r := range f["resources"].([]any) {
			m := r.(map[string]any)
			q[name][m["name"].(string)] = m["nominalQuota"].(string)
		}
		if len(q[name]) != len(rg["coveredResources"].([]any)) {
			t.Errorf("flavor %s lists %v, want every covered resource %v", name, q[name], rg["coveredResources"])
		}
	}
	return rg["coveredResources"].([]any), flavorOrder, q
}

func TestReservation_MixedModels_PerFlavorQuotas(t *testing.T) {
	setupTestDB(t)
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg); lastFlavors.Store(nil) })
	ApplyDiscoveryResult(discoverFrom(mixedClusterNodes(), nil))

	// alice: 2 L40S + 1 T4; bob: 1 L4.
	insertBooking(t, "b1", "alice", "nvidia-l40s/nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b2", "alice", "nvidia-l40s/nvidia.com/gpu", 1, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b3", "alice", "tesla-t4/nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b4", "bob", "nvidia-l4/nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b5", "bob", "nvidia.com/gpu", 1, "2026-05-04", 0, 24, 0) // pre-upgrade key: no model, ignored

	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	var alice userReservation
	for _, r := range res {
		if r.Namespace == "user-alice" {
			alice = r
		}
	}
	// L40S: 2 of 6 units of 96 CPU / 384Gi; T4: 1 of 3 units of 12 CPU / 48Gi.
	if alice.FlavorCPU["nvidia-l40s"] != 32 || alice.FlavorMemory["nvidia-l40s"] != 128 ||
		alice.FlavorCPU["tesla-t4"] != 4 || alice.FlavorMemory["tesla-t4"] != 16 || alice.FlavorCPU["nvidia-l4"] != 0 {
		t.Errorf("alice per-flavor cpu=%v mem=%v", alice.FlavorCPU, alice.FlavorMemory)
	}

	origProv := NamespaceProvisioning
	NamespaceProvisioning = false
	t.Cleanup(func() { NamespaceProvisioning = origProv })
	all := map[string]bool{"nvidia-l4": true, "nvidia-l40s": true, "tesla-t4": true}

	// alice's namespace still has the profile of a single-model release.
	applied, deleted := captureApplies(t, "reserved-gpu", "reserved-nvidia-l40s-gpu")
	if err := applyUserReservation(alice, all); err != nil {
		t.Fatal(err)
	}
	if err := applyCohortRemaining(res, all); err != nil {
		t.Fatal(err)
	}

	// The queue lists only alice's booked models.
	cq := applied["/apis/kueue.x-k8s.io/v1beta1/clusterqueues/user-alice"]
	covered, order, q := quotas(t, cq)
	if fmt.Sprint(covered) != "[cpu memory nvidia.com/gpu]" || strings.Join(order, ",") != "nvidia-l40s,tesla-t4" {
		t.Errorf("covered = %v, flavors = %v", covered, order)
	}
	wantCQ := map[string]map[string]string{
		"nvidia-l40s": {"cpu": "32", "memory": "128Gi", "nvidia.com/gpu": "2"},
		"tesla-t4":    {"cpu": "4", "memory": "16Gi", "nvidia.com/gpu": "1"},
	}
	if fmt.Sprint(q) != fmt.Sprint(wantCQ) {
		t.Errorf("ClusterQueue quotas = %v\nwant %v", q, wantCQ)
	}
	// Two booked models: Kueue may look past one that fits only by borrowing.
	if got := cq["spec"].(map[string]any)["flavorFungibility"].(map[string]any)["whenCanBorrow"]; got != "TryNextFlavor" {
		t.Errorf("whenCanBorrow = %v, want TryNextFlavor with two booked models", got)
	}

	// Cohort: every flavor; bob holds 1 L4 (1/6 of 48 CPU = 8, 1/6 of 192Gi = 32Gi).
	_, _, q = quotas(t, applied["/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved"])
	wantCohort := map[string]map[string]string{
		"nvidia-l4":   {"cpu": "40", "memory": "160Gi", "nvidia.com/gpu": "5"},
		"nvidia-l40s": {"cpu": "64", "memory": "256Gi", "nvidia.com/gpu": "4"},
		"tesla-t4":    {"cpu": "8", "memory": "32Gi", "nvidia.com/gpu": "2"},
	}
	if fmt.Sprint(q) != fmt.Sprint(wantCohort) {
		t.Errorf("Cohort quotas = %v\nwant %v", q, wantCohort)
	}

	// One HardwareProfile per booked model, capped at that model's quota;
	// the old reserved-gpu goes.
	hpBase := "/apis/infrastructure.opendatahub.io/v1/namespaces/user-alice/hardwareprofiles/"
	hp, ok := applied[hpBase+"reserved-nvidia-l40s-gpu"]
	if !ok {
		t.Fatal("HardwareProfile reserved-nvidia-l40s-gpu not applied")
	}
	if _, ok := applied[hpBase+"reserved-tesla-t4-gpu"]; !ok {
		t.Error("HardwareProfile reserved-tesla-t4-gpu not applied")
	}
	if _, ok := applied[hpBase+"reserved-nvidia-l4-gpu"]; ok {
		t.Error("HardwareProfile for the unbooked L4 applied")
	}
	ids := hp["spec"].(map[string]any)["identifiers"].([]any)
	if cpu := ids[0].(map[string]any)["maxCount"]; cpu != float64(32) {
		t.Errorf("L40S profile CPU cap = %v, want 32 (L40S quota, not alice's total 36)", cpu)
	}
	if fmt.Sprint(*deleted) != "["+hpBase+"reserved-gpu]" {
		t.Errorf("deleted = %v, want only the stale reserved-gpu", *deleted)
	}

	// The T4 flavor is missing: the queue, profiles and cohort skip it.
	applied, _ = captureApplies(t, "reserved-nvidia-l40s-gpu", "reserved-tesla-t4-gpu")
	noT4 := map[string]bool{"nvidia-l4": true, "nvidia-l40s": true}
	if err := applyUserReservation(alice, noT4); err != nil {
		t.Fatal(err)
	}
	if err := applyCohortRemaining(res, noT4); err != nil {
		t.Fatal(err)
	}
	if _, order, _ = quotas(t, applied["/apis/kueue.x-k8s.io/v1beta1/clusterqueues/user-alice"]); fmt.Sprint(order) != "[nvidia-l40s]" {
		t.Errorf("queue flavors without the T4 flavor = %v", order)
	}
	if _, order, _ = quotas(t, applied["/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved"]); fmt.Sprint(order) != "[nvidia-l4 nvidia-l40s]" {
		t.Errorf("cohort flavors without the T4 flavor = %v", order)
	}
	if _, ok := applied[hpBase+"reserved-tesla-t4-gpu"]; ok {
		t.Error("T4 profile applied without its flavor")
	}

	// Only missing flavors booked: nothing is applied.
	if err := applyUserReservation(alice, map[string]bool{"nvidia-l4": true}); err == nil {
		t.Error("expected an error when no booked model has a flavor")
	}
}

// Single-model clusters keep the objects of earlier releases. The golden
// values below are what the code before per-model flavors applied.
func TestReservation_SingleModel_ObjectsUnchanged(t *testing.T) {
	setupTestDB(t)
	setupGPUConfig(t)
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b2", "alice", "nvidia.com/mig-1g.18gb", 0, "2026-05-04", 0, 24, 0)
	res, err := getActiveReservationsAt(mustParseTime(t, "2026-05-04T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}

	applied, deleted := captureApplies(t, "reserved-gpu", "reserved-mig-18gb")
	origProv := NamespaceProvisioning
	NamespaceProvisioning = false
	t.Cleanup(func() { NamespaceProvisioning = origProv })
	if err := applyUserReservation(res[0], map[string]bool{"gpu-pool": true}); err != nil {
		t.Fatal(err)
	}
	if err := applyCohortRemaining(res, map[string]bool{"gpu-pool": true}); err != nil {
		t.Fatal(err)
	}
	if len(*deleted) != 0 {
		t.Errorf("deleted %v, want nothing", *deleted)
	}

	spec := applied["/apis/kueue.x-k8s.io/v1beta1/clusterqueues/user-alice"]["spec"].(map[string]any)
	got, _ := json.Marshal(map[string]any{"rg": spec["resourceGroups"], "ff": spec["flavorFungibility"]})
	want := `{"ff":{"whenCanBorrow":"Borrow","whenCanPreempt":"TryNextFlavor"},"rg":[{"coveredResources":["cpu","memory","nvidia.com/gpu","nvidia.com/mig-3g.71gb","nvidia.com/mig-2g.35gb","nvidia.com/mig-1g.18gb"],"flavors":[{"name":"gpu-pool","resources":[{"name":"cpu","nominalQuota":"8"},{"name":"memory","nominalQuota":"32Gi"},{"name":"nvidia.com/gpu","nominalQuota":"1"},{"name":"nvidia.com/mig-3g.71gb","nominalQuota":"0"},{"name":"nvidia.com/mig-2g.35gb","nominalQuota":"0"},{"name":"nvidia.com/mig-1g.18gb","nominalQuota":"1"}]}]}]}`
	if string(got) != want {
		t.Errorf("ClusterQueue spec =\n%s\nwant\n%s", got, want)
	}

	_, order, q := quotas(t, applied["/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved"])
	wantCohort := map[string]map[string]string{"gpu-pool": {"cpu": "22", "memory": "87Gi", "nvidia.com/gpu": "7",
		"nvidia.com/mig-3g.71gb": "8", "nvidia.com/mig-2g.35gb": "8", "nvidia.com/mig-1g.18gb": "15"}}
	if fmt.Sprint(order) != "[gpu-pool]" || fmt.Sprint(q) != fmt.Sprint(wantCohort) {
		t.Errorf("Cohort quotas = %v, want %v", q, wantCohort)
	}

	hpBase := "/apis/infrastructure.opendatahub.io/v1/namespaces/user-alice/hardwareprofiles/"
	for _, name := range []string{"reserved-gpu", "reserved-mig-71gb", "reserved-mig-35gb", "reserved-mig-18gb"} {
		hp, ok := applied[hpBase+name]
		if !ok {
			t.Errorf("HardwareProfile %s not applied", name)
			continue
		}
		if name == "reserved-gpu" {
			ann := hp["metadata"].(map[string]any)["annotations"].(map[string]any)
			if ann["opendatahub.io/display-name"] != "Reserved GPU" || ann["opendatahub.io/description"] != "Your reserved quota of 1 nvidia.com/gpu" {
				t.Errorf("reserved-gpu annotations = %v", ann)
			}
		}
	}
}

// A model at zero GPUs (driver restart) keeps its key, so its reservations
// are still applied, not drained.
func TestSyncReservations_ZeroModelNotDrained(t *testing.T) {
	syncTestSetup(t)
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg); lastFlavors.Store(nil) })
	node := func(name, product, n string) discoveredNode {
		return discoveredNode{Name: name, GPUProduct: product, Labels: map[string]string{"nvidia.com/gpu.present": "true"},
			Allocatable: map[string]string{"nvidia.com/gpu": n}, AllocCPU: 8, AllocMemoryGi: 32}
	}
	mem := &discoveryMemory{}
	discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", "4"), node("b", "Tesla-T4", "1")}, nil, mem)
	ApplyDiscoveryResult(discoverWith([]discoveredNode{node("a", "NVIDIA-L40S", "4"), node("b", "", "0")}, nil, mem))

	today := time.Now().UTC().Format("2006-01-02")
	insertBooking(t, "b1", "alice", "tesla-t4/nvidia.com/gpu", 0, today, 0, 24, 0)
	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["user-alice"] = map[string]string{labelUntil: future, labelNamespace: "user-alice"}

	if !SyncReservations() {
		t.Fatal("sync failed")
	}
	if f.stop["user-alice"] == "HoldAndDrain" || f.cqs["user-alice"][labelDraining] == "true" {
		t.Errorf("user-alice drained while the T4 is at zero: stop=%q labels=%v", f.stop["user-alice"], f.cqs["user-alice"])
	}
	if f.cqs["user-alice"][labelUntil] == "" {
		t.Errorf("user-alice queue not applied: %v", f.cqs["user-alice"])
	}
}

// With discovery on, nothing is synced (or drained) before a discovery.
func TestSyncReservations_WaitsForFirstDiscovery(t *testing.T) {
	syncTestSetup(t)
	origEnabled, origApplied := DiscoveryEnabled, discoveryApplied.Load()
	DiscoveryEnabled = true
	discoveryApplied.Store(false)
	t.Cleanup(func() { DiscoveryEnabled = origEnabled; discoveryApplied.Store(origApplied) })

	f := newFakeKueue(t)
	f.cqs["user-alice"] = map[string]string{labelUntil: "1", labelNamespace: "user-alice"}
	if SyncReservations() {
		t.Error("sync ran before the first discovery")
	}
	if calls := f.takeCalls(); calls != "" {
		t.Errorf("API calls before the first discovery:\n%s", calls)
	}
}

// Bookings whose key matches no GPU resource now hold their namespace's
// queue as it is: no drain, no reapply, no cohort subtraction. The queue
// ends through the cleaner once its until label passes.
func TestSyncReservations_HoldsUnknownKeys(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBooking(t, "b1", "alice", "nvidia-l40s/nvidia.com/gpu", 0, today, 0, 24, 0) // model missing now
	insertBooking(t, "b2", "bob", "nvidia-l40s/nvidia.com/gpu", 1, today, 0, 24, 0)   // no queue yet
	spec, _ := database.GPUSpecByType("nvidia.com/gpu")

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["user-alice"] = map[string]string{labelUntil: future, labelNamespace: "user-alice"}
	f.lqs["user-alice"] = "user-alice"
	f.running["user-alice"] = 1

	if !SyncReservations() {
		t.Fatal("sync failed")
	}
	calls := f.takeCalls()
	if f.stop["user-alice"] == "HoldAndDrain" || f.cqs["user-alice"][labelDraining] == "true" {
		t.Errorf("held queue drained: %v", f.cqs["user-alice"])
	}
	for _, c := range strings.Split(calls, "\n") {
		if (strings.HasPrefix(c, "PATCH") || strings.HasPrefix(c, "DELETE")) && (strings.Contains(c, "user-alice") || strings.Contains(c, "user-bob")) {
			t.Errorf("held namespace touched: %s", c)
		}
	}
	if f.cohortGPU != strconv.Itoa(spec.Count) {
		t.Errorf("cohort GPU quota = %s, want %d (held bookings not subtracted)", f.cohortGPU, spec.Count)
	}

	// The queue's until passes: the cleaner retires it.
	f.cqs["user-alice"][labelUntil] = strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)
	if err := cleanExpiredReservations(); err != nil {
		t.Fatal(err)
	}
	if f.stop["user-alice"] != "HoldAndDrain" {
		t.Errorf("expired held queue not drained by the cleaner: stop=%q", f.stop["user-alice"])
	}
}

// After a restart with one GPU node not yet labeled, the result is
// provisional: the sync runs (gate open) but keys are not migrated, so the
// bare booking is held rather than drained.
func TestSyncReservations_RestartWithUnlabeledNode(t *testing.T) {
	syncTestSetup(t)
	origCfg := database.GetGPUConfig()
	origEnabled, origApplied := DiscoveryEnabled, discoveryApplied.Load()
	DiscoveryEnabled = true
	discoveryApplied.Store(false)
	t.Cleanup(func() {
		database.SetGPUConfig(origCfg)
		lastFlavors.Store(nil)
		DiscoveryEnabled = origEnabled
		discoveryApplied.Store(origApplied)
	})
	today := time.Now().UTC().Format("2006-01-02")
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, today, 0, 24, 0) // earlier release's key

	node := func(name, product, n string) discoveredNode {
		return discoveredNode{Name: name, GPUProduct: product, Labels: map[string]string{"nvidia.com/gpu.present": "true"},
			Allocatable: map[string]string{"nvidia.com/gpu": n}, AllocCPU: 8, AllocMemoryGi: 32}
	}
	result := discoverFrom([]discoveredNode{node("a", "NVIDIA-L40S", "4"), node("new", "", "0")}, nil)
	if !result.Provisional {
		t.Fatal("expected a provisional result")
	}
	ApplyDiscoveryResult(result)

	var n int
	database.DB().QueryRow("SELECT COUNT(*) FROM bookings WHERE resource = 'nvidia.com/gpu'").Scan(&n)
	if n != 1 {
		t.Error("booking key migrated from a provisional discovery")
	}

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["user-alice"] = map[string]string{labelUntil: future, labelNamespace: "user-alice"}
	if !SyncReservations() {
		t.Fatal("sync gated after a discovery was applied")
	}
	if f.stop["user-alice"] == "HoldAndDrain" {
		t.Error("user-alice drained during the provisional discovery")
	}
}

// A cluster without product labels is keyed gpu/<resource> and syncs.
func TestSyncReservations_UnlabeledCluster(t *testing.T) {
	syncTestSetup(t)
	origCfg := database.GetGPUConfig()
	origEnabled, origApplied := DiscoveryEnabled, discoveryApplied.Load()
	DiscoveryEnabled = true
	discoveryApplied.Store(false)
	t.Cleanup(func() {
		database.SetGPUConfig(origCfg)
		lastFlavors.Store(nil)
		DiscoveryEnabled = origEnabled
		discoveryApplied.Store(origApplied)
	})
	today := time.Now().UTC().Format("2006-01-02")
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, today, 0, 24, 0)

	result := discoverFrom([]discoveredNode{{Name: "a", Labels: map[string]string{"nvidia.com/gpu.present": "true"},
		Allocatable: map[string]string{"nvidia.com/gpu": "4"}, AllocCPU: 8, AllocMemoryGi: 32}}, nil)
	if result.Provisional {
		t.Fatal("unlabeled cluster result should be final")
	}
	ApplyDiscoveryResult(result) // migrates nvidia.com/gpu -> gpu/nvidia.com/gpu

	f := newFakeKueue(t)
	if !SyncReservations() {
		t.Fatal("sync failed")
	}
	if _, ok := f.cqs["user-alice"]; !ok {
		t.Errorf("user-alice queue not applied:\n%s", f.takeCalls())
	}
}
