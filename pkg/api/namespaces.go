package api

import (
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
var listUserProjectsFn = func(r *http.Request) ([]string, error) {
	if !kube.K8sAvailable() {
		return nil, nil
	}
	return kube.ListUserProjects(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

type bookableNamespace struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// NamespacesHandler lists the namespaces the current user can book for: their
// own user namespace first (the default, even if not created yet), then the
// dashboard projects they administer. "truncated" is true when not every
// visible project could be checked; booking still accepts any namespace the
// user administers.
func NamespacesHandler(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r)
	own := kube.UserNamespace(user.Username)
	namespaces := []bookableNamespace{{Name: own, Default: true}}

	projects, err := listUserProjectsFn(r)
	if err != nil {
		// Booking for oneself still works; only the project choices are missing.
		slog.Error("listing user projects failed", "user", user.Username, "error", err)
	}
	candidates := make([]string, 0, len(projects))
	for _, ns := range projects {
		if ns != own {
			candidates = append(candidates, ns)
		}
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
		namespaces = append(namespaces, bookableNamespace{Name: ns})
	}

	JsonResponse(w, map[string]any{"namespaces": namespaces, "truncated": truncated})
}
