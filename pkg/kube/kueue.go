package kube

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

// Kubernetes API types for LocalQueue and Namespace

type k8sLocalQueueList struct {
	Items []k8sLocalQueue `json:"items"`
}

type k8sLocalQueue struct {
	Metadata k8sMetadata         `json:"metadata"`
	Status   k8sLocalQueueStatus `json:"status"`
}

type k8sMetadata struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type k8sLocalQueueStatus struct {
	ReservingWorkloads int                   `json:"reservingWorkloads"`
	AdmittedWorkloads  int                   `json:"admittedWorkloads"`
	FlavorUsage        []k8sFlavorUsageEntry `json:"flavorUsage"`
	FlavorsReservation []k8sFlavorUsageEntry `json:"flavorsReservation"`
	FlavorsUsage       []k8sFlavorUsageEntry `json:"flavorsUsage"`
}

type k8sFlavorUsageEntry struct {
	Name      string             `json:"name"`
	Resources []k8sResourceUsage `json:"resources"`
}

type k8sResourceUsage struct {
	Name  string `json:"name"`
	Total string `json:"total"`
}

type k8sNamespace struct {
	Metadata k8sNamespaceMetadata `json:"metadata"`
}

type k8sNamespaceMetadata struct {
	Name        string            `json:"name"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type resourceUsage struct {
	Namespace string
	User      string
	Resource  string
	Count     int
	// Source is the kind of row written: database.SourceConsumed (Kueue
	// usage, the default when empty) or database.SourceExternal.
	Source string
}

// nsType keys GPU units by namespace and bookable type (spec Type).
type nsType struct{ ns, typ string }

// externalUsage holds, per bookable type, the GPUs in use outside Kueue that
// the kueue sync publishes; applyCohortRemaining takes them off the
// `unreserved` Cohort. Replaced whole, never mutated; nil until known.
var externalUsage atomic.Pointer[map[string]int]

// externalAttempted is set once the first kueue sync has tried to count the
// GPUs in use outside Kueue. Until then the reservation sync leaves the
// Cohort alone, so a restart does not hand those GPUs back to borrowers.
var externalAttempted atomic.Bool

// external is the kueue sync's memory of the GPUs in use outside Kueue,
// per namespace and type. Only kueueSync uses it (a single goroutine).
var external struct {
	last      map[nsType]int // the last count
	published map[nsType]int // what the rows and the Cohort show; nil until a count succeeds
}

var (
	KueueSyncEnabled  bool
	KueueSyncInterval int
	KueueBookingDays  int
	k8sHost           string
	k8sToken          string
	k8sHTTPClient     *http.Client
)

func InitK8sClient() {
	if initK8sInCluster() {
		return
	}
	if initK8sFromKubeconfig() {
		return
	}
	slog.Info("k8s client: no cluster access available")
}

// K8sAvailable reports whether a Kubernetes API client is configured.
// Callers use this to skip live API checks (e.g. namespace verification)
// when running outside a cluster.
func K8sAvailable() bool {
	return k8sHost != "" && k8sToken != ""
}

// K8sResourceExists reports whether a resource at the given API path exists.
// Returns (false, nil) for 404 and (false, err) for other failures.
func K8sResourceExists(path string) (bool, error) {
	if !K8sAvailable() {
		return false, fmt.Errorf("k8s client not available")
	}
	req, err := http.NewRequest("GET", k8sHost+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+k8sToken)
	req.Header.Set("Accept", "application/json")

	resp, err := k8sHTTPClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("k8s API request %s: %w", path, err)
	}
	defer resp.Body.Close()
	io.ReadAll(resp.Body)

	switch {
	case resp.StatusCode == http.StatusOK:
		return true, nil
	case resp.StatusCode == http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("k8s API %s returned %d", path, resp.StatusCode)
	}
}

// NamespaceExists checks whether a namespace exists in the cluster.
// Returns an error if the API client is not configured or the request fails.
func NamespaceExists(ns string) (bool, error) {
	return K8sResourceExists("/api/v1/namespaces/" + ns)
}

func initK8sInCluster() bool {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	port := os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return false
	}
	k8sHost = fmt.Sprintf("https://%s:%s", host, port)

	tokenBytes, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
	if err != nil {
		k8sHost = ""
		return false
	}
	k8sToken = strings.TrimSpace(string(tokenBytes))

	k8sHTTPClient = &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{},
		},
	}

	caCert, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")
	if err == nil {
		pool, _ := x509.SystemCertPool()
		if pool == nil {
			pool = x509.NewCertPool()
		}
		pool.AppendCertsFromPEM(caCert)
		k8sHTTPClient.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool
	}

	slog.Info("k8s client: using in-cluster config", "host", k8sHost)
	return true
}

func initK8sFromKubeconfig() bool {
	out, err := exec.Command("kubectl", "config", "view", "--minify", "--flatten", "--raw", "-o", "json").Output()
	if err != nil {
		out, err = exec.Command("oc", "config", "view", "--minify", "--flatten", "--raw", "-o", "json").Output()
		if err != nil {
			return false
		}
	}

	var kc struct {
		Clusters []struct {
			Cluster struct {
				Server                   string `json:"server"`
				CertificateAuthorityData string `json:"certificate-authority-data"`
			} `json:"cluster"`
		} `json:"clusters"`
		Users []struct {
			User struct {
				Token string `json:"token"`
			} `json:"user"`
		} `json:"users"`
	}
	if err := json.Unmarshal(out, &kc); err != nil {
		slog.Error("k8s client: failed to parse kubeconfig", "error", err)
		return false
	}

	if len(kc.Clusters) == 0 || kc.Clusters[0].Cluster.Server == "" {
		return false
	}
	if len(kc.Users) == 0 || kc.Users[0].User.Token == "" {
		slog.Warn("k8s client: kubeconfig has no token (client cert auth not supported)")
		return false
	}

	k8sHost = kc.Clusters[0].Cluster.Server
	k8sToken = kc.Users[0].User.Token

	tlsConfig := &tls.Config{}
	if caData := kc.Clusters[0].Cluster.CertificateAuthorityData; caData != "" {
		caCert, err := base64.StdEncoding.DecodeString(caData)
		if err == nil {
			pool, _ := x509.SystemCertPool()
			if pool == nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM(caCert)
			tlsConfig.RootCAs = pool
		}
	}

	k8sHTTPClient = &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfig},
	}

	slog.Info("k8s client: using kubeconfig", "host", k8sHost)
	return true
}

func InitKueueSync() {
	if !KueueSyncEnabled {
		slog.Info("kueue sync disabled")
		return
	}
	if k8sHost == "" || k8sToken == "" {
		slog.Info("kueue sync: no k8s client available, disabling")
		return
	}

	slog.Info("kueue sync: enabled", "interval_seconds", KueueSyncInterval, "booking_days", KueueBookingDays)
	go kueueSyncLoop()
}

func kueueSyncLoop() {
	time.Sleep(5 * time.Second)
	for {
		if err := kueueSync(); err != nil {
			slog.Error("kueue sync error", "error", err)
		}
		time.Sleep(time.Duration(KueueSyncInterval) * time.Second)
	}
}

func kueueSync() error {
	defer func() {
		if !externalAttempted.Swap(true) {
			TriggerSyncReservations() // the Cohort waited for this attempt
		}
	}()
	queues, err := listLocalQueues()
	if err != nil {
		return fmt.Errorf("listing local queues: %w", err)
	}

	aggregated := map[nsType]int{}
	nsCache := map[string]string{}
	owner := func(ns string) string {
		if user, ok := nsCache[ns]; ok {
			return user
		}
		user, err := getNamespaceRequester(ns)
		if err != nil {
			slog.Warn("kueue sync: cannot get requester for namespace", "namespace", ns, "error", err)
			user = ns
		}
		nsCache[ns] = user
		return user
	}

	for _, q := range queues.Items {
		if q.Status.ReservingWorkloads == 0 && q.Status.AdmittedWorkloads == 0 {
			continue
		}

		flavors := q.Status.FlavorsReservation
		if len(flavors) == 0 {
			flavors = q.Status.FlavorsUsage
		}
		if len(flavors) == 0 {
			flavors = q.Status.FlavorUsage
		}

		for _, flavor := range flavors {
			for _, res := range flavor.Resources {
				count := parseResourceCount(res.Total)
				if count <= 0 {
					continue
				}
				spec, ok := database.GPUSpecFor(flavor.Name, res.Name)
				if !ok {
					continue
				}

				aggregated[nsType{q.Metadata.Namespace, spec.Type}] += count
			}
		}
	}

	usages := []resourceUsage{}
	for key, count := range aggregated {
		usages = append(usages, resourceUsage{
			Namespace: key.ns,
			User:      owner(key.ns),
			Resource:  key.typ,
			Count:     count,
		})
	}

	// GPUs in use outside Kueue. When they cannot be counted, the last
	// published count stays (rows and Cohort); before any count, the
	// existing external rows are left alone.
	if counted, ok := countExternalGPUs(aggregated); ok {
		published := counted
		if external.last != nil {
			// The lower of the last two counts: a LocalQueue status that
			// lags its pods, or a pod list racing a workload start, shows
			// for one count only.
			published = map[nsType]int{}
			for key, n := range counted {
				if m := min(n, external.last[key]); m > 0 {
					published[key] = m
				}
			}
		}
		external.last, external.published = counted, published
		totals := map[string]int{}
		for key, n := range published {
			totals[key.typ] += n
		}
		if old := externalUsage.Swap(&totals); old == nil || !maps.Equal(*old, totals) {
			TriggerSyncReservations() // the Cohort quota depends on it
		}
	}
	for key, n := range external.published {
		usages = append(usages, resourceUsage{Namespace: key.ns, User: owner(key.ns), Resource: key.typ, Count: n, Source: database.SourceExternal})
	}

	// Without discovery nothing can ever be counted: let the old rows go.
	return syncRows(usages, getBookingDates(), external.published == nil && DiscoveryEnabled)
}

// countExternalGPUs counts, per namespace and type, the GPUs requested by the
// pods on the GPU nodes beyond the namespace's Kueue usage (kueueUsage). No
// pod label marks Kueue-managed pods across all job integrations and Kueue
// versions, so the LocalQueue usage is subtracted instead. ok is false when
// the pods could not be listed or no discovery is applied yet.
func countExternalGPUs(kueueUsage map[nsType]int) (counts map[nsType]int, ok bool) {
	nodeFlavors := lastNodeFlavors.Load()
	if nodeFlavors == nil {
		return nil, false
	}
	requested, err := podGPURequests(*nodeFlavors)
	if err != nil {
		slog.Warn("kueue sync: cannot list pods on the GPU nodes; keeping the last count of GPUs in use outside Kueue", "error", err)
		return nil, false
	}
	counts = map[nsType]int{}
	for key, n := range requested {
		if n -= kueueUsage[key]; n > 0 {
			counts[key] = n
		}
	}
	return counts, true
}

// k8sPod holds the fields of a pod the external GPU detection reads.
type k8sPod struct {
	Metadata struct {
		Namespace         string `json:"namespace"`
		DeletionTimestamp string `json:"deletionTimestamp"`
	} `json:"metadata"`
	Spec struct {
		NodeName       string         `json:"nodeName"`
		Containers     []k8sContainer `json:"containers"`
		InitContainers []k8sContainer `json:"initContainers"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

type k8sContainer struct {
	RestartPolicy string `json:"restartPolicy"`
	Resources     struct {
		Requests map[string]string `json:"requests"`
		Limits   map[string]string `json:"limits"`
	} `json:"resources"`
}

// request is the container's request of an extended resource (requests and
// limits are equal for those; the limit stands in when no request is set).
func (c k8sContainer) request(resource string) int {
	if v, ok := c.Resources.Requests[resource]; ok {
		return parseResourceCount(v)
	}
	return parseResourceCount(c.Resources.Limits[resource])
}

// podRequest is the pod's effective request of a resource, as the scheduler
// counts it: the containers plus the sidecars (restartable init
// containers), or the largest init container with the sidecars started
// before it, whichever is more.
func podRequest(p k8sPod, resource string) int {
	sum := 0
	for _, c := range p.Spec.Containers {
		sum += c.request(resource)
	}
	sidecars, initMax := 0, 0
	for _, c := range p.Spec.InitContainers {
		if c.RestartPolicy == "Always" {
			sidecars += c.request(resource)
			continue
		}
		initMax = max(initMax, sidecars+c.request(resource))
	}
	return max(sum+sidecars, initMax)
}

// podGPURequests sums, per namespace and bookable type, the GPUs requested by
// the non-terminated pods on the GPU nodes of the last discovery
// (nodeFlavors: node -> flavor), Kueue-managed or not. Pods are listed node
// by node: GPU nodes are few, the cluster's pods may be many.
func podGPURequests(nodeFlavors map[string]string) (map[nsType]int, error) {
	resources := database.GetGPUConfig().KubeResources()
	out := map[nsType]int{}
	for node, flavor := range nodeFlavors {
		selector := url.QueryEscape("spec.nodeName=" + node + ",status.phase!=Succeeded,status.phase!=Failed")
		next := ""
		for {
			path := "/api/v1/pods?limit=500&fieldSelector=" + selector
			if next != "" {
				path += "&continue=" + url.QueryEscape(next)
			} else {
				// Served from the watch cache: no etcd scan per node and sync.
				path += "&resourceVersion=0"
			}
			body, err := K8sGet(path)
			if err != nil {
				return nil, err
			}
			var list struct {
				Metadata struct {
					Continue string `json:"continue"`
				} `json:"metadata"`
				Items []k8sPod `json:"items"`
			}
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("parsing pod list: %w", err)
			}
			for _, p := range list.Items {
				// Terminating pods are skipped: Kueue releases a preempted
				// workload's quota at once, while its pods take a grace
				// period to stop.
				if p.Spec.NodeName != node || p.Metadata.DeletionTimestamp != "" || p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
					continue
				}
				for _, r := range resources {
					n := podRequest(p, r)
					if n <= 0 {
						continue
					}
					if spec, ok := database.GPUSpecFor(flavor, r); ok {
						out[nsType{p.Metadata.Namespace, spec.Type}] += n
					}
				}
			}
			if list.Metadata.Continue == "" {
				break
			}
			next = list.Metadata.Continue
		}
	}
	return out, nil
}

