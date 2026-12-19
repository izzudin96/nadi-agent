//go:build linux

package collector

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeSupply(t *testing.T, root, name string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, v := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func withPowerSupplyDir(t *testing.T, dir string) {
	t.Helper()
	old := powerSupplyDir
	powerSupplyDir = dir
	t.Cleanup(func() { powerSupplyDir = old })
}

func metricValue(t *testing.T, metrics []Metric, name string) float64 {
	t.Helper()
	for _, m := range metrics {
		if m.Name == name {
			return m.Value
		}
	}
	t.Fatalf("metric %q not found in %v", name, metrics)
	return 0
}

// T2 macsmc-power names: macsmc-battery + macsmc-ac, battery at charge limit
// reporting "Not charging" while AC is online.
func TestBatteryMacSMC(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "macsmc-ac", map[string]string{
		"type":   "Mains",
		"online": "1",
	})
	writeSupply(t, root, "macsmc-battery", map[string]string{
		"type":               "Battery",
		"capacity":           "98",
		"status":             "Not charging",
		"cycle_count":        "260",
		"energy_full":        "90355824",
		"energy_full_design": "109488240",
	})
	withPowerSupplyDir(t, root)

	metrics, err := batteryMetrics(context.Background())
	if err != nil {
		t.Fatalf("batteryMetrics() error = %v", err)
	}
	if got := metricValue(t, metrics, "battery.percent"); got != 98 {
		t.Errorf("battery.percent = %v, want 98", got)
	}
	if got := metricValue(t, metrics, "battery.charging"); got != 0 {
		t.Errorf("battery.charging = %v, want 0", got)
	}
	if got := metricValue(t, metrics, "battery.plugged_in"); got != 1 {
		t.Errorf("battery.plugged_in = %v, want 1", got)
	}
	if got := metricValue(t, metrics, "battery.cycle_count"); got != 260 {
		t.Errorf("battery.cycle_count = %v, want 260", got)
	}
	if got := metricValue(t, metrics, "battery.health_percent"); got < 82 || got > 83 {
		t.Errorf("battery.health_percent = %v, want ~82.5", got)
	}
}

// Mainline names: BAT0 + AC, charging on AC power.
func TestBatteryMainlineCharging(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "AC", map[string]string{
		"type":   "Mains",
		"online": "1",
	})
	writeSupply(t, root, "BAT0", map[string]string{
		"type":     "Battery",
		"capacity": "50",
		"status":   "Charging",
	})
	withPowerSupplyDir(t, root)

	metrics, err := batteryMetrics(context.Background())
	if err != nil {
		t.Fatalf("batteryMetrics() error = %v", err)
	}
	if got := metricValue(t, metrics, "battery.charging"); got != 1 {
		t.Errorf("battery.charging = %v, want 1", got)
	}
	if got := metricValue(t, metrics, "battery.plugged_in"); got != 1 {
		t.Errorf("battery.plugged_in = %v, want 1", got)
	}
}

// On battery: AC offline, battery discharging.
func TestBatteryDischarging(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "AC", map[string]string{
		"type":   "Mains",
		"online": "0",
	})
	writeSupply(t, root, "BAT0", map[string]string{
		"type":     "Battery",
		"capacity": "37",
		"status":   "Discharging",
	})
	withPowerSupplyDir(t, root)

	metrics, err := batteryMetrics(context.Background())
	if err != nil {
		t.Fatalf("batteryMetrics() error = %v", err)
	}
	if got := metricValue(t, metrics, "battery.charging"); got != 0 {
		t.Errorf("battery.charging = %v, want 0", got)
	}
	if got := metricValue(t, metrics, "battery.plugged_in"); got != 0 {
		t.Errorf("battery.plugged_in = %v, want 0", got)
	}
}

// Real /sys/class/power_supply entries are symlinks into the device tree.
func TestBatterySymlinkedSupplies(t *testing.T) {
	root := t.TempDir()
	devices := t.TempDir()
	writeSupply(t, devices, "macsmc-ac", map[string]string{
		"type":   "Mains",
		"online": "1",
	})
	writeSupply(t, devices, "macsmc-battery", map[string]string{
		"type":     "Battery",
		"capacity": "98",
		"status":   "Full",
	})
	for _, name := range []string{"macsmc-ac", "macsmc-battery"} {
		if err := os.Symlink(filepath.Join(devices, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	withPowerSupplyDir(t, root)

	metrics, err := batteryMetrics(context.Background())
	if err != nil {
		t.Fatalf("batteryMetrics() error = %v", err)
	}
	if got := metricValue(t, metrics, "battery.percent"); got != 98 {
		t.Errorf("battery.percent = %v, want 98", got)
	}
	if got := metricValue(t, metrics, "battery.plugged_in"); got != 1 {
		t.Errorf("battery.plugged_in = %v, want 1", got)
	}
}

// No Mains supply: fall back to the battery status for plugged_in.
func TestBatteryNoMainsFallsBackToStatus(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "BAT0", map[string]string{
		"type":     "Battery",
		"capacity": "80",
		"status":   "Full",
	})
	withPowerSupplyDir(t, root)

	metrics, err := batteryMetrics(context.Background())
	if err != nil {
		t.Fatalf("batteryMetrics() error = %v", err)
	}
	if got := metricValue(t, metrics, "battery.charging"); got != 0 {
		t.Errorf("battery.charging = %v, want 0", got)
	}
	if got := metricValue(t, metrics, "battery.plugged_in"); got != 1 {
		t.Errorf("battery.plugged_in = %v, want 1", got)
	}
}

// Server with no battery: error so the collector maps it to ErrNoData.
func TestBatteryNone(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "AC", map[string]string{
		"type":   "Mains",
		"online": "1",
	})
	withPowerSupplyDir(t, root)

	if _, err := batteryMetrics(context.Background()); err == nil {
		t.Fatal("expected error when no battery is present")
	}
}
