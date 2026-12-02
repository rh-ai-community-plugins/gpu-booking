package kube

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

// Settings for namespace provisioning and the Kueue baseline, set from the
// environment at startup.
var (
	// UserNamespaceTemplate names a user's booking namespace; "{username}" is
	// replaced by the sanitized OpenShift username.
	UserNamespaceTemplate = "user-{username}"
	// NamespaceProvisioning lets the plugin create missing user namespaces
	// (as the user) and add the Kueue labels and `default` LocalQueue to
	// namespaces it books into.
	NamespaceProvisioning = true
	// ManageBaseline lets the plugin create the GPU ResourceFlavors and the
	// `unreserved` ClusterQueue when they do not exist, and keep the
	// `unreserved` ClusterQueue it created in sync with the flavors. Other
	// existing objects are never modified.
	ManageBaseline = true
)

// Labels a namespace needs before Kueue admits its workloads and the dashboard
// lists it as a project.
var provisionedNamespaceLabels = map[string]string{
	"kueue.openshift.io/managed": "true",
	"opendatahub.io/dashboard":   "true",
}

// ErrNamespaceCreateForbidden is returned when the user may not create their
// namespace (self-provisioning disabled for them).
var ErrNamespaceCreateForbidden = errors.New("namespace creation forbidden")

// UserNamespace returns the namespace a user's bookings apply to.
func UserNamespace(username string) string {
	ns := strings.ReplaceAll(UserNamespaceTemplate, "{username}", sanitizeK8sName(username))
	if len(ns) > 63 {
		ns = ns[:63]
	}
	return strings.Trim(ns, "-")
}

// IsUserNamespace reports whether ns is named like a user namespace, whatever
// the user.
func IsUserNamespace(ns string) bool {
	if ok, _ := path.Match(strings.ReplaceAll(UserNamespaceTemplate, "{username}", "*"), ns); ok {
		return true
	}
	// UserNamespace cuts names at 63 characters and trims dashes, so a long
	// one may have lost what the template has after {username}.
	prefix, _, _ := strings.Cut(UserNamespaceTemplate, "{username}")
	return len(ns) >= 62 && strings.HasPrefix(ns, prefix)
}

// ReservationCQName returns the ClusterQueue name of a booking owner's
// reservation: the namespace the booking applies to.
func ReservationCQName(owner string, isSystem bool) string {
	return bookingNamespace(owner, isSystem)
}

// k8sRequest sends a request to the API server with the given bearer token
// and returns the status code and body.
func k8sRequest(method, path, contentType string, body []byte, token string) (int, []byte, error) {
	req, err := http.NewRequest(method, k8sHost+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := k8sHTTPClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("k8s %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, respBody, nil
}

// k8sCreateIfMissing creates an object with the ServiceAccount token, treating
// "already exists" as success. Existing objects are left untouched.
func k8sCreateIfMissing(collectionPath string, manifest map[string]any) (bool, error) {
	body, err := json.Marshal(manifest)
	if err != nil {
		return false, err
	}
	status, respBody, err := k8sRequest("POST", collectionPath, "application/json", body, k8sToken)
	if err != nil {
		return false, err
	}
	switch {
	case status == http.StatusConflict:
		return false, nil
	case status >= 300:
		return false, fmt.Errorf("k8s create %s returned %d: %s", collectionPath, status, truncateBody(respBody))
	}
	return true, nil
}

// CreateUserProject creates a namespace through an OpenShift ProjectRequest
// using the user's own token, so the cluster's self-provisioning policy
// applies. Returns ErrNamespaceCreateForbidden when the user may not do it.
func CreateUserProject(ns, userToken string) error {
	body, _ := json.Marshal(map[string]any{
		"apiVersion": "project.openshift.io/v1",
		"kind":       "ProjectRequest",
		"metadata":   map[string]any{"name": ns},
	})
	status, respBody, err := k8sRequest("POST", "/apis/project.openshift.io/v1/projectrequests", "application/json", body, userToken)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusForbidden:
		return ErrNamespaceCreateForbidden
	case status == http.StatusConflict:
		return nil
	case status >= 300:
		return fmt.Errorf("project request %s returned %d: %s", ns, status, truncateBody(respBody))
	}
	slog.Info("namespace provisioning: created project", "namespace", ns)
	return nil
}

// UserProject is a dashboard project visible to a user.
type UserProject struct {
	Name string
	// KueueManaged is true when the project already has the
	// kueue.openshift.io/managed label.
	KueueManaged bool
}

// ListUserProjects returns the dashboard projects (label
// opendatahub.io/dashboard=true) visible to the owner of userToken, listed
// through the OpenShift projects API with that token: users only see the
// projects they have access to.
func ListUserProjects(userToken string) ([]UserProject, error) {
	status, body, err := k8sRequest("GET", "/apis/project.openshift.io/v1/projects?labelSelector="+url.QueryEscape("opendatahub.io/dashboard=true"), "", nil, userToken)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("listing projects returned %d: %s", status, truncateBody(body))
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("parsing project list: %w", err)
	}
	projects := make([]UserProject, 0, len(list.Items))
	for _, item := range list.Items {
		_, managed := item.Metadata.Labels["kueue.openshift.io/managed"]
		projects = append(projects, UserProject{Name: item.Metadata.Name, KueueManaged: managed})
	}
	return projects, nil
}

