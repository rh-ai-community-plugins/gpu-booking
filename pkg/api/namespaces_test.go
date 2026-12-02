package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/kube"
)

// withProjects fakes the user's project list; every project is Kueue-managed.
func withProjects(t *testing.T, names []string, err error) {
	t.Helper()
	var projects []kube.UserProject
	for _, n := range names {
		projects = append(projects, kube.UserProject{Name: n, KueueManaged: true})
	}
	withUserProjects(t, projects, err)
}

func withUserProjects(t *testing.T, projects []kube.UserProject, err error) {
	t.Helper()
	orig := listUserProjectsFn
	listUserProjectsFn = func(*http.Request) ([]kube.UserProject, error) { return projects, err }
	t.Cleanup(func() { listUserProjectsFn = orig })
}

func getNamespaces(t *testing.T, user *UserInfo) []bookableNamespace {
	t.Helper()
	ns, _ := getNamespacesResp(t, user)
	return ns
}

func getNamespacesResp(t *testing.T, user *UserInfo) ([]bookableNamespace, bool) {
	t.Helper()
	w := httptest.NewRecorder()
	NamespacesHandler(w, reqWithUser(httptest.NewRequest(http.MethodGet, "/namespaces", nil), user))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Namespaces []bookableNamespace `json:"namespaces"`
		Truncated  bool                `json:"truncated"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.Namespaces, resp.Truncated
}

func TestNamespacesNoCluster(t *testing.T) {
	// Default listUserProjectsFn: no Kubernetes client in tests.
	got := getNamespaces(t, testUser())
	want := []bookableNamespace{{Name: "user-testuser", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("namespaces = %+v, want %+v", got, want)
	}
}

func TestNamespacesFiltersByProjectAdmin(t *testing.T) {
	withProjects(t, []string{"team-a", "user-testuser", "team-b", "team-c"}, nil)
	orig := namespaceAdminFn
	var mu sync.Mutex
	var checked []string
	namespaceAdminFn = func(_ context.Context, _ *UserInfo, ns string) (bool, error) {
		mu.Lock()
		checked = append(checked, ns)
		mu.Unlock()
		if ns == "team-c" {
			return false, errors.New("boom")
		}
		return ns == "team-a", nil
	}
	t.Cleanup(func() { namespaceAdminFn = orig })

	got := getNamespaces(t, testUser())
	want := []bookableNamespace{{Name: "user-testuser", Default: true}, {Name: "team-a"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("namespaces = %+v, want %+v", got, want)
	}
	sort.Strings(checked)
	if !reflect.DeepEqual(checked, []string{"team-a", "team-b", "team-c"}) {
		t.Errorf("checked = %v, want team-a, team-b, team-c (own namespace not checked)", checked)
	}
}

func TestNamespacesClusterAdminGetsAllProjects(t *testing.T) {
	withProjects(t, []string{"team-a", "team-b"}, nil)
	orig := namespaceAdminFn
	namespaceAdminFn = func(context.Context, *UserInfo, string) (bool, error) {
		t.Error("no per-project check expected for cluster admins")
		return false, nil
	}
	t.Cleanup(func() { namespaceAdminFn = orig })

	got := getNamespaces(t, testAdmin())
	want := []bookableNamespace{{Name: "user-admin", Default: true}, {Name: "team-a"}, {Name: "team-b"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("namespaces = %+v, want %+v", got, want)
	}
}

func TestNamespacesListErrorKeepsDefault(t *testing.T) {
	withProjects(t, nil, errors.New("forbidden"))
	got := getNamespaces(t, testUser())
	if len(got) != 1 || got[0].Name != "user-testuser" || !got[0].Default {
		t.Errorf("namespaces = %+v, want only the default", got)
	}
}

func TestNamespacesCapsAdminChecks(t *testing.T) {
	var projects []string
	for i := 0; i < maxProjectAdminChecks+10; i++ {
		projects = append(projects, fmt.Sprintf("team-%d", i))
	}
	withProjects(t, projects, nil)
	var mu sync.Mutex
	calls := 0
	orig := namespaceAdminFn
	namespaceAdminFn = func(context.Context, *UserInfo, string) (bool, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return true, nil
	}
	t.Cleanup(func() { namespaceAdminFn = orig })

	got, truncated := getNamespacesResp(t, testUser())
	if calls != maxProjectAdminChecks || len(got) != maxProjectAdminChecks+1 || !truncated {
		t.Errorf("calls = %d, namespaces = %d, truncated = %v; want %d, %d, true", calls, len(got), truncated, maxProjectAdminChecks, maxProjectAdminChecks+1)
	}
	// Order follows the project list.
	for i, ns := range got[1:] {
		if ns.Name != projects[i] {
			t.Fatalf("namespaces[%d] = %s, want %s", i+1, ns.Name, projects[i])
		}
	}

	// Under the cap: not truncated.
	withProjects(t, projects[:3], nil)
	if _, truncated := getNamespacesResp(t, testUser()); truncated {
		t.Error("truncated = true for 3 projects")
	}
}

func TestNamespacesFlagsProjectsWithoutKueueLabel(t *testing.T) {
	withUserProjects(t, []kube.UserProject{
		{Name: "user-testuser", KueueManaged: false},
		{Name: "team-a", KueueManaged: true},
		{Name: "serving", KueueManaged: false},
	}, nil)
	user := testUser()
	user.IsAdmin = true
	got := getNamespaces(t, user)
	want := []bookableNamespace{
		{Name: "user-testuser", Default: true, NeedsKueueLabel: true},
		{Name: "team-a"},
		{Name: "serving", NeedsKueueLabel: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("namespaces = %+v, want %+v", got, want)
	}
}

func TestNamespacesOwnNamespaceOutsideDashboardList(t *testing.T) {
	withProjects(t, []string{"team-a"}, nil)
	orig := ownNamespaceNeedsLabelFn
	t.Cleanup(func() { ownNamespaceNeedsLabelFn = orig })
	var asked string
	ownNamespaceNeedsLabelFn = func(ns string) (bool, error) { asked = ns; return true, nil }

	user := testUser()
	user.IsAdmin = true
	got := getNamespaces(t, user)
	if asked != "user-testuser" || !got[0].NeedsKueueLabel {
		t.Errorf("own namespace = %+v (checked %q), want needsKueueLabel from a direct read", got[0], asked)
	}
}

func TestNamespacesMissingOwnNamespace(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name         string
		listed       bool
		exists       bool
		existsErr    error
		provision    bool
		canCreate    bool
		canCreateErr error
		missing      bool
	}{
		{name: "exists", exists: true, provision: true},
		{name: "listed", listed: true, provision: true},
		{name: "user may create it", provision: true, canCreate: true},
		{name: "user may not create it", provision: true, missing: true},
		{name: "provisioning off", canCreate: true, missing: true},
		{name: "exists without provisioning", exists: true},
		{name: "existence check fails", existsErr: boom, provision: true},
		{name: "permission check fails", provision: true, canCreateErr: boom},
	}
	origExists, origCreate, origProvision, origAdmin := namespaceExistsFn, canCreateProjectFn, kube.NamespaceProvisioning, namespaceAdminFn
	t.Cleanup(func() {
		namespaceExistsFn, canCreateProjectFn, kube.NamespaceProvisioning, namespaceAdminFn = origExists, origCreate, origProvision, origAdmin
	})
	namespaceAdminFn = func(context.Context, *UserInfo, string) (bool, error) { return true, nil }
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			projects := []string{"team-a"}
			if c.listed {
				projects = append(projects, "user-testuser")
			}
			withProjects(t, projects, nil)
			namespaceExistsFn = func(string) (bool, error) { return c.exists, c.existsErr }
			canCreateProjectFn = func(context.Context, *UserInfo) (bool, error) { return c.canCreate, c.canCreateErr }
			kube.NamespaceProvisioning = c.provision

			w := httptest.NewRecorder()
			NamespacesHandler(w, reqWithUser(httptest.NewRequest(http.MethodGet, "/namespaces", nil), testUser()))
			var resp struct {
				Namespaces       []bookableNamespace `json:"namespaces"`
				MissingNamespace string              `json:"missingNamespace"`
			}
			if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			want, wantMissing := []bookableNamespace{{Name: "user-testuser", Default: true}, {Name: "team-a"}}, ""
			if c.missing {
				want, wantMissing = []bookableNamespace{{Name: "team-a"}}, "user-testuser"
			}
			if !reflect.DeepEqual(resp.Namespaces, want) || resp.MissingNamespace != wantMissing {
				t.Errorf("got %+v, missing %q; want %+v, missing %q", resp.Namespaces, resp.MissingNamespace, want, wantMissing)
			}
		})
	}
}

func TestNamespacesNoLabelFlagWithoutProvisioning(t *testing.T) {
	withUserProjects(t, []kube.UserProject{{Name: "user-testuser"}, {Name: "serving"}}, nil)
	orig := kube.NamespaceProvisioning
	kube.NamespaceProvisioning = false
	t.Cleanup(func() { kube.NamespaceProvisioning = orig })

	user := testUser()
	user.IsAdmin = true
	for _, ns := range getNamespaces(t, user) {
		if ns.NeedsKueueLabel {
			t.Errorf("%s: needsKueueLabel set although provisioning is off", ns.Name)
		}
	}
}
