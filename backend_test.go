package main

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pb "meddevice.local/connect/gen"
)

func TestSession(t *testing.T) {
	key := []byte("unit-test signing key")
	now := time.Now()
	viewer, err := signSession(key, "viewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if identity, ok := parseSession(key, viewer); !ok || identity.Role != "viewer" {
		t.Fatal("viewer session did not round-trip")
	}
	if _, ok := parseSession([]byte("different test key"), viewer); ok {
		t.Fatal("accepted wrong signing key")
	}
	expired, err := signSession(key, "viewer", now.Add(-sessionTTL-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := parseSession(key, expired); ok {
		t.Fatal("accepted expired session")
	}
}

func TestReadingValidation(t *testing.T) {
	for _, test := range []struct {
		name  string
		temp  float64
		state pb.State
		rpm   int32
		valid bool
	}{
		{"running", 45, pb.State_RUNNING, 1200, true},
		{"fault interlock", 85, pb.State_FAULT, 1100, false},
		{"NaN", math.NaN(), pb.State_IDLE, 0, false},
		{"infinite", math.Inf(1), pb.State_IDLE, 0, false},
		{"unknown state", 24, pb.State(99), 0, false},
		{"idle", 24, pb.State_IDLE, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := &pb.Reading{DeviceId: "bench-01", TemperatureC: test.temp, State: test.state, MotorRpm: test.rpm}
			if got := validReading(r); got != test.valid {
				t.Fatalf("validReading = %v, want %v", got, test.valid)
			}
		})
	}
}

func TestRejectCrossOriginPost(t *testing.T) {
	a := &app{origin: "http://localhost:8080"}
	r := httptest.NewRequest(http.MethodPost, "/api/commands", strings.NewReader("{}"))
	r.Header.Set("Origin", "http://localhost:8081")
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
}
