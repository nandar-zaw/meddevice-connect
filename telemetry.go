package main

import (
	"context"
	"crypto/subtle"
	"math"
	"sync"
	"time"

	pb "meddevice.local/connect/gen"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type reading struct {
	ID          int64     `json:"id"`
	ReceivedAt  time.Time `json:"received_at"`
	DeviceID    string    `json:"device_id"`
	Temperature float64   `json:"temperature_c"`
	Vibration   float64   `json:"vibration_mm_s"`
	RPM         int32     `json:"motor_rpm"`
	State       string    `json:"state"`
}

type hub struct {
	mu   sync.Mutex
	subs map[chan reading]struct{}
}

func (h *hub) subscribe() (chan reading, func()) {
	ch := make(chan reading, 16)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *hub) publish(value reading) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- value:
		default:
			delete(h.subs, ch)
			close(ch)
		}
	}
}

type telemetry struct {
	pb.UnimplementedTelemetryServer
	db    *pgxpool.Pool
	live  *hub
	token string
}

func inRange(value, low, high float64) bool {
	return !math.IsNaN(value) && value >= low && value <= high
}

func validReading(r *pb.Reading) bool {
	return r.DeviceId == "bench-01" &&
		inRange(r.TemperatureC, 0, 100) && inRange(r.VibrationMmS, 0, 20) &&
		r.State >= pb.State_IDLE && r.State <= pb.State_FAULT &&
		r.MotorRpm >= 0 && r.MotorRpm <= 3000 &&
		(r.State == pb.State_RUNNING) == (r.MotorRpm > 0)
}

func (s *telemetry) Publish(ctx context.Context, r *pb.Reading) (*pb.Ack, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte("Bearer "+s.token)) != 1 {
		return nil, status.Error(codes.Unauthenticated, "invalid service credential")
	}
	if !validReading(r) {
		return nil, status.Error(codes.InvalidArgument, "invalid synthetic reading")
	}

	value := reading{
		DeviceID: r.DeviceId, Temperature: r.TemperatureC, Vibration: r.VibrationMmS,
		RPM: r.MotorRpm, State: r.State.String(),
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO readings (device_id, temperature_c, vibration_mm_s, motor_rpm, state)
		VALUES ($1, $2, $3, $4, $5) RETURNING id, received_at`,
		value.DeviceID, value.Temperature, value.Vibration, value.RPM, value.State,
	).Scan(&value.ID, &value.ReceivedAt)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to store telemetry")
	}
	s.live.publish(value)
	return &pb.Ack{}, nil
}
