package kube

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

const (
	l40sType = "nvidia-l40s/nvidia.com/gpu"
	t4Type   = "tesla-t4/nvidia.com/gpu"
)

// useDiscovery applies a discovery of the nodes as the current config and
// restores the previous state afterwards.
func useDiscovery(t *testing.T, nodes []discoveredNode) {
	t.Helper()
	origCfg := database.GetGPUConfig()
	origSync := ReservationSyncEnabled
	ReservationSyncEnabled = false // no reservation sync triggered against the fake
	origDiscovery := DiscoveryEnabled
	DiscoveryEnabled = true
	t.Cleanup(func() { DiscoveryEnabled = origDiscovery })
	reset := func() {
		lastFlavors.Store(nil)
		lastNodeFlavors.Store(nil)
		externalUsage.Store(nil)
		external.last, external.published = nil, nil
	}
	reset()
	t.Cleanup(func() {
		database.SetGPUConfig(origCfg)
		reset()
		ReservationSyncEnabled = origSync
	})
	ApplyDiscoveryResult(discoverFrom(nodes, nil))
}

// pod renders a pod of the list API. gpus is the main container's request;
// extra is raw JSON merged into spec (e.g. initContainers).
func pod(ns, node, phase string, gpus int, extra string) string {
	res := "{}"
	if gpus > 0 {
		res = fmt.Sprintf(`{"requests":{"nvidia.com/gpu":"%d"},"limits":{"nvidia.com/gpu":"%d"}}`, gpus, gpus)
	}
	return fmt.Sprintf(`{"metadata":{"namespace":%q},"spec":{"nodeName":%q,"containers":[{"resources":%s}]%s},"status":{"phase":%q}}`,
		ns, node, res, extra, phase)
}

// fakePods serves a paginated pod list (one page per entry, linked by
// continue tokens, filtered on the spec.nodeName of the field selector),
// LocalQueues and namespaces, and records the pod list queries. fail makes
// the pod list return 500.
type fakePods struct {
	mu      sync.Mutex
	pages   [][]string
	lqs     string
	fail    bool
	queries []string
}

func newFakePods(t *testing.T) *fakePods {
	t.Helper()
	f := &fakePods{lqs: `{"items":[]}`}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/pods":
			f.queries = append(f.queries, r.URL.RawQuery)
			if f.fail {
				w.WriteHeader(http.StatusInternalServerError)
				w.Write([]byte(`{}`))
				return
			}
			node := strings.TrimPrefix(strings.Split(r.URL.Query().Get("fieldSelector"), ",")[0], "spec.nodeName=")
			page := 0
			fmt.Sscanf(r.URL.Query().Get("continue"), "p%d", &page)
			var items []string
			if page < len(f.pages) {
				for _, it := range f.pages[page] {
					if strings.Contains(it, fmt.Sprintf(`"nodeName":%q`, node)) {
						items = append(items, it)
					}
				}
			}
			next := ""
			if page+1 < len(f.pages) {
				next = fmt.Sprintf("p%d", page+1)
			}
			fmt.Fprintf(w, `{"metadata":{"continue":%q},"items":[%s]}`, next, strings.Join(items, ","))
		case r.URL.Path == "/apis/kueue.x-k8s.io/v1beta1/localqueues":
			w.Write([]byte(f.lqs))
		case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/"):
			ns := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/")
			fmt.Fprintf(w, `{"metadata":{"name":%q,"annotations":{"openshift.io/requester":"%s-owner"}}}`, ns, ns)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(ts.Close)
	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "sa-token", ts.Client()
	t.Cleanup(func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient })
	return f
}