// NamespaceNeedsKueueLabel reports whether namespace ns exists without the
// kueue.openshift.io/managed label, read with the ServiceAccount token.
func NamespaceNeedsKueueLabel(ns string) (bool, error) {
	status, body, err := k8sRequest("GET", "/api/v1/namespaces/"+ns, "", nil, k8sToken)
	if err != nil {
		return false, err
	}
	switch {
	case status == http.StatusNotFound:
		return false, nil
	case status != http.StatusOK:
		return false, fmt.Errorf("reading namespace %s returned %d: %s", ns, status, truncateBody(body))
	}
	var namespace k8sNamespace
	if err := json.Unmarshal(body, &namespace); err != nil {
		return false, fmt.Errorf("parsing namespace: %w", err)
	}
	_, managed := namespace.Metadata.Labels["kueue.openshift.io/managed"]
	return !managed, nil
}

// provisionNamespace adds the Kueue/dashboard labels and a `default`
// LocalQueue (pointing at `unreserved`) to a namespace when they are missing.
// Existing labels and LocalQueues are not changed.
func provisionNamespace(ns string) error {
	body, err := K8sGet("/api/v1/namespaces/" + ns)
	if err != nil {
		return err
	}
	var namespace k8sNamespace
	if err := json.Unmarshal(body, &namespace); err != nil {
		return fmt.Errorf("parsing namespace: %w", err)
	}
	missing := map[string]string{}
	for k, v := range provisionedNamespaceLabels {
		if _, ok := namespace.Metadata.Labels[k]; !ok {
			missing[k] = v
		}
	}
	if len(missing) > 0 {
		patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": missing}})
		status, respBody, err := k8sRequest("PATCH", "/api/v1/namespaces/"+ns, "application/merge-patch+json", patch, k8sToken)
		if err != nil {
			return err
		}
		if status >= 300 {
			return fmt.Errorf("labeling namespace %s returned %d: %s", ns, status, truncateBody(respBody))
		}
		slog.Info("namespace provisioning: labeled namespace", "namespace", ns)
	}

	created, err := k8sCreateIfMissing(fmt.Sprintf("/apis/kueue.x-k8s.io/v1beta1/namespaces/%s/localqueues", ns), map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "LocalQueue",
		"metadata":   map[string]any{"name": "default", "namespace": ns},
		"spec":       map[string]any{"clusterQueue": "unreserved"},
	})
	if err != nil {
		return err
	}
	if created {
		slog.Info("namespace provisioning: created default LocalQueue", "namespace", ns)
	}
	return nil
}

