package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	_ "github.com/mattn/go-sqlite3"
)

type Booking struct {
	ID          string  `json:"id"`
	User        string  `json:"user"`
	Email       string  `json:"email"`
	Resource    string  `json:"resource"`
	SlotIndex   int     `json:"slotIndex"`
	Date        string  `json:"date"`
	SlotType    string  `json:"slotType"`
	CreatedAt   string  `json:"createdAt"`
	Source      string  `json:"source"`
	Description string  `json:"description"`
	StartHour   int     `json:"startHour"`
	EndHour     int     `json:"endHour"`
	UtcOffset   float64 `json:"utcOffset"`
	BookingType string  `json:"booking_type"`
}

// GPUResourceSpec is one bookable GPU type: a Kubernetes extended resource
// (Resource) on the nodes of one Kueue ResourceFlavor (Flavor). Type is its
// bookable key, stored in bookings.resource: "<model>/<resource>" (discovery:
// the sanitized GPU product; static config: the flavor, unless the config
// sets an explicit `type`).
type GPUResourceSpec struct {
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Resource      string  `json:"resource"`
	Flavor        string  `json:"flavor"`
	Count         int     `json:"count"`
	Share         float64 `json:"share"` // share of one unit within its flavor
	GPUEquivalent float64 `json:"gpuEquivalent"`
	// MemoryGB is the GPU memory of one unit, shown in the UI. 0 (omitted from
	// JSON) when unknown: no node label yet, or a static config without it.
	MemoryGB int `json:"memoryGB,omitempty"`
}

// FlavorCapacity is the CPU (cores) and memory (Gi) of one flavor's nodes.
type FlavorCapacity struct {
	CPU    int `json:"cpu"`
	Memory int `json:"memory"`
}

type GPUConfig struct {
	Resources   []GPUResourceSpec
	TotalCPU    int
	TotalMemory int
	FlavorName  string
	// FlavorTotals holds the CPU/memory of each flavor's nodes (from
	// discovery). Flavors missing from it share TotalCPU/TotalMemory evenly.
	FlavorTotals map[string]FlavorCapacity
	// Provisional marks a config discovered while some GPU node had no known
	// model: booking keys are not migrated from it (the migration is one-way).
	Provisional bool
}

var gpuConfig atomic.Pointer[GPUConfig]

func init() {
	SetGPUConfig(&GPUConfig{
		Resources: []GPUResourceSpec{
			{Name: "Full GPU", Type: "nvidia.com/gpu", Count: 8, Share: 1.0, GPUEquivalent: 1.0},
		},
		TotalCPU:    64,
		TotalMemory: 256,
	})
}

func GetGPUConfig() *GPUConfig {
	return gpuConfig.Load()
}

// SetGPUConfig stores a copy of cfg with its specs normalized
// (NormalizeSpecs) and moves bookings still on bare resource keys to the new
// keys (migrateBookingKeys).
func SetGPUConfig(cfg *GPUConfig) {
	c := *cfg
	c.Resources = NormalizeSpecs(cfg.Resources, defaultFlavor(cfg.FlavorName))
	gpuConfig.Store(&c)
	DBMu.Lock()
	defer DBMu.Unlock()
	if db != nil {
		migrateBookingKeys(&c)
	}
}

func defaultFlavor(name string) string {
	if name != "" {
		return name
	}
	return "h200"
}

// FlavorName is the default ResourceFlavor: the one of specs that name none.
func FlavorName() string {
	return defaultFlavor(gpuConfig.Load().FlavorName)
}

// NormalizeSpecs returns a copy of specs with Resource defaulting to Type
// (configs written before Resource existed), Flavor defaulting to
// defaultFlavor, and an empty Type set to "<flavor>/<resource>".
func NormalizeSpecs(specs []GPUResourceSpec, defaultFlavor string) []GPUResourceSpec {
	out := make([]GPUResourceSpec, len(specs))
	for i, s := range specs {
		if s.Resource == "" {
			s.Resource = s.Type
		}
		if s.Flavor == "" {
			s.Flavor = defaultFlavor
		}
		if s.Type == "" {
			s.Type = s.Flavor + "/" + s.Resource
		}
		out[i] = s
	}
	return out
}

