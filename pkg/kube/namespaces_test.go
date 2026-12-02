package kube

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

type recordedRequest struct {
	Method, Path, ContentType, Token, Query string
	Body                                    map[string]any
}

// fakeAPIServer serves canned responses keyed by "METHOD path" and records
// every request. Unknown requests get 404.
func fakeAPIServer(t *testing.T, responses map[string]struct {
	status int
	body   string
}) (*[]recordedRequest, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recordedRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		mu.Lock()
		reqs = append(reqs, recordedRequest{r.Method, r.URL.Path, r.Header.Get("Content-Type"), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), r.URL.RawQuery, body})
		mu.Unlock()
		resp, ok := responses[r.Method+" "+r.URL.Path]
		if !ok {
			resp.status, resp.body = http.StatusNotFound, `{}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.status)
		w.Write([]byte(resp.body))
	}))
	t.Cleanup(ts.Close)
	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "sa-token", ts.Client()
	t.Cleanup(func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient })
	return &reqs, &mu
}

func TestUserNamespace(t *testing.T) {
	orig := UserNamespaceTemplate
	defer func() { UserNamespaceTemplate = orig }()

	cases := []struct{ template, user, want string }{
		{"user-{username}", "Alice.Smith@example.com", "user-alice-smith"},
		{"{username}", "bob", "bob"},
		{"{username}-gpu", "carol", "carol-gpu"},
		{"user-{username}", strings.Repeat("x", 80), "user-" + strings.Repeat("x", 58)},
	}
	for _, c := range cases {
		UserNamespaceTemplate = c.template
		if got := UserNamespace(c.user); got != c.want {
			t.Errorf("UserNamespace(%q) with %q = %q, want %q", c.user, c.template, got, c.want)
		}
		if got := ReservationCQName(c.user, false); got != c.want {
			t.Errorf("ReservationCQName(%q, user) = %q, want %q", c.user, got, c.want)
		}
	}
	if got := ReservationCQName("demo-maas", true); got != "demo-maas" {
		t.Errorf("ReservationCQName(system) = %q, want demo-maas", got)
	}
}

func TestProvisionNamespace_AddsOnlyMissing(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /api/v1/namespaces/team-a":                                   {200, `{"metadata":{"name":"team-a","labels":{"opendatahub.io/dashboard":"true","other":"x"}}}`},
		"PATCH /api/v1/namespaces/team-a":                                 {200, `{}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/namespaces/team-a/localqueues": {409, `{}`},
	})
	if err := provisionNamespace("team-a"); err != nil {
		t.Fatalf("provisionNamespace: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	var patched, lqPosted bool
	for _, r := range *reqs {
		switch r.Method + " " + r.Path {
		case "PATCH /api/v1/namespaces/team-a":
			patched = true
			if r.ContentType != "application/merge-patch+json" {
				t.Errorf("patch content type = %q", r.ContentType)
			}
			labels := r.Body["metadata"].(map[string]any)["labels"].(map[string]any)
			if len(labels) != 1 || labels["kueue.openshift.io/managed"] != "true" {
				t.Errorf("patched labels = %v, want only kueue.openshift.io/managed", labels)
			}
		case "POST /apis/kueue.x-k8s.io/v1beta1/namespaces/team-a/localqueues":
			lqPosted = true
			if cq := r.Body["spec"].(map[string]any)["clusterQueue"]; cq != "unreserved" {
				t.Errorf("default LocalQueue clusterQueue = %v, want unreserved", cq)
			}
		}
	}
	if !patched || !lqPosted {
		t.Errorf("patched=%v lqPosted=%v, want both", patched, lqPosted)
	}
}

func TestProvisionNamespace_AlreadyProvisioned(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /api/v1/namespaces/team-a":                                   {200, `{"metadata":{"name":"team-a","labels":{"opendatahub.io/dashboard":"true","kueue.openshift.io/managed":"false"}}}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/namespaces/team-a/localqueues": {409, `{}`},
	})
	if err := provisionNamespace("team-a"); err != nil {
		t.Fatalf("provisionNamespace: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range *reqs {
		if r.Method == "PATCH" {
			t.Errorf("unexpected PATCH %s: existing label values must not be overwritten", r.Path)
		}
	}
}