func TestPodRequest(t *testing.T) {
	cases := []struct {
		name, extra string
		gpus, want  int
	}{
		{"containers", "", 2, 2},
		{"init container larger", `,"initContainers":[{"resources":{"limits":{"nvidia.com/gpu":"3"}}}]`, 1, 3},
		{"init container smaller", `,"initContainers":[{"resources":{"requests":{"nvidia.com/gpu":"1"}}}]`, 2, 2},
		{"sidecar adds", `,"initContainers":[{"restartPolicy":"Always","resources":{"requests":{"nvidia.com/gpu":"1"}}}]`, 2, 3},
		{"init after sidecar", `,"initContainers":[{"restartPolicy":"Always","resources":{"requests":{"nvidia.com/gpu":"1"}}},{"resources":{"requests":{"nvidia.com/gpu":"4"}}}]`, 1, 5},
		{"no gpu", "", 0, 0},
	}
	for _, c := range cases {
		var p struct{ Items []k8sPod }
		if err := json.Unmarshal([]byte(`{"Items":[`+pod("ns", "n", "Running", c.gpus, c.extra)+`]}`), &p); err != nil {
			t.Fatal(err)
		}
		if got := podRequest(p.Items[0], "nvidia.com/gpu"); got != c.want {
			t.Errorf("%s: podRequest = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPodGPURequests(t *testing.T) {
	useDiscovery(t, mixedClusterNodes())
	f := newFakePods(t)
	f.pages = [][]string{
		{
			pod("serving", "l40s-3", "Running", 2, ""),
			pod("serving", "l40s-1", "Pending", 1, ""), // scheduled, starting
		},
		{
			pod("done", "l40s-2", "Succeeded", 1, ""),
			pod("cpu", "cpu-node-1", "Running", 1, ""), // not a GPU node
			pod("unscheduled", "", "Pending", 1, ""),   // no node yet
			pod("other", "t4-1", "Running", 0, `,"initContainers":[{"resources":{"requests":{"nvidia.com/gpu":"1"}}}]`),
		},
	}

	got, err := podGPURequests(*lastNodeFlavors.Load())
	if err != nil {
		t.Fatal(err)
	}
	want := map[nsType]int{{"serving", l40sType}: 3, {"other", t4Type}: 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	// Two pages per GPU node, none for other nodes.
	if len(f.queries) != 2*len(mixedClusterNodes()) {
		t.Errorf("pod list queries = %d, want 2 per GPU node", len(f.queries))
	}
	var l40s3 []string
	for _, q := range f.queries {
		if strings.Contains(q, "spec.nodeName%3Dl40s-3%2Cstatus.phase%21%3DSucceeded%2Cstatus.phase%21%3DFailed") {
			l40s3 = append(l40s3, q)
		}
		if strings.Contains(q, "cpu-node-1") {
			t.Errorf("pods listed on a non-GPU node: %s", q)
		}
	}
	if len(l40s3) != 2 || !strings.Contains(l40s3[1], "continue=p1") {
		t.Errorf("l40s-3 pod list queries = %v", l40s3)
	}
}

func TestPodGPURequests_MIG(t *testing.T) {
	useDiscovery(t, []discoveredNode{{
		Name: "a100-1", GPUProduct: "NVIDIA-A100-SXM4-80GB", GPUMemoryMiB: 81920,
		Allocatable: map[string]string{"nvidia.com/mig-1g.10gb": "7"},
	}})
	f := newFakePods(t)
	f.pages = [][]string{{
		`{"metadata":{"namespace":"lab"},"spec":{"nodeName":"a100-1","containers":[{"resources":{"limits":{"nvidia.com/mig-1g.10gb":"2"}}}]},"status":{"phase":"Running"}}`,
	}}

	got, err := podGPURequests(*lastNodeFlavors.Load())
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := database.GPUSpecFor(database.GetGPUConfig().Resources[0].Flavor, "nvidia.com/mig-1g.10gb")
	if !ok {
		t.Fatal("no MIG spec discovered")
	}
	if got[nsType{"lab", spec.Type}] != 2 || len(got) != 1 {
		t.Errorf("requests = %v, want 2 of %s", got, spec.Type)
	}
}

func TestKueueSync_ExternalRows(t *testing.T) {
	setupTestDB(t)
	useDiscovery(t, mixedClusterNodes())
	origDays := KueueBookingDays
	KueueBookingDays = 1
	t.Cleanup(func() { KueueBookingDays = origDays })
	today := time.Now().UTC().Format("2006-01-02")

	f := newFakePods(t)
	// team-a runs a Kueue workload of 1 L40S: its pod carries no marker,
	// the LocalQueue usage accounts for it.
	f.lqs = `{"items":[{"metadata":{"name":"default","namespace":"team-a"},"status":{"admittedWorkloads":1,
		"flavorsReservation":[{"name":"nvidia-l40s","resources":[{"name":"nvidia.com/gpu","total":"1"}]}]}}]}`
	f.pages = [][]string{{
		pod("team-a", "l40s-3", "Running", 1, ""),
		pod("serving", "l40s-3", "Running", 2, ""),
		pod("other", "t4-1", "Running", 1, ""),
	}}
	if err := kueueSync(); err != nil {
		t.Fatal(err)
	}

	if got := countBookings(t, l40sType, today, database.SourceConsumed); got != 1 {
		t.Errorf("consumed L40S = %d, want 1 (team-a)", got)
	}
	if got := countBookings(t, l40sType, today, database.SourceExternal); got != 2 {
		t.Errorf("external L40S = %d, want 2 (serving)", got)
	}
	if got := countBookings(t, t4Type, today, database.SourceExternal); got != 1 {
		t.Errorf("external T4 = %d, want 1", got)
	}
	var user, desc string
	database.DB().QueryRow("SELECT user, description FROM bookings WHERE source = ? AND resource = ? LIMIT 1", database.SourceExternal, l40sType).Scan(&user, &desc)
	if user != "serving-owner" || desc != "serving" {
		t.Errorf("external row user = %q, description = %q; want the namespace owner and the namespace", user, desc)
	}
	if got := *externalUsage.Load(); fmt.Sprint(got) != fmt.Sprint(map[string]int{l40sType: 2, t4Type: 1}) {
		t.Errorf("externalUsage = %v", got)
	}

	// The pods are gone: their rows go.
	f.mu.Lock()
	f.pages = [][]string{{pod("team-a", "l40s-3", "Running", 1, "")}}
	f.mu.Unlock()
	if err := kueueSync(); err != nil {
		t.Fatal(err)
	}
	if got := countBookings(t, l40sType, today, database.SourceExternal) + countBookings(t, t4Type, today, database.SourceExternal); got != 0 {
		t.Errorf("external rows after the pods stopped = %d, want 0", got)
	}
	if got := *externalUsage.Load(); len(got) != 0 {
		t.Errorf("externalUsage = %v, want empty", got)
	}
}

func TestSyncBookings_ExternalPlacement(t *testing.T) {
	setupTestDB(t)
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg) })
	const typ = "m/nvidia.com/gpu"
	database.SetGPUConfig(&database.GPUConfig{Resources: []database.GPUResourceSpec{{Name: "M", Type: typ, Resource: "nvidia.com/gpu", Flavor: "m", Count: 4}}})
	var buf bytes.Buffer
	origLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLog) })

	dates := []string{"2099-06-01", "2099-06-02"}
	for _, d := range dates {
		insertBooking(t, "r-"+d, "alice", typ, 0, d, 0, 24, 0)
	}
	bob := resourceUsage{Namespace: "team-b", User: "bob", Resource: typ, Count: 3}
	ext := func(n int) resourceUsage {
		return resourceUsage{Namespace: "serving", User: "carol", Resource: typ, Count: n, Source: database.SourceExternal}
	}
	check := func(step string, consumed, external []int) {
		t.Helper()
		for _, d := range dates {
			if got := getBookingSlots(t, typ, d, database.SourceReserved); fmt.Sprint(got) != "[0]" {
				t.Errorf("%s %s: reserved = %v, want [0]", step, d, got)
			}
			if got := getBookingSlots(t, typ, d, database.SourceConsumed); fmt.Sprint(got) != fmt.Sprint(consumed) {
				t.Errorf("%s %s: consumed = %v, want %v", step, d, got, consumed)
			}
			if got := getBookingSlots(t, typ, d, database.SourceExternal); fmt.Sprint(got) != fmt.Sprint(external) {
				t.Errorf("%s %s: external = %v, want %v", step, d, got, external)
			}
		}
	}

	// Kueue usage only: bob's rows on the units around alice's reservation.
	if err := syncBookings([]resourceUsage{bob}, dates); err != nil {
		t.Fatal(err)
	}
	check("consumed only", []int{1, 2, 3}, nil)

	// A pod outside Kueue takes 1 GPU: no free unit, so it takes one of
	// bob's; bob's rows are re-placed on what is left.
	if err := syncBookings([]resourceUsage{bob, ext(1)}, dates); err != nil {
		t.Fatal(err)
	}
	check("external 1", []int{2, 3}, []int{1})

	// 4 GPUs outside Kueue on 3 units free of reservations: over-commit,
	// 3 rows written and a warning.
	if err := syncBookings([]resourceUsage{bob, ext(4)}, dates); err != nil {
		t.Fatal(err)
	}
	check("over-commit", nil, []int{1, 2, 3})
	if !strings.Contains(buf.String(), "over-commit") {
		t.Errorf("no over-commit warning logged: %s", buf.String())
	}

	// The pod stopped: its rows go, bob's come back.
	if err := syncBookings([]resourceUsage{bob}, dates); err != nil {
		t.Fatal(err)
	}
	check("pod gone", []int{1, 2, 3}, nil)
}