// lastAmbiguous is the last logged list of bare booking keys that several
// specs share (logged once per change).
var lastAmbiguous string

// migrateBookingKeys rewrites bookings stored under a bare resource key
// ("nvidia.com/gpu", the keys of earlier releases) to the key of the only
// spec with that resource. Keys several specs share (a cluster that now has
// several GPU models) are left alone: they reserve nothing. Idempotent. The
// caller holds DBMu (OpenDB: its callers, Init at startup or the admin import).
func migrateBookingKeys(cfg *GPUConfig) {
	if cfg.Provisional {
		return
	}
	specs := map[string][]GPUResourceSpec{}
	for _, s := range cfg.Resources {
		specs[s.Resource] = append(specs[s.Resource], s)
	}
	var ambiguous []string
	for r, list := range specs {
		// Legacy keys: the bare resource (earlier releases) and the key of a
		// cluster discovered without product labels ("gpu/<resource>").
		for _, from := range []string{r, "gpu/" + r} {
			if len(list) > 1 {
				var n int
				if db.QueryRow("SELECT COUNT(*) FROM bookings WHERE resource = ?", from).Scan(&n) == nil && n > 0 {
					ambiguous = append(ambiguous, fmt.Sprintf("%s (%d)", from, n))
				}
				continue
			}
			if list[0].Type == from {
				continue
			}
			// OR IGNORE: a row whose slot is already booked under the new key stays.
			res, err := db.Exec("UPDATE OR IGNORE bookings SET resource = ? WHERE resource = ?", list[0].Type, from)
			if err != nil {
				slog.Error("booking key migration failed", "from", from, "to", list[0].Type, "error", err)
				continue
			}
			if n, _ := res.RowsAffected(); n > 0 {
				slog.Info("booking key migration: rewrote bookings", "from", from, "to", list[0].Type, "rows", n)
			}
		}
	}
	sort.Strings(ambiguous)
	if gap := strings.Join(ambiguous, ", "); gap != lastAmbiguous {
		lastAmbiguous = gap
		if gap != "" {
			slog.Warn("booking key migration: bookings made before the cluster had several GPU models cannot be mapped to a model; their namespaces' queues are kept until they expire, then they reserve nothing until rebooked",
				"resources_and_rows", gap)
		}
	}
}

// Flavors returns the distinct flavors of the specs, in spec order.
func (c *GPUConfig) Flavors() []string {
	return c.distinct(func(s GPUResourceSpec) string { return s.Flavor })
}

// KubeResources returns the distinct Kubernetes GPU resources of the specs,
// in spec order.
func (c *GPUConfig) KubeResources() []string {
	return c.distinct(func(s GPUResourceSpec) string { return s.Resource })
}

