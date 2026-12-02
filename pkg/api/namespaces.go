package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/kube"
)

const (
	// maxProjectAdminChecks caps the per-project admin checks of one
	// /api/namespaces call; projects past it are left out ("truncated").
	maxProjectAdminChecks = 50
	// projectAdminCheckWorkers bounds the concurrent admin checks.
	projectAdminCheckWorkers = 8
)

// listUserProjectsFn returns the dashboard projects the requesting user can
// see, using their own bearer token. Returns nothing without a Kubernetes
// client (local development). Overridden in tests.
var listUserProjectsFn = func(r *http.Request) ([]kube.UserProject, error) {
	if !kube.K8sAvailable() {
		return nil, nil
	}
	return kube.ListUserProjects(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

// ownNamespaceNeedsLabelFn reports whether the user's own namespace exists
// without the Kueue label. It is read directly because the namespace may not
// carry the dashboard label that the project list filters on. Overridden in
// tests.
var ownNamespaceNeedsLabelFn = func(ns string) (bool, error) {
	if !kube.K8sAvailable() {
		return false, nil
	}
	return kube.NamespaceNeedsKueueLabel(ns)
}

// ownNamespaceMissing reports whether the user's own namespace does not exist
// and would not be created by a booking (see ensureUserNamespaceFn). A failed
// check counts as not missing: the booking itself is checked again.
func ownNamespaceMissing(ctx context.Context, user *UserInfo, ns string) bool {
	exists, err := namespaceExistsFn(ns)
	if err != nil {
		slog.Error("user namespace check failed", "namespace", ns, "error", err)
		return false
	}
	if exists {
		return false
	}
	if !kube.NamespaceProvisioning {
		return true
	}
	allowed, err := canCreateProjectFn(ctx, user)
	if err != nil {
		slog.Error("project creation check failed", "user", user.Username, "error", err)
		return false
	}
	return !allowed
}

type bookableNamespace struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	// NeedsKueueLabel is true for an existing project without the
	// kueue.openshift.io/managed label when namespace provisioning is on: the
	// plugin adds the label when a reservation for it starts, so pods created
	// there afterwards go through Kueue.
	NeedsKueueLabel bool `json:"needsKueueLabel,omitempty"`
}

// NamespacesHandler lists the namespaces the current user can book for: their
// own user namespace first (the default, even if not created yet), then the
// dashboard projects they administer. When the own namespace does not exist
// and the user may not create it, it is left out and named in
// "missingNamespace". "truncated" is true when not every
// visible project could be checked; booking still accepts any namespace the
// user administers.
func NamespacesHandler(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r)
	own := kube.UserNamespace(user.Username)

	projects, err := listUserProjectsFn(r)
	if err != nil {
		// Booking for oneself still works; only the project choices are missing.
		slog.Error("listing user projects failed", "user", user.Username, "error", err)
	}
	needsLabel := map[string]bool{}
	candidates := make([]string, 0, len(projects))
	for _, p := range projects {
		needsLabel[p.Name] = !p.KueueManaged
		if p.Name != own {
			candidates = append(candidates, p.Name)
		}
	}
	_, ownListed := needsLabel[own]
	missingNamespace := ""
	namespaces := []bookableNamespace{}
	if !ownListed && ownNamespaceMissing(r.Context(), user, own) {
		missingNamespace = own
	}
	if !kube.NamespaceProvisioning {
		needsLabel = map[string]bool{}
	} else if !ownListed && missingNamespace == "" {
		need, err := ownNamespaceNeedsLabelFn(own)
		if err != nil {
			slog.Error("checking own namespace labels failed", "namespace", own, "error", err)
		}
		needsLabel[own] = need
	}
	if missingNamespace == "" {
		namespaces = append(namespaces, bookableNamespace{Name: own, Default: true, NeedsKueueLabel: needsLabel[own]})
	}

	truncated := false
	if !user.IsAdmin {
		if len(candidates) > maxProjectAdminChecks {
			slog.Warn("namespaces: project admin check limit reached", "user", user.Username, "projects", len(candidates), "limit", maxProjectAdminChecks)
			candidates = candidates[:maxProjectAdminChecks]
			truncated = true
		}
		allowed := make([]bool, len(candidates))
		sem := make(chan struct{}, projectAdminCheckWorkers)
		var wg sync.WaitGroup
		for i, ns := range candidates {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				ok, err := namespaceAdminFn(r.Context(), user, ns)
				if err != nil {
					slog.Error("namespace admin check failed", "namespace", ns, "user", user.Username, "error", err)
				}
				allowed[i] = err == nil && ok
			}()
		}
		wg.Wait()
		kept := candidates[:0]
		for i, ns := range candidates {
			if allowed[i] {
				kept = append(kept, ns)
			}
		}
		candidates = kept
	}
	for _, ns := range candidates {
		namespaces = append(namespaces, bookableNamespace{Name: ns, NeedsKueueLabel: needsLabel[ns]})
	}

	resp := map[string]any{"namespaces": namespaces, "truncated": truncated}
	if missingNamespace != "" {
		resp["missingNamespace"] = missingNamespace
	}
	JsonResponse(w, resp)
}