func TestSyncBookings_ExternalPrefersFreeUnits(t *testing.T) {
	setupTestDB(t)
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg) })
	const typ = "m/nvidia.com/gpu"
	database.SetGPUConfig(&database.GPUConfig{Resources: []database.GPUResourceSpec{{Name: "M", Type: typ, Resource: "nvidia.com/gpu", Flavor: "m", Count: 4}}})
	dates := []string{"2099-06-01"}
	bob := resourceUsage{Namespace: "team-b", User: "bob", Resource: typ, Count: 2}

	syncBookings([]resourceUsage{bob}, dates)
	syncBookings([]resourceUsage{bob, {Namespace: "serving", User: "carol", Resource: typ, Count: 1, Source: database.SourceExternal}}, dates)

	if got := getBookingSlots(t, typ, dates[0], database.SourceConsumed); fmt.Sprint(got) != "[0 1]" {
		t.Errorf("consumed = %v, want [0 1] (not moved)", got)
	}
	if got := getBookingSlots(t, typ, dates[0], database.SourceExternal); fmt.Sprint(got) != "[2]" {
		t.Errorf("external = %v, want [2] (a free unit)", got)
	}
}

func TestSyncBookingID(t *testing.T) {
	cases := []struct{ source, ns, resource, want string }{
		{database.SourceConsumed, "ns", "nvidia.com/gpu", "kueue_ns_nvidia.com~gpu_s0_2026-06-01"},
		{database.SourceConsumed, "ns", "nvidia-l40s/nvidia.com/gpu", "kueue_ns_nvidia-l40s~nvidia.com~gpu_s0_2026-06-01"},
		{database.SourceExternal, "ns", "a100/nvidia.com/mig-1g.10gb", "external_ns_a100~nvidia.com~mig-1g.10gb_s0_2026-06-01"},
	}
	for _, c := range cases {
		if got := syncBookingID(c.source, c.ns, c.resource, 0, "2026-06-01"); got != c.want {
			t.Errorf("syncBookingID(%s, %s) = %s, want %s", c.source, c.resource, got, c.want)
		}
	}
	// Rows that collided before: two MIG sizes of one profile, and a
	// namespace/model split at another dash.
	pairs := [][2][2]string{
		{{"ns", "a100/nvidia.com/mig-1g.10gb"}, {"ns", "a100/nvidia.com/mig-1g.20gb"}},
		{{"a-b", "c/nvidia.com/gpu"}, {"a", "b-c/nvidia.com/gpu"}},
	}
	for _, p := range pairs {
		x := syncBookingID(database.SourceConsumed, p[0][0], p[0][1], 0, "2026-06-01")
		y := syncBookingID(database.SourceConsumed, p[1][0], p[1][1], 0, "2026-06-01")
		if x == y {
			t.Errorf("IDs collide: %v and %v -> %s", p[0], p[1], x)
		}
	}
}