// labelBaseline marks the Kueue objects the plugin created as baseline; it
// keeps a labeled `unreserved` ClusterQueue in sync with the GPU flavors.
const labelBaseline = labelPrefix + "managed"

// unreservedGap is the last logged list of flavors/resources missing from an
// `unreserved` ClusterQueue the plugin does not manage (logged once per change).
var unreservedGap string

// syncFlavors returns which GPU flavors of the config exist, creating the
// missing ones first when ManageBaseline is on (existing flavors are never
// modified). The plugin's Kueue objects only reference existing flavors: a
// missing one makes Kueue deactivate the whole queue.
func syncFlavors(cfg *database.GPUConfig) map[string]bool {
	known := map[string]DiscoveredFlavor{}
	if p := lastFlavors.Load(); p != nil {
		for _, f := range *p {
			known[f.Name] = f
		}
	}
	flavors := cfg.Flavors()
	exists := map[string]bool{}
	for _, flavor := range flavors {
		ok, err := K8sResourceExists("/apis/kueue.x-k8s.io/v1beta1/resourceflavors/" + flavor)
		if err != nil {
			// Unknown: keep using it rather than drop its reservations.
			slog.Error("baseline: cannot read ResourceFlavor", "flavor", flavor, "error", err)
			exists[flavor] = true
			continue
		}
		if !ok && ManageBaseline {
			if ok, err = createFlavor(flavor, known[flavor], len(flavors) == 1); err != nil {
				slog.Error("baseline: failed to create ResourceFlavor", "flavor", flavor, "error", err)
			}
		}
		if !ok {
			warnOnce("baseline: ResourceFlavor is missing; bookings of its GPU model reserve nothing until it exists", "flavor", flavor)
		}
		exists[flavor] = ok
	}
	return exists
}

// flavorList returns the config's flavors (in spec order) that exist; all of
// them when existence is unknown (nil).
func flavorList(cfg *database.GPUConfig, exists map[string]bool) []string {
	var out []string
	for _, f := range cfg.Flavors() {
		if exists == nil || exists[f] {
			out = append(out, f)
		}
	}
	return out
}

// createFlavor creates a ResourceFlavor from its discovered node labels and
// tolerations. Without discovery info, only the flavor of a single-flavor
// config can be created: it targets every GPU node. Returns whether the
// flavor now exists.
func createFlavor(name string, info DiscoveredFlavor, single bool) (bool, error) {
	var err error
	labels, tolerations := info.NodeLabels, info.Tolerations
	if len(labels) == 0 {
		if !single {
			warnOnce("baseline: ResourceFlavor is missing and its GPU nodes are unknown; create it with nodeLabels selecting only that GPU model", "flavor", name)
			return false, nil
		}
		labels = map[string]string{"nvidia.com/gpu.present": "true"}
		if info.Name == "" { // not from discovery: read the GPU node taints
			if tolerations, err = gpuNodeTolerations(); err != nil {
				return false, err
			}
		}
	}
	spec := map[string]any{"nodeLabels": labels}
	if len(tolerations) > 0 {
		spec["tolerations"] = tolerations
	}
	created, err := k8sCreateIfMissing("/apis/kueue.x-k8s.io/v1beta1/resourceflavors", map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "ResourceFlavor",
		"metadata":   map[string]any{"name": name, "labels": map[string]string{labelBaseline: "baseline"}},
		"spec":       spec,
	})
	if err != nil {
		return false, err
	}
	if created {
		slog.Info("baseline: created ResourceFlavor", "flavor", name, "nodeLabels", labels)
	}
	return true, nil
}