func TestCreateUserProject(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"POST /apis/project.openshift.io/v1/projectrequests": {201, `{}`},
	})
	if err := CreateUserProject("user-alice", "alice-token"); err != nil {
		t.Fatalf("CreateUserProject: %v", err)
	}
	mu.Lock()
	r := (*reqs)[0]
	mu.Unlock()
	if r.Token != "alice-token" {
		t.Errorf("project request sent with token %q, want the user's token", r.Token)
	}
	if name := r.Body["metadata"].(map[string]any)["name"]; name != "user-alice" {
		t.Errorf("project request name = %v, want user-alice", name)
	}
}

func TestCreateUserProject_Forbidden(t *testing.T) {
	fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"POST /apis/project.openshift.io/v1/projectrequests": {403, `{}`},
	})
	if err := CreateUserProject("user-alice", "alice-token"); !errors.Is(err, ErrNamespaceCreateForbidden) {
		t.Errorf("err = %v, want ErrNamespaceCreateForbidden", err)
	}
}

// runBaseline runs the baseline steps of a reservation sync.
func runBaseline() error {
	cfg := database.GetGPUConfig()
	return ensureUnreservedQueue(cfg, syncFlavors(cfg))
}

func TestEnsureBaseline_CreatesMissing(t *testing.T) {
	origCfg := database.GetGPUConfig()
	defer database.SetGPUConfig(origCfg)
	lastFlavors.Store(nil) // static config: no discovery
	database.SetGPUConfig(&database.GPUConfig{
		Resources:  []database.GPUResourceSpec{{Type: "nvidia.com/gpu", Count: 8}, {Type: "nvidia.com/mig-1g.18gb", Count: 4}},
		FlavorName: "gpu",
	})

	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /api/v1/nodes": {200, `{"items":[
			{"spec":{"taints":[{"key":"nvidia.com/gpu","value":"h200","effect":"NoSchedule"},{"key":"node.kubernetes.io/unreachable","effect":"NoExecute"}]}},
			{"spec":{"taints":[{"key":"nvidia.com/gpu","value":"h200","effect":"NoSchedule"},{"key":"soft","effect":"PreferNoSchedule"}]}}]}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/resourceflavors":           {201, `{}`},
		"PATCH /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved": {201, `{}`},
	})
	if err := runBaseline(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	var flavor, cq map[string]any
	for _, r := range *reqs {
		switch r.Method + " " + r.Path {
		case "POST /apis/kueue.x-k8s.io/v1beta1/resourceflavors":
			flavor = r.Body
		case "PATCH /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved":
			cq = r.Body
		}
	}
	if flavor == nil || cq == nil {
		t.Fatalf("flavor created=%v, clusterqueue created=%v", flavor != nil, cq != nil)
	}
	if name := flavor["metadata"].(map[string]any)["name"]; name != "gpu" {
		t.Errorf("flavor name = %v, want gpu", name)
	}
	tols := flavor["spec"].(map[string]any)["tolerations"].([]any)
	if len(tols) != 1 || tols[0].(map[string]any)["key"] != "nvidia.com/gpu" || tols[0].(map[string]any)["value"] != "h200" {
		t.Errorf("tolerations = %v, want one nvidia.com/gpu=h200 toleration", tols)
	}
	rg := cq["spec"].(map[string]any)["resourceGroups"].([]any)[0].(map[string]any)
	covered := rg["coveredResources"].([]any)
	if len(covered) != 4 || covered[2] != "nvidia.com/gpu" || covered[3] != "nvidia.com/mig-1g.18gb" {
		t.Errorf("coveredResources = %v", covered)
	}
	if fl := rg["flavors"].([]any)[0].(map[string]any)["name"]; fl != "gpu" {
		t.Errorf("clusterqueue flavor = %v, want gpu", fl)
	}
	if l := cq["metadata"].(map[string]any)["labels"].(map[string]any)[labelBaseline]; l != "baseline" {
		t.Errorf("unreserved ClusterQueue label = %v, want the baseline label", l)
	}
}