func TestKueueSync_ExternalDebounced(t *testing.T) {
	setupTestDB(t)
	useDiscovery(t, mixedClusterNodes())
	origDays := KueueBookingDays
	KueueBookingDays = 0
	t.Cleanup(func() { KueueBookingDays = origDays })
	today := time.Now().UTC().Format("2006-01-02")
	f := newFakePods(t)
	serving := pod("serving", "l40s-3", "Running", 2, "")
	flash := pod("flash", "l40s-1", "Running", 1, "") // e.g. a Kueue pod whose LocalQueue status lags
	sync := func(pods ...string) {
		t.Helper()
		f.mu.Lock()
		f.pages = [][]string{pods}
		f.mu.Unlock()
		if err := kueueSync(); err != nil {
			t.Fatal(err)
		}
	}
	external := func() int { return countBookings(t, l40sType, today, database.SourceExternal) }

	sync(serving) // first count: shown as is
	if external() != 2 {
		t.Fatalf("external after the first count = %d, want 2", external())
	}
	sync(serving, flash) // seen once: not shown
	if external() != 2 || (*externalUsage.Load())[l40sType] != 2 {
		t.Errorf("one-count phantom shown: rows = %d, usage = %v", external(), *externalUsage.Load())
	}
	sync(serving, flash) // seen twice: shown
	if external() != 3 {
		t.Errorf("external after two counts = %d, want 3", external())
	}
	sync(serving) // gone: removed at once
	if external() != 2 {
		t.Errorf("external after the pod stopped = %d, want 2", external())
	}
}

