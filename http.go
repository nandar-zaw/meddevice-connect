package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	pb "meddevice.local/connect/gen"

	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

//go:embed web
var dashboard embed.FS

type app struct {
	db          *pgxpool.Pool
	live        *hub
	firmware    pb.FirmwareClient
	deviceToken string
	key         []byte
	passwords   map[string]string
	origin      string
}

func (a *app) routes() http.Handler {
	web, err := fs.Sub(dashboard, "web")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web))
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		setSession(w, "", -1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("GET /api/readings", a.history)
	mux.HandleFunc("POST /api/commands", a.command)
	mux.HandleFunc("GET /ws", a.stream)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws://"+strings.TrimPrefix(a.origin, "http://")+"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" && origin != a.origin {
				fail(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]string{"error": message})
}

func decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dest) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func (a *app) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if a.db.Ping(ctx) != nil {
		fail(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	reply(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (a *app) audit(ctx context.Context, actor, action, outcome, operationID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, err := a.db.Exec(ctx, `INSERT INTO audit_events (actor, action, outcome, operation_id)
		VALUES ($1, $2, $3, $4)`, actor, action, outcome, operationID)
	if err != nil {
		slog.Error("audit write failed", "action", action, "operation_id", operationID)
	}
	return err
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	password, known := a.passwords[input.Username]
	matches := checkPassword(password, input.Password)
	actor, outcome := "unknown", "denied"
	if known {
		actor = input.Username
		if matches {
			outcome = "success"
		}
	}
	if a.audit(r.Context(), actor, "login", outcome, rand.Text()) != nil {
		fail(w, http.StatusServiceUnavailable, "audit unavailable")
		return
	}
	if outcome != "success" {
		fail(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	token, err := signSession(a.key, actor, time.Now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "session unavailable")
		return
	}
	setSession(w, token, int(sessionTTL.Seconds()))
	reply(w, http.StatusOK, map[string]string{"role": actor})
}

func (a *app) session(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.identity(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "sign in required")
		return
	}
	reply(w, http.StatusOK, map[string]string{"role": identity.Role})
}

func (a *app) history(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.identity(r); !ok {
		fail(w, http.StatusUnauthorized, "sign in required")
		return
	}
	rows, err := a.db.Query(r.Context(), `SELECT id, received_at, device_id, temperature_c,
		vibration_mm_s, motor_rpm, state FROM readings ORDER BY id DESC LIMIT 30`)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "history unavailable")
		return
	}
	values, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (reading, error) {
		var value reading
		err := row.Scan(&value.ID, &value.ReceivedAt, &value.DeviceID, &value.Temperature,
			&value.Vibration, &value.RPM, &value.State)
		return value, err
	})
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "history unavailable")
		return
	}
	reply(w, http.StatusOK, values)
}

func (a *app) command(w http.ResponseWriter, r *http.Request) {
	id := rand.Text()
	identity, ok := a.identity(r)
	if !ok {
		a.audit(r.Context(), "anonymous", "command", "denied", id)
		fail(w, http.StatusUnauthorized, "sign in required")
		return
	}
	if identity.Role != "operator" {
		a.audit(r.Context(), identity.Subject, "command", "denied", id)
		fail(w, http.StatusForbidden, "operator role required")
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if !decode(w, r, &input) {
		a.audit(r.Context(), identity.Subject, "command", "invalid", id)
		return
	}
	action := pb.Action(pb.Action_value[input.Action])
	if action < pb.Action_START || action > pb.Action_RESET {
		a.audit(r.Context(), identity.Subject, "command", "invalid", id)
		fail(w, http.StatusBadRequest, "expected START, STOP or RESET")
		return
	}
	if a.audit(r.Context(), identity.Subject, input.Action, "requested", id) != nil {
		fail(w, http.StatusServiceUnavailable, "audit unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+a.deviceToken)
	result, err := a.firmware.Apply(ctx, &pb.Command{Action: action})
	code, outcome := http.StatusOK, "applied"
	switch status.Code(err) {
	case codes.OK:
	case codes.FailedPrecondition:
		code, outcome = http.StatusConflict, "rejected"
	default:
		code, outcome = http.StatusBadGateway, "unknown"
	}
	if a.audit(r.Context(), identity.Subject, input.Action, outcome, id) != nil {
		fail(w, http.StatusServiceUnavailable, "command outcome could not be recorded; check telemetry")
		return
	}
	if code == http.StatusConflict {
		fail(w, code, status.Convert(err).Message())
		return
	}
	if code != http.StatusOK {
		fail(w, code, "command outcome unknown; check telemetry before retrying")
		return
	}
	reply(w, code, map[string]string{"state": result.State.String(), "operation_id": id})
}

func (a *app) stream(w http.ResponseWriter, r *http.Request) {
	identity, ok := a.identity(r)
	if !ok {
		fail(w, http.StatusUnauthorized, "sign in required")
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == a.origin
	}}
	events, unsubscribe := a.live.subscribe()
	defer unsubscribe()
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(256)
	_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	expires := time.NewTimer(time.Until(identity.ExpiresAt.Time))
	defer expires.Stop()
	for {
		select {
		case <-done:
			return
		case <-expires.C:
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(1008, "session expired"), time.Now().Add(time.Second))
			return
		case <-ping.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)) != nil {
				return
			}
		case sample, ok := <-events:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if conn.WriteJSON(sample) != nil {
				return
			}
		}
	}
}