func TestEnsureBaseline_LeavesExistingFlavor(t *testing.T) {
	origCfg := database.GetGPUConfig()
	defer database.SetGPUConfig(origCfg)
	database.SetGPUConfig(&database.GPUConfig{Resources: []database.GPUResourceSpec{{Type: "nvidia.com/gpu", Count: 8}}, FlavorName: "gpu"})

	// An admin-owned `unreserved` queue (no baseline label) is never modified.
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/gpu":      {200, `{}`},
		"GET /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved": {200, `{"metadata":{"name":"unreserved"},"spec":{"resourceGroups":[{"coveredResources":["cpu","memory","nvidia.com/gpu"],"flavors":[{"name":"gpu"}]}]}}`},
	})
	if err := runBaseline(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range *reqs {
		if r.Path == "/apis/kueue.x-k8s.io/v1beta1/resourceflavors" || r.Path == "/api/v1/nodes" || r.Method == "PATCH" || r.Method == "POST" {
			t.Errorf("unexpected %s %s with existing objects", r.Method, r.Path)
		}
	}
}

func TestEnsureBaseline_MixedModels(t *testing.T) {
	origCfg := database.GetGPUConfig()
	t.Cleanup(func() { database.SetGPUConfig(origCfg); lastFlavors.Store(nil); unreservedGap = "" })
	ApplyDiscoveryResult(discoverFrom(mixedClusterNodes(), nil))

	labeled := `{"metadata":{"name":"unreserved","labels":{"gpubooking.openshift.io/managed":"baseline"}},"spec":{}}`
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/nvidia-l40s": {200, `{}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/resourceflavors":            {201, `{}`},
		"GET /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved":    {200, labeled},
		"PATCH /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved":  {200, `{}`},
	})
	if err := runBaseline(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mu.Lock()
	created := map[string]map[string]any{}
	var cq map[string]any
	for _, r := range *reqs {
		switch {
		case r.Method == "POST" && r.Path == "/apis/kueue.x-k8s.io/v1beta1/resourceflavors":
			created[r.Body["metadata"].(map[string]any)["name"].(string)] = r.Body["spec"].(map[string]any)
		case r.Method == "PATCH" && r.Path == "/apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved":
			cq = r.Body
		case r.Path == "/api/v1/nodes":
			t.Errorf("nodes listed again: discovery already has their taints")
		}
	}
	mu.Unlock()

	// The existing L40S flavor is left alone; L4 and T4 get product flavors.
	if len(created) != 2 {
		t.Fatalf("created flavors = %v, want nvidia-l4 and tesla-t4", created)
	}
	for name, product := range map[string]string{"nvidia-l4": "NVIDIA-L4", "tesla-t4": "Tesla-T4"} {
		spec := created[name]
		labels, _ := spec["nodeLabels"].(map[string]any)
		tols, _ := spec["tolerations"].([]any)
		if len(labels) != 1 || labels["nvidia.com/gpu.product"] != product {
			t.Errorf("%s nodeLabels = %v, want nvidia.com/gpu.product=%s", name, labels, product)
		}
		if len(tols) != 1 || tols[0].(map[string]any)["value"] != strings.ToLower(product) {
			t.Errorf("%s tolerations = %v, want its nodes' taint", name, tols)
		}
	}

	// The labeled `unreserved` queue is updated to list every flavor at 0.
	if cq == nil {
		t.Fatal("labeled unreserved ClusterQueue not updated")
	}
	rg := cq["spec"].(map[string]any)["resourceGroups"].([]any)[0].(map[string]any)
	var names []string
	for _, fl := range rg["flavors"].([]any) {
		f := fl.(map[string]any)
		names = append(names, f["name"].(string))
		for _, r := range f["resources"].([]any) {
			if q := r.(map[string]any)["nominalQuota"]; q != "0" {
				t.Errorf("unreserved %s quota = %v, want 0", f["name"], q)
			}
		}
	}
	if strings.Join(names, ",") != "nvidia-l4,nvidia-l40s,tesla-t4" {
		t.Errorf("unreserved flavors = %v", names)
	}

	// An unlabeled `unreserved` queue is left alone; what it lacks is logged.
	reqs, mu = fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved":    {200, `{"metadata":{"name":"unreserved"},"spec":{"resourceGroups":[{"coveredResources":["cpu","memory","nvidia.com/gpu"],"flavors":[{"name":"nvidia-l40s"}]}]}}`},
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/nvidia-l4":   {200, `{}`},
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/nvidia-l40s": {200, `{}`},
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/tesla-t4":    {200, `{}`},
	})
	if err := runBaseline(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range *reqs {
		if r.Method != "GET" {
			t.Errorf("unexpected %s %s on admin-owned objects", r.Method, r.Path)
		}
	}
	if unreservedGap != "flavor nvidia-l4, flavor tesla-t4" {
		t.Errorf("logged gap = %q", unreservedGap)
	}
}