func TestKueueSync_PodListFailureKeepsExternal(t *testing.T) {
	setupTestDB(t)
	useDiscovery(t, mixedClusterNodes())
	origDays := KueueBookingDays
	KueueBookingDays = 0
	t.Cleanup(func() { KueueBookingDays = origDays })
	today := time.Now().UTC().Format("2006-01-02")
	f := newFakePods(t)

	// Before any count (restart): the existing external row stays, and
	// consumed rows go around it.
	database.DB().Exec("INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		syncBookingID(database.SourceExternal, "serving", l40sType, 0, today), "serving-owner", "", l40sType, 0, today, "full", "now", database.SourceExternal, "serving", 0, 24, 0, database.BookingTypeUser)
	f.lqs = `{"items":[{"metadata":{"name":"default","namespace":"team-a"},"status":{"admittedWorkloads":1,
		"flavorsReservation":[{"name":"nvidia-l40s","resources":[{"name":"nvidia.com/gpu","total":"1"}]}]}}]}`
	f.fail = true
	if err := kueueSync(); err != nil {
		t.Fatal(err)
	}
	if got := getBookingSlots(t, l40sType, today, database.SourceExternal); fmt.Sprint(got) != "[0]" {
		t.Errorf("external rows before any count = %v, want [0] kept", got)
	}
	if got := getBookingSlots(t, l40sType, today, database.SourceConsumed); fmt.Sprint(got) != "[1]" {
		t.Errorf("consumed rows = %v, want [1] (around the kept external row)", got)
	}
	if externalUsage.Load() != nil {
		t.Errorf("externalUsage = %v, want unknown", *externalUsage.Load())
	}

	// A count, then a failure: the count stays.
	f.mu.Lock()
	f.fail = false
	f.pages = [][]string{{pod("team-a", "l40s-3", "Running", 1, ""), pod("serving", "l40s-3", "Running", 2, "")}}
	f.mu.Unlock()
	if err := kueueSync(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.fail = true
	f.mu.Unlock()
	if err := kueueSync(); err != nil {
		t.Fatal(err)
	}
	if got := countBookings(t, l40sType, today, database.SourceExternal); got != 2 {
		t.Errorf("external rows after a failed list = %d, want 2", got)
	}
	if got := (*externalUsage.Load())[l40sType]; got != 2 {
		t.Errorf("externalUsage after a failed list = %d, want 2", got)
	}
}

func TestSyncBookings_ExternalSameUnitAcrossDates(t *testing.T) {
	setupTestDB(t)
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg) })
	const typ = "m/nvidia.com/gpu"
	database.SetGPUConfig(&database.GPUConfig{Resources: []database.GPUResourceSpec{{Name: "M", Type: typ, Resource: "nvidia.com/gpu", Flavor: "m", Count: 4}}})
	dates := []string{"2099-06-01", "2099-06-02"}
	// Unit 0 reserved on the first date only, unit 1 on the second only.
	insertBooking(t, "r1", "alice", typ, 0, dates[0], 0, 24, 0)
	insertBooking(t, "r2", "alice", typ, 1, dates[1], 0, 24, 0)
	ext := resourceUsage{Namespace: "serving", User: "carol", Resource: typ, Count: 3, Source: database.SourceExternal}

	if err := syncBookings([]resourceUsage{ext}, dates); err != nil {
		t.Fatal(err)
	}
	// Units 2 and 3 are free on both dates; the third unit is placed per date.
	if got := getBookingSlots(t, typ, dates[0], database.SourceExternal); fmt.Sprint(got) != "[1 2 3]" {
		t.Errorf("%s external = %v, want [1 2 3]", dates[0], got)
	}
	if got := getBookingSlots(t, typ, dates[1], database.SourceExternal); fmt.Sprint(got) != "[0 2 3]" {
		t.Errorf("%s external = %v, want [0 2 3]", dates[1], got)
	}
}

