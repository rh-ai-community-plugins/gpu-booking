package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsGPUResource(t *testing.T) {
	if !IsGPUResource("nvidia.com/gpu") {
		t.Error("expected known GPU resource: nvidia.com/gpu")
	}

	unknown := []string{
		"",
		"nvidia.com/mig-7g.999gb",
		"cpu",
		"memory",
		"nvidia.com/GPU",
	}
	for _, r := range unknown {
		if IsGPUResource(r) {
			t.Errorf("expected unknown GPU resource: %q", r)
		}
	}
}

func TestGPUSpecByType(t *testing.T) {
	spec, ok := GPUSpecByType("nvidia.com/gpu")
	if !ok {
		t.Fatal("expected ok for nvidia.com/gpu")
	}
	if spec.Name != "Full GPU" {
		t.Errorf("Name = %q, want Full GPU", spec.Name)
	}
	if spec.Count != 8 {
		t.Errorf("Count = %d, want 8", spec.Count)
	}
	if spec.GPUEquivalent != 1.0 {
		t.Errorf("GPUEquivalent = %f, want 1.0", spec.GPUEquivalent)
	}

	_, ok = GPUSpecByType("nonexistent")
	if ok {
		t.Error("expected !ok for nonexistent type")
	}
}

func TestGetConfig(t *testing.T) {
	cfg := GetConfig(30)
	if cfg.BookingWindowDays != 30 {
		t.Errorf("BookingWindowDays = %d, want 30", cfg.BookingWindowDays)
	}
	if len(cfg.Resources) == 0 {
		t.Fatal("expected non-empty Resources")
	}
	gpuCfg := GetGPUConfig()
	if cfg.TotalCPU != gpuCfg.TotalCPU {
		t.Errorf("TotalCPU = %d, want %d", cfg.TotalCPU, gpuCfg.TotalCPU)
	}
	if cfg.TotalMemory != gpuCfg.TotalMemory {
		t.Errorf("TotalMemory = %d, want %d", cfg.TotalMemory, gpuCfg.TotalMemory)
	}
}

func TestInitAndClose(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")

	if err := Init(dbPath); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer Close()

	if DB() == nil {
		t.Fatal("DB() returned nil after Init")
	}

	if err := DB().Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func TestInitCreatesDirectory(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "sub", "dir", "test.db")

	if err := Init(nested); err != nil {
		t.Fatalf("Init with nested path: %v", err)
	}
	defer Close()

	if _, err := os.Stat(filepath.Dir(nested)); os.IsNotExist(err) {
		t.Error("expected directory to be created")
	}
}

func TestInsertAndQueryBooking(t *testing.T) {
	dir := t.TempDir()
	if err := Init(filepath.Join(dir, "test.db")); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer Close()

	_, err := DB().Exec(
		"INSERT INTO bookings ("+BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "alice", "alice@test.com", "nvidia.com/gpu", 0,
		"2025-04-24", "full", "2025-04-24T00:00:00Z", "reserved", "test booking", 0, 24, 0, BookingTypeUser,
	)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	rows, err := DB().Query("SELECT "+BookingColumns+" FROM bookings WHERE id = ?", "booking-1")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	defer rows.Close()

	if !rows.Next() {
		t.Fatal("expected one row")
	}
	b, err := ScanBooking(rows)
	if err != nil {
		t.Fatalf("ScanBooking: %v", err)
	}
	if b.ID != "booking-1" {
		t.Errorf("ID = %q, want booking-1", b.ID)
	}
	if b.User != "alice" {
		t.Errorf("User = %q, want alice", b.User)
	}
	if b.Resource != "nvidia.com/gpu" {
		t.Errorf("Resource = %q, want nvidia.com/gpu", b.Resource)
	}
	if b.StartHour != 0 || b.EndHour != 24 {
		t.Errorf("Hours = %d-%d, want 0-24", b.StartHour, b.EndHour)
	}
}

func TestUniqueConstraint(t *testing.T) {
	dir := t.TempDir()
	if err := Init(filepath.Join(dir, "test.db")); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer Close()

	insert := "INSERT INTO bookings (" + BookingColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
	args := []any{"booking-1", "alice", "", "nvidia.com/gpu", 0, "2025-04-24", "full", "now", "reserved", "", 0, 24, 0, BookingTypeUser}

	if _, err := DB().Exec(insert, args...); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// same resource+slot+date+type should fail
	args[0] = "booking-2" // different ID
	_, err := DB().Exec(insert, args...)
	if err == nil {
		t.Error("expected unique constraint violation")
	}
}

func TestSetGetGPUConfig(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)

	custom := &GPUConfig{
		Resources: []GPUResourceSpec{
			{Name: "Test GPU", Type: "test/gpu", Count: 4, Share: 1.0, GPUEquivalent: 1.0},
		},
		TotalCPU:    128,
		TotalMemory: 512,
		FlavorName:  "test-flavor",
	}
	SetGPUConfig(custom)

	got := GetGPUConfig()
	if len(got.Resources) != 1 || got.Resources[0].Name != "Test GPU" {
		t.Errorf("Resources not updated: %+v", got.Resources)
	}
	if got.TotalCPU != 128 {
		t.Errorf("TotalCPU = %d, want 128", got.TotalCPU)
	}
	if got.FlavorName != "test-flavor" {
		t.Errorf("FlavorName = %q, want test-flavor", got.FlavorName)
	}
}

