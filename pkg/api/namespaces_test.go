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
)

func withProjects(t *testing.T, projects []string, err error) {
	t.Helper()
	orig := listUserProjectsFn
	listUserProjectsFn = func(*http.Request) ([]string, error) { return projects, err }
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
