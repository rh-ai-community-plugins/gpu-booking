package kube

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestEnsureBaseline_CreatesMissing(t *testing.T) {
	origCfg := database.GetGPUConfig()
	defer database.SetGPUConfig(origCfg)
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
		"POST /apis/kueue.x-k8s.io/v1beta1/resourceflavors": {201, `{}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/clusterqueues":   {201, `{}`},
	})
	if err := ensureBaseline(); err != nil {
		t.Fatalf("ensureBaseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	var flavor, cq map[string]any
	for _, r := range *reqs {
		switch r.Method + " " + r.Path {
		case "POST /apis/kueue.x-k8s.io/v1beta1/resourceflavors":
			flavor = r.Body
		case "POST /apis/kueue.x-k8s.io/v1beta1/clusterqueues":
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
}

func TestEnsureBaseline_LeavesExistingFlavor(t *testing.T) {
	origCfg := database.GetGPUConfig()
	defer database.SetGPUConfig(origCfg)
	database.SetGPUConfig(&database.GPUConfig{Resources: []database.GPUResourceSpec{{Type: "nvidia.com/gpu", Count: 8}}, FlavorName: "gpu"})

	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/kueue.x-k8s.io/v1beta1/resourceflavors/gpu": {200, `{}`},
		"POST /apis/kueue.x-k8s.io/v1beta1/clusterqueues":      {409, `{}`},
	})
	if err := ensureBaseline(); err != nil {
		t.Fatalf("ensureBaseline: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range *reqs {
		if r.Path == "/apis/kueue.x-k8s.io/v1beta1/resourceflavors" || r.Path == "/api/v1/nodes" {
			t.Errorf("unexpected %s %s with an existing flavor", r.Method, r.Path)
		}
	}
}

func TestListUserProjects_UsesUserToken(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/project.openshift.io/v1/projects": {200, `{"items":[{"metadata":{"name":"team-a"}},{"metadata":{"name":"team-b"}}]}`},
	})
	got, err := ListUserProjects("user-token")
	if err != nil {
		t.Fatalf("ListUserProjects: %v", err)
	}
	if len(got) != 2 || got[0] != "team-a" || got[1] != "team-b" {
		t.Errorf("projects = %v, want [team-a team-b]", got)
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