func (c *GPUConfig) distinct(key func(GPUResourceSpec) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range c.Resources {
		if k := key(s); !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// FlavorCapacity returns the CPU (cores) and memory (Gi) of a flavor's nodes.
// ponytail: a static config has only cluster totals, split evenly between its
// flavors; add per-flavor totals to the static config if uneven pools need it.
func (c *GPUConfig) FlavorCapacity(flavor string) (cpu, memGi int) {
	if t, ok := c.FlavorTotals[flavor]; ok {
		return t.CPU, t.Memory
	}
	n := len(c.Flavors())
	if n == 0 {
		n = 1
	}
	return c.TotalCPU / n, c.TotalMemory / n
}

const (
	// Booking sources
	SourceReserved = "reserved"
	SourceConsumed = "consumed" // Kueue usage, written by the kueue sync; a reservation can override it
	SourceExternal = "external" // GPUs held by pods Kueue does not manage, written by the kueue sync; not bookable

	// Slot types
	SlotTypeFull = "full"

	// Booking types: "user" = booked by a logged-in user, "system" = admin-created
	// booking for a namespace (e.g. shared model-serving capacity). For system
	// bookings the `user` column holds the target namespace and `email` holds
	// the creating admin's username.
	BookingTypeUser   = "user"
	BookingTypeSystem = "system"
)

type Config struct {
	Resources         []GPUResourceSpec `json:"resources"`
	BookingWindowDays int               `json:"bookingWindowDays"`
	TotalCPU          int               `json:"totalCpu"`
	TotalMemory       int               `json:"totalMemory"`
}

func IsGPUResource(name string) bool {
	for _, spec := range gpuConfig.Load().Resources {
		if spec.Type == name {
			return true
		}
	}
	return false
}

func GPUSpecByType(resType string) (GPUResourceSpec, bool) {
	for _, spec := range gpuConfig.Load().Resources {
		if spec.Type == resType {
			return spec, true
		}
	}
	return GPUResourceSpec{}, false
}

// GPUSpecFor returns the spec of a Kubernetes resource on a flavor (as Kueue
// reports usage). When the flavor matches no spec but only one spec has the
// resource, that spec is returned: single-model clusters count usage on any
// flavor, as before flavors were tracked.
func GPUSpecFor(flavor, resource string) (GPUResourceSpec, bool) {
	var only []GPUResourceSpec
	for _, spec := range gpuConfig.Load().Resources {
		if spec.Resource != resource {
			continue
		}
		if spec.Flavor == flavor {
			return spec, true
		}
		only = append(only, spec)
	}
	if len(only) == 1 {
		return only[0], true
	}
	return GPUResourceSpec{}, false
}

var (
	db         *sql.DB
	DBMu       sync.Mutex
	DBFilePath string
)

func DB() *sql.DB {
	return db
}

func Init(dbPath string) error {
	DBFilePath = dbPath

	// Ensure parent directory exists
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating db directory: %w", err)
	}

	return OpenDB(dbPath)
}

func OpenDB(dbPath string) error {
	var err error
	db, err = sql.Open("sqlite3", dbPath+"?_journal_mode=WAL")
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS bookings (
			id TEXT PRIMARY KEY,
			user TEXT NOT NULL,
			email TEXT NOT NULL DEFAULT '',
			resource TEXT NOT NULL,
			slot_index INTEGER NOT NULL,
			date TEXT NOT NULL,
			slot_type TEXT NOT NULL,
			created_at TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT 'reserved',
			description TEXT NOT NULL DEFAULT '',
			start_hour INTEGER NOT NULL DEFAULT 0,
			end_hour INTEGER NOT NULL DEFAULT 24,
			utc_offset REAL NOT NULL DEFAULT 0,
			booking_type TEXT NOT NULL DEFAULT 'user',
			UNIQUE(resource, slot_index, date, slot_type)
		)
	`)
	if err != nil {
		return fmt.Errorf("creating table: %w", err)
	}

	_, err = db.Exec("CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)")
	if err != nil {
		return fmt.Errorf("creating settings table: %w", err)
	}

	// Indexes for query performance
	db.Exec("CREATE INDEX IF NOT EXISTS idx_bookings_date ON bookings(date)")
	db.Exec("CREATE INDEX IF NOT EXISTS idx_bookings_resource_date ON bookings(resource, date)")
	db.Exec("CREATE INDEX IF NOT EXISTS idx_bookings_source ON bookings(source)")

	// Migrations: add columns if missing (existing databases)
	db.Exec("ALTER TABLE bookings ADD COLUMN source TEXT NOT NULL DEFAULT 'reserved'")
	db.Exec("ALTER TABLE bookings ADD COLUMN description TEXT NOT NULL DEFAULT ''")
	db.Exec("ALTER TABLE bookings ADD COLUMN start_hour INTEGER NOT NULL DEFAULT 0")
	db.Exec("ALTER TABLE bookings ADD COLUMN end_hour INTEGER NOT NULL DEFAULT 24")
	db.Exec("ALTER TABLE bookings ADD COLUMN utc_offset REAL NOT NULL DEFAULT 0")
	db.Exec("ALTER TABLE bookings ADD COLUMN booking_type TEXT NOT NULL DEFAULT 'user'")

	migrateBookingKeys(gpuConfig.Load())

	return nil
}

func Close() {
	if db != nil {
		db.Close()
	}
}

func GetConfig(bookingWindowDays int) Config {
	cfg := gpuConfig.Load()
	return Config{
		Resources:         cfg.Resources,
		BookingWindowDays: bookingWindowDays,
		TotalCPU:          cfg.TotalCPU,
		TotalMemory:       cfg.TotalMemory,
	}
}

type gpuConfigFile struct {
	Resources   []GPUResourceSpec `json:"resources"`
	TotalCPU    int               `json:"totalCpu"`
	TotalMemory int               `json:"totalMemory"`
	FlavorName  string            `json:"flavorName"`
}

func LoadConfigFromFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading gpu config: %w", err)
	}
	var fileCfg gpuConfigFile
	if err := json.Unmarshal(data, &fileCfg); err != nil {
		return fmt.Errorf("parsing gpu config: %w", err)
	}
	current := gpuConfig.Load()
	updated := &GPUConfig{
		Resources:    current.Resources,
		TotalCPU:     current.TotalCPU,
		TotalMemory:  current.TotalMemory,
		FlavorName:   current.FlavorName,
		FlavorTotals: current.FlavorTotals,
	}
	if len(fileCfg.Resources) > 0 {
		updated.Resources = fileCfg.Resources
	}
	if fileCfg.TotalCPU > 0 {
		updated.TotalCPU = fileCfg.TotalCPU
	}
	if fileCfg.TotalMemory > 0 {
		updated.TotalMemory = fileCfg.TotalMemory
	}
	if fileCfg.FlavorName != "" {
		updated.FlavorName = fileCfg.FlavorName
	}
	for _, r := range fileCfg.Resources {
		if r.Type == "" && r.Resource == "" {
			return fmt.Errorf("gpu config: resource %q has neither type nor resource", r.Name)
		}
	}
	seen := map[string]bool{}
	for _, r := range NormalizeSpecs(updated.Resources, defaultFlavor(updated.FlavorName)) {
		if seen[r.Type] {
			return fmt.Errorf("gpu config: two resources have the key %q; give each GPU model its own flavor (or type)", r.Type)
		}
		seen[r.Type] = true
	}
	SetGPUConfig(updated)
	return nil
}

// Privacy holds the admin toggles that hide names and descriptions from
// non-admins.
type Privacy struct {
	HideNamespaces   bool `json:"hideNamespaces"`
	HideUsers        bool `json:"hideUsers"`
	HideDescriptions bool `json:"hideDescriptions"`
}

// settings keys of the Privacy toggles. An absent key means visible; any
// stored value but "false" means hidden.
const (
	settingHideNamespaces   = "hide_namespaces"
	settingHideUsers        = "hide_users"
	settingHideDescriptions = "hide_descriptions"
)

// GetPrivacy reads the privacy toggles.
func GetPrivacy(ctx context.Context) (Privacy, error) {
	var p Privacy
	rows, err := db.QueryContext(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return p, err
		}
		hide := value != "false"
		switch key {
		case settingHideNamespaces:
			p.HideNamespaces = hide
		case settingHideUsers:
			p.HideUsers = hide
		case settingHideDescriptions:
			p.HideDescriptions = hide
		}
	}
	return p, rows.Err()
}

// SetPrivacy stores the given privacy toggles; nil ones keep their value.
func SetPrivacy(ctx context.Context, hideNamespaces, hideUsers, hideDescriptions *bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, value := range map[string]*bool{
		settingHideNamespaces:   hideNamespaces,
		settingHideUsers:        hideUsers,
		settingHideDescriptions: hideDescriptions,
	} {
		if value == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", key, fmt.Sprint(*value)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func ScanBooking(rows *sql.Rows) (Booking, error) {
	var b Booking
	err := rows.Scan(&b.ID, &b.User, &b.Email, &b.Resource, &b.SlotIndex, &b.Date, &b.SlotType, &b.CreatedAt, &b.Source, &b.Description, &b.StartHour, &b.EndHour, &b.UtcOffset, &b.BookingType)
	return b, err
}

const BookingColumns = "id, user, email, resource, slot_index, date, slot_type, created_at, source, description, start_hour, end_hour, utc_offset, booking_type"