func TestFlavorName(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)

	// Default config has no flavor name — should return "h200" fallback
	SetGPUConfig(&GPUConfig{FlavorName: ""})
	if got := FlavorName(); got != "h200" {
		t.Errorf("FlavorName() = %q, want 'h200' fallback", got)
	}

	SetGPUConfig(&GPUConfig{FlavorName: "a100"})
	if got := FlavorName(); got != "a100" {
		t.Errorf("FlavorName() = %q, want 'a100'", got)
	}
}

func TestLoadConfigFromFile(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "gpu.json")

	content := `{
		"resources": [
			{"name": "Test GPU", "type": "test/gpu", "count": 4, "share": 0.125, "gpuEquivalent": 2.0}
		],
		"totalCpu": 128,
		"totalMemory": 2048,
		"flavorName": "gpu"
	}`
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := LoadConfigFromFile(cfgPath); err != nil {
		t.Fatalf("LoadConfigFromFile: %v", err)
	}

	cfg := GetGPUConfig()
	if len(cfg.Resources) != 1 || cfg.Resources[0].Name != "Test GPU" {
		t.Errorf("Resources not overwritten: %+v", cfg.Resources)
	}
	if cfg.TotalCPU != 128 {
		t.Errorf("TotalCPU = %d, want 128", cfg.TotalCPU)
	}
	if cfg.TotalMemory != 2048 {
		t.Errorf("TotalMemory = %d, want 2048", cfg.TotalMemory)
	}
	if got := FlavorName(); got != "gpu" {
		t.Errorf("FlavorName() = %q, want gpu", got)
	}
}

func TestLoadConfigFromFileMissingFile(t *testing.T) {
	err := LoadConfigFromFile("/nonexistent/gpu.json")
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestLoadConfigFromFileInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	os.WriteFile(path, []byte("{invalid"), 0644)

	err := LoadConfigFromFile(path)
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestLoadConfigFromFile_PerModelResources(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)

	path := filepath.Join(t.TempDir(), "gpu.json")
	content := `{
		"resources": [
			{"name": "L40S", "resource": "nvidia.com/gpu", "flavor": "l40s", "count": 6, "share": 0.1667, "gpuEquivalent": 1},
			{"name": "L4", "resource": "nvidia.com/gpu", "flavor": "l4", "count": 6, "share": 0.1667, "gpuEquivalent": 1},
			{"name": "MIG", "type": "nvidia.com/mig-1g.10gb", "count": 7, "share": 0.1, "gpuEquivalent": 0.14}
		],
		"totalCpu": 99,
		"totalMemory": 300,
		"flavorName": "gpu"
	}`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if err := LoadConfigFromFile(path); err != nil {
		t.Fatal(err)
	}
	cfg := GetGPUConfig()
	want := []struct{ typ, resource, flavor string }{
		{"l40s/nvidia.com/gpu", "nvidia.com/gpu", "l40s"},
		{"l4/nvidia.com/gpu", "nvidia.com/gpu", "l4"},
		{"nvidia.com/mig-1g.10gb", "nvidia.com/mig-1g.10gb", "gpu"}, // old style: explicit type kept, default flavor
	}
	for i, w := range want {
		s := cfg.Resources[i]
		if s.Type != w.typ || s.Resource != w.resource || s.Flavor != w.flavor {
			t.Errorf("spec %d = %+v, want type %s resource %s flavor %s", i, s, w.typ, w.resource, w.flavor)
		}
	}
	if got := cfg.Flavors(); len(got) != 3 || got[0] != "l40s" || got[2] != "gpu" {
		t.Errorf("Flavors() = %v", got)
	}
	// Static totals are split evenly between the flavors.
	if cpu, mem := cfg.FlavorCapacity("l4"); cpu != 33 || mem != 100 {
		t.Errorf("FlavorCapacity(l4) = %d, %d, want 33, 100", cpu, mem)
	}
	if spec, ok := GPUSpecFor("l4", "nvidia.com/gpu"); !ok || spec.Type != "l4/nvidia.com/gpu" {
		t.Errorf("GPUSpecFor(l4) = %+v, %v", spec, ok)
	}
	if _, ok := GPUSpecFor("other", "nvidia.com/gpu"); ok {
		t.Error("GPUSpecFor on an unknown flavor of a shared resource should not guess a model")
	}
	if spec, ok := GPUSpecFor("other", "nvidia.com/mig-1g.10gb"); !ok || spec.Flavor != "gpu" {
		t.Errorf("GPUSpecFor of an unshared resource = %+v, %v, want its only spec", spec, ok)
	}
}

