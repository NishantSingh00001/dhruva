// telemetry-sim publishes synthetic vehicle GPS pings onto the same Kafka
// topic the Dhruva backend's kafka_consumer.go reads from, so a live demo has
// something actually moving through the geofencing pipeline end to end
// (Kafka -> backend's consumer -> geofence evaluation -> alerts -> SSE/map)
// instead of a static map with no data flowing.
//
// It is deliberately a separate small program (not a goroutine inside the
// API server) so it can run as its own Render background worker: the API
// server's job is to answer requests and consume telemetry, not generate it.
//
// Vehicle IDs and starting coordinates mirror frontend/src/demoGeo.js's
// demoVehiclesGeo exactly, and each vehicle's route is built to pass through
// all three of backend/seed_demo.go's demoFences in turn, so geofence
// entry/exit alerts fire regularly during a demo.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/plain"
	"github.com/segmentio/kafka-go/sasl/scram"
)

type point struct{ lat, lon float64 }

// waypoints every vehicle cycles through: start -> depot -> restricted zone
// -> customer site -> back to start. Centers are picked just inside each of
// seed_demo.go's demoFences polygons so the vehicle actually enters them
// (not just passes near the edge).
var waypoints = []point{
	{19.299, 73.048}, // v1 start / near depot
	{19.299, 73.048}, // depot center
	{19.289, 73.063}, // restricted-zone center
	{19.274, 73.043}, // customer-site center
}

type vehicle struct {
	id      string
	pos     point
	wp      int     // index into this vehicle's waypoint loop (offset so vehicles aren't in lockstep)
	jitterR float64 // per-vehicle random-walk wobble so paths aren't identical
}

func main() {
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers == "" {
		log.Fatal("KAFKA_BROKERS is required")
	}
	topic := envOr("KAFKA_TOPIC", "vehicle-telemetry")
	username := os.Getenv("KAFKA_USERNAME")
	password := os.Getenv("KAFKA_PASSWORD")
	mechanism := strings.ToLower(envOr("KAFKA_SASL_MECHANISM", "plain"))
	useTLS := os.Getenv("KAFKA_TLS") == "1" || (os.Getenv("KAFKA_TLS") == "" && username != "")
	interval := envDuration("SIM_INTERVAL", 4*time.Second)

	transport := &kafka.Transport{}
	if username != "" {
		mech, err := saslMechanism(mechanism, username, password)
		if err != nil {
			log.Fatalf("telemetry-sim: %v", err)
		}
		transport.SASL = mech
	}
	if useTLS {
		transport.TLS = &tls.Config{}
	}

	w := &kafka.Writer{
		Addr:                   kafka.TCP(strings.Split(brokers, ",")...),
		Topic:                  topic,
		Balancer:               &kafka.LeastBytes{},
		Transport:              transport,
		AllowAutoTopicCreation: false,
	}
	defer w.Close()

	vehicles := []*vehicle{
		{id: "v1", pos: point{19.299, 73.048}, wp: 0, jitterR: 0.0006},
		{id: "v2", pos: point{19.288, 73.063}, wp: 2, jitterR: 0.0006},
		{id: "v3", pos: point{19.282, 73.052}, wp: 1, jitterR: 0.0007},
		{id: "v4", pos: point{19.274, 73.043}, wp: 3, jitterR: 0.0005},
		{id: "v5", pos: point{19.291, 73.035}, wp: 0, jitterR: 0.0008},
	}

	log.Printf("telemetry-sim: publishing %d vehicles to %q every %s", len(vehicles), topic, interval)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		msgs := make([]kafka.Message, 0, len(vehicles))
		now := time.Now().UTC()
		for _, v := range vehicles {
			v.step()
			payload, err := json.Marshal(map[string]any{
				"vehicle_id": v.id,
				"latitude":   round6(v.pos.lat),
				"longitude":  round6(v.pos.lon),
				"timestamp":  now.Format(time.RFC3339),
			})
			if err != nil {
				log.Printf("telemetry-sim: marshal failed for %s: %v", v.id, err)
				continue
			}
			msgs = append(msgs, kafka.Message{Key: []byte(v.id), Value: payload})
		}
		if err := w.WriteMessages(ctx, msgs...); err != nil {
			log.Printf("telemetry-sim: write failed: %v (retrying next tick)", err)
			continue
		}
		log.Printf("telemetry-sim: published %d pings", len(msgs))
	}
}

// step moves the vehicle a fraction of the way toward its current waypoint,
// with a small random wobble, and advances to the next waypoint once close
// enough — an easing walk so motion looks continuous rather than teleporting.
func (v *vehicle) step() {
	target := waypoints[v.wp%len(waypoints)]
	dLat, dLon := target.lat-v.pos.lat, target.lon-v.pos.lon
	if dLat*dLat+dLon*dLon < 0.00002 { // arrived: head to next waypoint
		v.wp++
		target = waypoints[v.wp%len(waypoints)]
		dLat, dLon = target.lat-v.pos.lat, target.lon-v.pos.lon
	}
	const ease = 0.15
	v.pos.lat += dLat*ease + (rand.Float64()-0.5)*v.jitterR
	v.pos.lon += dLon*ease + (rand.Float64()-0.5)*v.jitterR
}

func round6(f float64) float64 {
	return float64(int(f*1e6)) / 1e6
}

func saslMechanism(mechanism, username, password string) (sasl.Mechanism, error) {
	switch mechanism {
	case "", "plain":
		return plain.Mechanism{Username: username, Password: password}, nil
	case "scram-sha-256":
		return scram.Mechanism(scram.SHA256, username, password)
	case "scram-sha-512":
		return scram.Mechanism(scram.SHA512, username, password)
	default:
		return nil, errUnknownMechanism(mechanism)
	}
}

type errUnknownMechanism string

func (e errUnknownMechanism) Error() string {
	return "unknown KAFKA_SASL_MECHANISM " + string(e) + " (want plain, scram-sha-256 or scram-sha-512)"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