func listLocalQueues() (*k8sLocalQueueList, error) {
	body, err := K8sGet("/apis/kueue.x-k8s.io/v1beta1/localqueues")
	if err != nil {
		return nil, err
	}
	var list k8sLocalQueueList
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("parsing local queue list: %w", err)
	}
	return &list, nil
}

func getNamespaceRequester(ns string) (string, error) {
	body, err := K8sGet("/api/v1/namespaces/" + ns)
	if err != nil {
		return "", err
	}
	var namespace k8sNamespace
	if err := json.Unmarshal(body, &namespace); err != nil {
		return "", fmt.Errorf("parsing namespace: %w", err)
	}
	return namespaceOwner(ns, namespace.Metadata), nil
}

// namespaceOwner picks the display owner of a namespace: the plugin's owner
// label, then the requester OpenShift records on self-provisioned projects,
// then the namespace name.
func namespaceOwner(ns string, meta k8sNamespaceMetadata) string {
	if owner := labelValue(meta.Labels, labelOwner); owner != "" {
		return owner
	}
	if requester := meta.Annotations["openshift.io/requester"]; requester != "" {
		return requester
	}
	return ns
}

func K8sGet(path string) ([]byte, error) {
	req, err := http.NewRequest("GET", k8sHost+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+k8sToken)
	req.Header.Set("Accept", "application/json")

	resp, err := k8sHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("k8s API request %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading k8s API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("k8s API %s returned %d: %s", path, resp.StatusCode, string(body))
	}

	return body, nil
}