func TestSetGPUConfig_MigratesBareBookingKeys(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)
	if err := Init(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatal(err)
	}
	defer Close()
	insert := func(id, resource string, slot int) {
		t.Helper()
		if _, err := DB().Exec("INSERT INTO bookings ("+BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			id, "alice", "", resource, slot, "2026-05-04", "full", "now", SourceReserved, "", 0, 24, 0, BookingTypeUser); err != nil {
			t.Fatal(err)
		}
	}
	keys := func() map[string]int {
		t.Helper()
		rows, err := DB().Query("SELECT resource, COUNT(*) FROM bookings GROUP BY resource")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var r string
			var n int
			rows.Scan(&r, &n)
			out[r] = n
		}
		return out
	}
	insert("b1", "nvidia.com/gpu", 0)
	insert("b2", "nvidia.com/gpu", 1)
	insert("b3", "nvidia.com/mig-1g.10gb", 0)

	// Single model (as discovery keys it): the bare keys move to the model's.
	single := &GPUConfig{Resources: []GPUResourceSpec{
		{Type: "nvidia-a100/nvidia.com/gpu", Resource: "nvidia.com/gpu", Flavor: "gpu", Count: 4},
		{Type: "nvidia-a100/nvidia.com/mig-1g.10gb", Resource: "nvidia.com/mig-1g.10gb", Flavor: "gpu", Count: 7},
	}}
	SetGPUConfig(single)
	SetGPUConfig(single) // idempotent
	if got := keys(); got["nvidia-a100/nvidia.com/gpu"] != 2 || got["nvidia-a100/nvidia.com/mig-1g.10gb"] != 1 || len(got) != 2 {
		t.Errorf("after single-model config: %v", got)
	}

	// Several models share nvidia.com/gpu: a bare key cannot be mapped.
	insert("b4", "nvidia.com/gpu", 2)
	SetGPUConfig(&GPUConfig{Resources: []GPUResourceSpec{
		{Type: "nvidia-a100/nvidia.com/gpu", Resource: "nvidia.com/gpu", Flavor: "a100", Count: 4},
		{Type: "tesla-t4/nvidia.com/gpu", Resource: "nvidia.com/gpu", Flavor: "t4", Count: 2},
	}})
	if got := keys(); got["nvidia.com/gpu"] != 1 || got["nvidia-a100/nvidia.com/gpu"] != 2 {
		t.Errorf("after mixed config: %v, want the bare booking untouched", got)
	}
}

func TestLoadConfigFromFile_DuplicateKeys(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)
	path := filepath.Join(t.TempDir(), "gpu.json")
	os.WriteFile(path, []byte(`{"resources":[
		{"name":"A","type":"nvidia.com/gpu","flavor":"a","count":1},
		{"name":"B","type":"nvidia.com/gpu","flavor":"b","count":1}]}`), 0644)
	if err := LoadConfigFromFile(path); err == nil {
		t.Error("expected an error for two resources with the same key")
	}
	if GetGPUConfig() != origCfg {
		t.Error("config changed despite the error")
	}
}

func TestSetGPUConfig_ProvisionalSkipsMigration(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)
	if err := Init(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatal(err)
	}
	defer Close()
	DB().Exec("INSERT INTO bookings ("+BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"b1", "alice", "", "nvidia.com/gpu", 0, "2026-05-04", "full", "now", SourceReserved, "", 0, 24, 0, BookingTypeUser)
	SetGPUConfig(&GPUConfig{Provisional: true, Resources: []GPUResourceSpec{
		{Type: "gpu/nvidia.com/gpu", Resource: "nvidia.com/gpu", Flavor: "gpu", Count: 4},
	}})
	var n int
	DB().QueryRow("SELECT COUNT(*) FROM bookings WHERE resource = 'nvidia.com/gpu'").Scan(&n)
	if n != 1 {
		t.Error("a provisional config (GPU node model unknown) rewrote booking keys")
	}
}

func TestLoadConfigFromFile_ResourceWithoutKey(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)
	path := filepath.Join(t.TempDir(), "gpu.json")
	os.WriteFile(path, []byte(`{"resources":[{"name":"A","flavor":"a","count":1}]}`), 0644)
	if err := LoadConfigFromFile(path); err == nil {
		t.Error("expected an error for a resource with neither type nor resource")
	}
}

func TestSetGPUConfig_MigratesUnlabeledClusterKeys(t *testing.T) {
	origCfg := GetGPUConfig()
	defer SetGPUConfig(origCfg)
	if err := Init(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatal(err)
	}
	defer Close()
	DB().Exec("INSERT INTO bookings ("+BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"b1", "alice", "", "gpu/nvidia.com/gpu", 0, "2026-05-04", "full", "now", SourceReserved, "", 0, 24, 0, BookingTypeUser)
	// GPU feature discovery now labels the nodes: one model.
	SetGPUConfig(&GPUConfig{Resources: []GPUResourceSpec{
		{Type: "nvidia-l40s/nvidia.com/gpu", Resource: "nvidia.com/gpu", Flavor: "gpu", Count: 4},
	}})
	var n int
	DB().QueryRow("SELECT COUNT(*) FROM bookings WHERE resource = 'nvidia-l40s/nvidia.com/gpu'").Scan(&n)
	if n != 1 {
		t.Error("gpu/nvidia.com/gpu booking not migrated to the model's key")
	}
}
