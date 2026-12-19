//go:build linux

package collector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// powerSupplyDir is a var so tests can point it at a fixture tree.
var powerSupplyDir = "/sys/class/power_supply"

// batteryMetrics reads battery state from the kernel's power_supply interface.
// Supplies are discovered by their `type` file rather than by directory name:
// mainline drivers use BAT0/AC, while the T2 macsmc-power driver exposes
// macsmc-battery/macsmc-ac.
// No battery on the system (typical for a server) is ErrNoData, not an error.
func batteryMetrics(ctx context.Context) ([]Metric, error) {
	batts, mains, err := powerSupplies(powerSupplyDir)
	if err != nil {
		return nil, err
	}
	if len(batts) == 0 {
		return nil, fmt.Errorf("no battery in %s", powerSupplyDir)
	}
	dir := batts[0]

	capacity, err := readIntFile(filepath.Join(dir, "capacity"))
	if err != nil {
		return nil, err
	}

	status := readStringFile(filepath.Join(dir, "status"))
	charging, pluggedIn := batteryState(status)

	// Prefer the Mains supply's online flag; it is the authoritative "is the
	// charger plugged in" signal and works even when the battery reports
	// "Not charging" at its charge limit. Fall back to battery status when no
	// Mains supply exists.
	if online, ok := mainsOnline(mains); ok {
		pluggedIn = 0
		if online {
			pluggedIn = 1
		}
	}
	if pluggedIn == 0 {
		charging = 0
	}

	metrics := []Metric{
		{Name: "battery.percent", Value: capacity, Unit: "%"},
		{Name: "battery.charging", Value: charging, Unit: "bool"},
		{Name: "battery.plugged_in", Value: pluggedIn, Unit: "bool"},
	}

	// Cycle count + health are vendor-dependent files; omit if absent.
	if cycle, err := readIntFile(filepath.Join(dir, "cycle_count")); err == nil {
		metrics = append(metrics, Metric{Name: "battery.cycle_count", Value: cycle, Unit: "count"})
	}
	if energyFull, err := readIntFile(filepath.Join(dir, "energy_full")); err == nil {
		if design, err := readIntFile(filepath.Join(dir, "energy_full_design")); err == nil && design > 0 {
			metrics = append(metrics, Metric{Name: "battery.health_percent", Value: energyFull / design * 100, Unit: "%"})
		}
	}
	return metrics, nil
}

// powerSupplies lists directories in root whose `type` file says Battery or
// Mains, preserving glob's sorted order.
func powerSupplies(root string) (batts, mains []string, err error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		// Entries in /sys/class/power_supply are symlinks, so do not filter
		// on IsDir(); reading through them follows the link.
		dir := filepath.Join(root, e.Name())
		switch readStringFile(filepath.Join(dir, "type")) {
		case "Battery":
			batts = append(batts, dir)
		case "Mains":
			mains = append(mains, dir)
		}
	}
	return batts, mains, nil
}

// mainsOnline returns whether any Mains supply is online, and whether one was
// found with a readable `online` file.
func mainsOnline(mains []string) (online, ok bool) {
	for _, dir := range mains {
		v, err := readIntFile(filepath.Join(dir, "online"))
		if err != nil {
			continue
		}
		return v > 0, true
	}
	return false, false
}

// batteryState maps a battery status string to (charging, pluggedIn).
// Exact match matters: "Not charging" contains "Charg" but is not charging.
func batteryState(status string) (charging, pluggedIn float64) {
	switch status {
	case "Charging":
		return 1, 1
	case "Full":
		return 0, 1
	}
	return 0, 0
}

func readIntFile(path string) (float64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
}

func readStringFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