func parseResourceCount(total string) int {
	total = strings.TrimSpace(total)
	if total == "" || total == "0" {
		return 0
	}
	var count int
	if _, err := fmt.Sscanf(total, "%d", &count); err == nil {
		if fmt.Sprintf("%d", count) == total {
			return count
		}
	}
	return 0
}

func getBookingDates() []string {
	today := time.Now().UTC()
	var days int
	if KueueBookingDays > 0 {
		days = KueueBookingDays
	} else {
		weekday := int(today.Weekday())
		if weekday == 0 {
			days = 7
		} else {
			days = 7 - weekday
		}
	}

	dates := []string{}
	for i := 0; i <= days; i++ {
		d := today.AddDate(0, 0, i)
		dates = append(dates, d.Format("2006-01-02"))
	}
	return dates
}

// syncBookings writes the sync's rows on the given dates: consumed rows for
// Kueue usage, external rows for GPUs in use outside Kueue.
func syncBookings(usages []resourceUsage, dates []string) error {
	return syncRows(usages, dates, false)
}

// syncRows writes the rows of syncBookings. Reserved rows are never moved.
// External rows go first, on units free of reservations (free ones before
// those of consumed rows, the same unit on every date when one is free on
// all); consumed rows then take the units left. keepExternal leaves the
// existing external rows as they are (their count is unknown), and usages
// then hold none.
func syncRows(usages []resourceUsage, dates []string, keepExternal bool) error {
	db := database.DB()

	type bookingKey struct {
		resource  string
		slotIndex int
		date      string
		slotType  string
		source    string
		desc      string // external rows: the namespace of the pods
	}
	desired := map[string]bookingKey{}
	desiredMeta := map[string]string{}

	type resGroup struct {
		usages []resourceUsage
	}
	byResource := map[string]*resGroup{}
	for _, u := range usages {
		g, ok := byResource[u.Resource]
		if !ok {
			g = &resGroup{}
			byResource[u.Resource] = g
		}
		g.usages = append(g.usages, u)
	}

	for resource, group := range byResource {
		maxSlots := 0
		if spec, ok := database.GPUSpecByType(resource); ok {
			maxSlots = spec.Count
		}

		sort.Slice(group.usages, func(i, j int) bool {
			return group.usages[i].Namespace < group.usages[j].Namespace
		})

		// Build set of slots occupied by reserved bookings (per date) and count
		// per user, and the slots consumed rows hold now.
		reservedSlots := map[string]map[int]bool{}      // date -> set of slot indices
		reservedSlotUser := map[string]map[int]string{} // date -> slot index -> normalised user
		userReserved := map[string]map[string]int{}     // date -> normalised user -> count of reserved slots
		consumedHeld := map[string]map[int]bool{}       // date -> slots of current consumed rows
		// Slots taken by this sync's rows (and kept external rows), per date.
		consumedSlots := map[string]map[int]bool{}
		for _, date := range dates {
			reserved := map[int]bool{}
			slotUser := map[int]string{}
			perUser := map[string]int{}
			held := map[int]bool{}
			consumedSlots[date] = map[int]bool{}
			rows, err := db.Query(
				"SELECT slot_index, user, source FROM bookings WHERE resource = ? AND date = ? AND source IN (?, ?, ?)",
				resource, date, database.SourceReserved, database.SourceConsumed, database.SourceExternal,
			)
			if err == nil {
				for rows.Next() {
					var idx int
					var u, src string
					if rows.Scan(&idx, &u, &src) != nil {
						continue
					}
					switch src {
					case database.SourceConsumed:
						held[idx] = true
						continue
					case database.SourceExternal:
						if keepExternal {
							consumedSlots[date][idx] = true
						}
						continue
					}
					reserved[idx] = true
					slotUser[idx] = normalizeUser(u)
					perUser[normalizeUser(u)]++
				}
				rows.Close()
			}
			reservedSlots[date] = reserved
			reservedSlotUser[date] = slotUser
			userReserved[date] = perUser
			consumedHeld[date] = held
		}

		// pickSlot returns a unit free of reservations and of this sync's rows
		// on all the dates, preferring one no consumed row holds; -1 if none.
		pickSlot := func(ds []string) int {
			for _, takeHeld := range []bool{false, true} {
				for slot := 0; slot < maxSlots; slot++ {
					ok, held := true, false
					for _, d := range ds {
						if reservedSlots[d][slot] || consumedSlots[d][slot] {
							ok = false
							break
						}
						held = held || consumedHeld[d][slot]
					}
					if ok && held == takeHeld {
						return slot
					}
				}
			}
			return -1
		}

		// External usage first: a pod outside Kueue holds its GPU whatever is
		// booked. Units a reservation holds stay with it (over-commit: only
		// logged).
		for _, u := range group.usages {
			if u.Source != database.SourceExternal {
				continue
			}
			take := func(slot int, date string) {
				consumedSlots[date][slot] = true
				id := syncBookingID(database.SourceExternal, u.Namespace, u.Resource, slot, date)
				desired[id] = bookingKey{u.Resource, slot, date, database.SlotTypeFull, database.SourceExternal, u.Namespace}
				desiredMeta[id] = u.User
			}
			overCommit := false
			for i := 0; i < u.Count; i++ {
				if slot := pickSlot(dates); slot >= 0 {
					for _, date := range dates {
						take(slot, date)
					}
					continue
				}
				for _, date := range dates {
					if slot := pickSlot([]string{date}); slot >= 0 {
						take(slot, date)
					} else {
						overCommit = true
					}
				}
			}
			if overCommit {
				warnOnce("kueue sync: GPUs in use outside Kueue overlap reservations (over-commit); the excess is not shown",
					"resource", u.Resource, "namespace", u.Namespace)
			}
		}

		// Assign consumed bookings to first available slot, skipping units already covered by reservations
		for _, u := range group.usages {
			if u.Source == database.SourceExternal {
				continue
			}
			for i := 0; i < u.Count; i++ {
				normalUser := normalizeUser(u.User)

				// Determine which dates are covered vs uncovered by reservations.
				var coveredDates, uncoveredDates []string
				for _, date := range dates {
					if userReserved[date][normalUser] > 0 {
						coveredDates = append(coveredDates, date)
					} else {
						uncoveredDates = append(uncoveredDates, date)
					}
				}

				// Fully covered: reservation accounts for this unit on every date
				if len(uncoveredDates) == 0 {
					for _, date := range coveredDates {
						userReserved[date][normalUser]--
					}
					continue
				}

				// Find a slot that is not already taken on any date and not
				// reserved on the uncovered dates (where the consumed booking
				// will actually be written).
				slotIdx := -1
				for candidate := 0; maxSlots == 0 || candidate < maxSlots; candidate++ {
					free := true
					for _, date := range dates {
						if consumedSlots[date][candidate] {
							free = false
							break
						}
					}
					if !free {
						continue
					}
					for _, date := range uncoveredDates {
						if reservedSlots[date][candidate] {
							free = false
							break
						}
					}
					if free {
						slotIdx = candidate
						break
					}
				}
				if slotIdx < 0 {
					warnOnce("kueue sync: no free slot within resource limit, skipping",
						"resource", u.Resource, "user", u.User, "maxSlots", maxSlots)
					continue
				}

				// Decrement reservation credits on covered dates
				for _, date := range coveredDates {
					userReserved[date][normalUser]--
				}

				// Mark slot occupied on all dates, create bookings only on uncovered dates
				for _, date := range dates {
					consumedSlots[date][slotIdx] = true
				}
				for _, date := range uncoveredDates {
					id := syncBookingID(database.SourceConsumed, u.Namespace, u.Resource, slotIdx, date)
					desired[id] = bookingKey{u.Resource, slotIdx, date, database.SlotTypeFull, database.SourceConsumed, ""}
					desiredMeta[id] = u.User
				}
			}
		}
	}

	rows, err := db.Query("SELECT id, date, source FROM bookings WHERE source IN (?, ?)", database.SourceConsumed, database.SourceExternal)
	if err != nil {
		return fmt.Errorf("querying kueue bookings: %w", err)
	}
	defer rows.Close()

	existing := map[string]bool{}
	toRemove := []string{}

	today := time.Now().UTC().Format("2006-01-02")
	for rows.Next() {
		var id, date, source string
		if err := rows.Scan(&id, &date, &source); err != nil {
			continue
		}
		existing[id] = true
		if keepExternal && source == database.SourceExternal {
			continue
		}
		if _, want := desired[id]; !want && date >= today {
			toRemove = append(toRemove, id)
		}
	}
	if err := rows.Err(); err != nil {
		slog.Error("kueue sync: error iterating existing bookings", "error", err)
	}

	for _, id := range toRemove {
		db.Exec("DELETE FROM bookings WHERE id = ? AND source IN (?, ?)", id, database.SourceConsumed, database.SourceExternal)
	}
	if len(toRemove) > 0 {
		slog.Info("kueue sync: removed stale bookings", "count", len(toRemove))
	}

	added := 0
	skipped := 0
	for id, key := range desired {
		if existing[id] {
			continue
		}

		user := desiredMeta[id]
		createdAt := time.Now().UTC().Format(time.RFC3339)

		// Check if a reserved booking occupies this slot
		var reservedUser string
		err := db.QueryRow(
			"SELECT user FROM bookings WHERE resource = ? AND slot_index = ? AND date = ? AND slot_type IN (?, ?) AND source = ?",
			key.resource, key.slotIndex, key.date, database.SlotTypeFull, key.slotType, database.SourceReserved,
		).Scan(&reservedUser)
		if err == nil {
			skipped++
			continue
		}

		_, err = db.Exec(
			"INSERT OR IGNORE INTO bookings (id, user, email, resource, slot_index, date, slot_type, created_at, source, description, start_hour, end_hour, utc_offset) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, 0, 24, 0)",
			id, user, key.resource, key.slotIndex, key.date, key.slotType, createdAt, key.source, key.desc,
		)
		if err != nil {
			slog.Error("kueue sync: failed to insert booking", "bookingId", id, "error", err)
			continue
		}
		added++
	}

	if added > 0 || len(toRemove) > 0 {
		slog.Info("kueue sync: reconciled", "added", added, "removed", len(toRemove), "skipped", skipped, "total_desired", len(desired))
	}

	return nil
}