// ensureUnreservedQueue creates the `unreserved` ClusterQueue, or updates it
// when it carries the baseline label (its resourceGroups are then the
// plugin's), so it lists every existing GPU flavor and every GPU resource
// (with quota 0: it only borrows from the cohort). An `unreserved` queue
// without the label belongs to the admin: it is never modified, and what it
// lacks is logged.
func ensureUnreservedQueue(cfg *database.GPUConfig, exists map[string]bool) error {
	flavors := flavorList(cfg, exists)
	if len(flavors) == 0 {
		return nil
	}
	const path = "/apis/kueue.x-k8s.io/v1beta1/clusterqueues/unreserved"
	status, body, err := k8sRequest("GET", path, "", nil, k8sToken)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusOK:
		var cq struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				ResourceGroups []struct {
					CoveredResources []string `json:"coveredResources"`
					Flavors          []struct {
						Name string `json:"name"`
					} `json:"flavors"`
				} `json:"resourceGroups"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(body, &cq); err != nil {
			return fmt.Errorf("parsing unreserved ClusterQueue: %w", err)
		}
		if cq.Metadata.Labels[labelBaseline] == "" {
			has := map[string]bool{}
			for _, rg := range cq.Spec.ResourceGroups {
				for _, r := range rg.CoveredResources {
					has["resource "+r] = true
				}
				for _, f := range rg.Flavors {
					has["flavor "+f.Name] = true
				}
			}
			var missing []string
			for _, f := range flavors {
				if !has["flavor "+f] {
					missing = append(missing, "flavor "+f)
				}
			}
			for _, r := range cfg.KubeResources() {
				if !has["resource "+r] {
					missing = append(missing, "resource "+r)
				}
			}
			if gap := strings.Join(missing, ", "); gap != unreservedGap {
				unreservedGap = gap
				if gap != "" {
					slog.Warn("baseline: the `unreserved` ClusterQueue is not managed by the plugin and lacks GPU flavors/resources; workloads cannot borrow them until an admin adds them (quota 0)", "missing", gap)
				}
			}
			return nil
		}
	case status != http.StatusNotFound:
		return fmt.Errorf("getting unreserved ClusterQueue returned %d: %s", status, truncateBody(body))
	}
	err = k8sApply(path, map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "ClusterQueue",
		"metadata":   map[string]any{"name": "unreserved", "labels": map[string]string{labelBaseline: "baseline"}},
		"spec": map[string]any{
			"cohort":            "unreserved",
			"namespaceSelector": map[string]any{},
			"preemption":        map[string]any{"reclaimWithinCohort": "Never"},
			"queueingStrategy":  "BestEffortFIFO",
			"resourceGroups":    kueueResourceGroups(cfg, flavors, func(string, string) string { return "0" }),
		},
	})
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		slog.Info("baseline: created unreserved ClusterQueue", "flavors", flavors)
	}
	return nil
}

// gpuNodeTolerations returns tolerations matching the scheduling taints of
// all GPU nodes.
func gpuNodeTolerations() ([]map[string]any, error) {
	nodes, err := discoverGPUNodes()
	if err != nil {
		return nil, err
	}
	return tolerationsFor(nodes), nil
}

// tolerationsFor returns tolerations matching the scheduling taints of the
// nodes, deduplicated.
func tolerationsFor(nodes []discoveredNode) []map[string]any {
	seen := map[string]bool{}
	var tolerations []map[string]any
	for _, n := range nodes {
		for _, t := range n.Taints {
			if t.Effect != "NoSchedule" && t.Effect != "NoExecute" {
				continue
			}
			// Node lifecycle taints (unreachable, not-ready, ...) are not pool taints.
			if strings.HasPrefix(t.Key, "node.kubernetes.io/") || strings.HasPrefix(t.Key, "node.cloudprovider.kubernetes.io/") {
				continue
			}
			id := t.Key + "=" + t.Value + ":" + t.Effect
			if seen[id] {
				continue
			}
			seen[id] = true
			tol := map[string]any{"key": t.Key, "effect": t.Effect, "operator": "Exists"}
			if t.Value != "" {
				tol["operator"] = "Equal"
				tol["value"] = t.Value
			}
			tolerations = append(tolerations, tol)
		}
	}
	return tolerations
}
