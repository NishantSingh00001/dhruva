package main

import (
	"log"
	"os"
	"time"
)

// seedDemoGeofences inserts the same three zones the frontend's demo-mode
// fallback (frontend/src/demoGeo.js) draws on the map, so a judge sees real
// geofence ENTER/EXIT alerts fire against live Kafka telemetry instead of an
// empty map with no zones to cross. Only runs when SEED_DEMO_GEOFENCES=1 and
// only if no geofences exist yet (so it's a no-op on every later restart, and
// a no-op if the demo organizer has already configured their own zones).
func seedDemoGeofences(a *App) {
	if os.Getenv("SEED_DEMO_GEOFENCES") != "1" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.state.Fences) > 0 {
		return
	}
	for _, f := range demoFences() {
		f.ID, f.CreatedAt = newID("geo"), time.Now().UTC()
		a.state.Fences[f.ID] = f
		a.record(Change{Fence: &f})

		rule := Rule{
			ID: newID("rule"), FenceID: f.ID, FenceName: f.Name,
			EventType: "both", Status: "active", CreatedAt: time.Now().UTC(),
		}
		a.state.Rules[rule.ID] = rule
		a.record(Change{Rule: &rule})
	}
	a.save()
	log.Printf("seed: created %d demo geofences with entry/exit alert rules (SEED_DEMO_GEOFENCES=1)", len(a.state.Fences))
}

// demoFences mirrors frontend/src/demoGeo.js's demoFences exactly (same
// names, categories and [lat, lon] polygons) so the live map and the demo
// fallback map show the same zones in the same place.
func demoFences() []Geofence {
	return []Geofence{
		{
			Name:        "Depot — Bhiwandi",
			Category:    "delivery_zone",
			Description: "Seeded demo zone for Configure 2026",
			Coordinates: [][]float64{
				{19.297, 73.045},
				{19.301, 73.045},
				{19.301, 73.052},
				{19.297, 73.052},
				{19.297, 73.045},
			},
		},
		{
			Name:        "Restricted — NH48 bypass",
			Category:    "restricted_zone",
			Description: "Seeded demo zone for Configure 2026",
			Coordinates: [][]float64{
				{19.285, 73.06},
				{19.29, 73.058},
				{19.292, 73.067},
				{19.286, 73.069},
				{19.285, 73.06},
			},
		},
		{
			Name:        "Customer site — Whitefield Annexe",
			Category:    "customer_area",
			Description: "Seeded demo zone for Configure 2026",
			Coordinates: [][]float64{
				{19.272, 73.04},
				{19.276, 73.039},
				{19.277, 73.046},
				{19.273, 73.047},
				{19.272, 73.04},
			},
		},
	}
}