// PreemptedWorkload represents a Kueue Workload that has been preempted.
type PreemptedWorkload struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Owner     string `json:"owner"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// ListPreemptedWorkloads queries the Kueue Workloads API and returns any
// workloads that have a Preempted or Evicted (reason=Preempted) condition.
func ListPreemptedWorkloads() ([]PreemptedWorkload, error) {
	if k8sHost == "" || k8sToken == "" {
		return nil, nil
	}

	body, err := K8sGet("/apis/kueue.x-k8s.io/v1beta1/workloads")
	if err != nil {
		return nil, fmt.Errorf("listing workloads: %w", err)
	}

	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Spec struct {
				PodSets []struct {
					Template struct {
						Spec struct {
							ServiceAccountName string `json:"serviceAccountName"`
						} `json:"spec"`
					} `json:"template"`
				} `json:"podSets"`
			} `json:"spec"`
			Status struct {
				Conditions []struct {
					Type               string `json:"type"`
					Status             string `json:"status"`
					Reason             string `json:"reason"`
					Message            string `json:"message"`
					LastTransitionTime string `json:"lastTransitionTime"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("parsing workload list: %w", err)
	}

	var result []PreemptedWorkload
	for _, item := range list.Items {
		for _, cond := range item.Status.Conditions {
			matched := false
			switch {
			case cond.Status == "True" && (cond.Type == "Preempted" || (cond.Type == "Evicted" && cond.Reason == "Preempted")):
				matched = true
			case cond.Status == "False" && cond.Type == "QuotaReserved" && cond.Reason == "Pending":
				matched = true
			}
			if !matched {
				continue
			}

			owner := item.Metadata.Namespace
			if user, err := getNamespaceRequester(item.Metadata.Namespace); err == nil && user != "" {
				owner = user
			}

			result = append(result, PreemptedWorkload{
				Name:      item.Metadata.Name,
				Namespace: item.Metadata.Namespace,
				Owner:     owner,
				Reason:    cond.Reason,
				Message:   cond.Message,
				Timestamp: cond.LastTransitionTime,
			})
			break
		}
	}

	return result, nil
}