func TestListUserProjects_UsesUserToken(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/project.openshift.io/v1/projects": {200, `{"items":[{"metadata":{"name":"team-a","labels":{"kueue.openshift.io/managed":"true"}}},{"metadata":{"name":"team-b"}}]}`},
	})
	got, err := ListUserProjects("user-token")
	if err != nil {
		t.Fatalf("ListUserProjects: %v", err)
	}
	want := []UserProject{{Name: "team-a", KueueManaged: true}, {Name: "team-b"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projects = %+v, want %+v", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*reqs) != 1 || (*reqs)[0].Token != "user-token" {
		t.Fatalf("requests = %+v, want one request with the user's token", *reqs)
	}
	q, _ := url.ParseQuery((*reqs)[0].Query)
	if got := q.Get("labelSelector"); got != "opendatahub.io/dashboard=true" {
		t.Errorf("labelSelector = %q, want opendatahub.io/dashboard=true", got)
	}
}

func TestListUserProjects_Error(t *testing.T) {
	fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/project.openshift.io/v1/projects": {403, `{}`},
	})
	if _, err := ListUserProjects("user-token"); err == nil {
		t.Error("expected an error on 403")
	}
}

func TestNamespaceNeedsKueueLabel(t *testing.T) {
	fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /api/v1/namespaces/plain":   {200, `{"metadata":{"name":"plain","labels":{"opendatahub.io/dashboard":"true"}}}`},
		"GET /api/v1/namespaces/managed": {200, `{"metadata":{"name":"managed","labels":{"kueue.openshift.io/managed":"true"}}}`},
		"GET /api/v1/namespaces/missing": {404, `{}`},
	})
	for ns, want := range map[string]bool{"plain": true, "managed": false, "missing": false} {
		got, err := NamespaceNeedsKueueLabel(ns)
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %v", ns, got, err, want)
		}
	}
}

func TestIsUserNamespace(t *testing.T) {
	old := UserNamespaceTemplate
	defer func() { UserNamespaceTemplate = old }()
	long := strings.Repeat("a", 63)
	tests := []struct {
		template, ns string
		want         bool
	}{
		{"user-{username}", "user-alice", true},
		{"user-{username}", "team-x", false},
		{"user-{username}", "user", false},
		{"{username}-gpu", "alice-gpu", true},
		{"{username}-gpu", "alice", false},
		{"u-{username}-gpu", "u-alice-gpu", true},
		{"u-{username}-gpu", "u-alice-lab", false},
		{"{username}", "team-x", true},
	}
	for _, tt := range tests {
		UserNamespaceTemplate = tt.template
		if got := IsUserNamespace(tt.ns); got != tt.want {
			t.Errorf("template %q: IsUserNamespace(%q) = %v, want %v", tt.template, tt.ns, got, tt.want)
		}
	}
	// Names cut at 63 characters lose the end of the template.
	for _, template := range []string{"user-{username}", "{username}-gpu", "u-{username}-gpu"} {
		UserNamespaceTemplate = template
		if ns := UserNamespace(long); !IsUserNamespace(ns) {
			t.Errorf("template %q: IsUserNamespace(%q) = false", template, ns)
		}
	}
}

func TestSyncBookingNamespace(t *testing.T) {
	tests := map[string]string{
		syncBookingID(database.SourceConsumed, "team-x", "nvidia-l4/nvidia.com/gpu", 0, "2026-01-02"): "team-x",
		syncBookingID(database.SourceExternal, "team-x", "nvidia.com/mig-1g.5gb", 12, "2026-01-02"):   "team-x",
		"kueue-team-x-mig3g-s0-2026-01-02": "team-x",
		"booking-123":                      "",
	}
	for id, want := range tests {
		if got := SyncBookingNamespace(id); got != want {
			t.Errorf("SyncBookingNamespace(%q) = %q, want %q", id, got, want)
		}
	}
}