func TestSyncReservations_CohortWaitsForFirstKueueSync(t *testing.T) {
	syncTestSetup(t)
	origKueue, origDisc, origApplied, origAttempted := KueueSyncEnabled, DiscoveryEnabled, discoveryApplied.Load(), externalAttempted.Load()
	KueueSyncEnabled, DiscoveryEnabled = true, true
	discoveryApplied.Store(true)
	externalAttempted.Store(false)
	t.Cleanup(func() {
		KueueSyncEnabled, DiscoveryEnabled = origKueue, origDisc
		discoveryApplied.Store(origApplied)
		externalAttempted.Store(origAttempted)
	})
	f := newFakeKueue(t)

	if !SyncReservations() {
		t.Fatal("sync failed")
	}
	if strings.Contains(f.takeCalls(), "cohorts/unreserved") {
		t.Error("Cohort applied before the first kueue sync")
	}
	externalAttempted.Store(true)
	if !SyncReservations() {
		t.Fatal("sync failed")
	}
	if !strings.Contains(f.takeCalls(), "cohorts/unreserved") {
		t.Error("Cohort not applied after the first kueue sync")
	}
}

func TestCohortRemaining_SubtractsExternal(t *testing.T) {
	setupTestDB(t)
	useDiscovery(t, mixedClusterNodes())
	all := map[string]bool{"nvidia-l4": true, "nvidia-l40s": true, "tesla-t4": true}

	externalUsage.Store(&map[string]int{l40sType: 2, t4Type: 5})
	applied, _ := captureApplies(t)
	if err := applyCohortRemaining(nil, all); err != nil {
		t.Fatal(err)
	}
	_, _, q := quotas(t, applied["/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved"])
	// L40S 6 - 2; T4 3 - 5 clamped to 0; L4 untouched; CPU/memory unchanged.
	want := map[string]map[string]string{
		"nvidia-l4":   {"cpu": "48", "memory": "192Gi", "nvidia.com/gpu": "6"},
		"nvidia-l40s": {"cpu": "96", "memory": "384Gi", "nvidia.com/gpu": "4"},
		"tesla-t4":    {"cpu": "12", "memory": "48Gi", "nvidia.com/gpu": "0"},
	}
	if fmt.Sprint(q) != fmt.Sprint(want) {
		t.Errorf("Cohort quotas = %v\nwant %v", q, want)
	}
}