func normalizeUser(u string) string {
	if i := strings.Index(u, "@"); i >= 0 {
		return u[:i]
	}
	return u
}

// syncBookingID names a row of the kueue sync: "kueue_<ns>_<type>_s<slot>_<date>"
// for consumed rows, "external_..." for external ones. The type is kept whole
// ("/" becomes "~"), and "_" appears in no namespace or type, so IDs of
// different rows never collide.
func syncBookingID(source, namespace, resource string, slotIndex int, date string) string {
	prefix := "kueue"
	if source == database.SourceExternal {
		prefix = "external"
	}
	// ponytail: other characters (only possible in a static config's own
	// `type`) map to "-" and could collide; such types are not expected.
	typ := strings.Map(func(r rune) rune {
		switch {
		case r == '/':
			return '~'
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			return r
		}
		return '-'
	}, strings.ToLower(resource))
	return fmt.Sprintf("%s_%s_%s_s%d_%s", prefix, namespace, typ, slotIndex, date)
}

// legacySyncBookingID matches the sync row IDs of earlier releases:
// "kueue-<ns>-<resource>-s<slot>-<date>", with no "-" in the resource.
var legacySyncBookingID = regexp.MustCompile(`^kueue-(.+)-[a-z0-9]+-s\d+-\d{4}-\d{2}-\d{2}$`)

// SyncBookingNamespace returns the namespace in the ID of a kueue sync row, or
// "" when the ID is not one.
func SyncBookingNamespace(id string) string {
	if parts := strings.SplitN(id, "_", 3); len(parts) == 3 {
		return parts[1]
	}
	if m := legacySyncBookingID.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}
