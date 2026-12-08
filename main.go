package main

import (
	"context"
	_ "embed"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	pb "meddevice.local/connect/gen"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

//go:embed schema.sql
var schema string

func required(name string, minimum int) string {
	value := os.Getenv(name)
	if len(value) < minimum {
		log.Fatalf("%s must contain at least %d characters", name, minimum)
	}
	return value
}

func main() {
	secret := required("JWT_SECRET", 32)
	deviceToken := required("DEVICE_TOKEN", 32)
	operator := required("OPERATOR_PASSWORD", 16)
	viewer := required("VIEWER_PASSWORD", 16)
	if operator == viewer || secret == deviceToken {
		log.Fatal("roles and services require distinct credentials")
	}
	origin := required("APP_ORIGIN", 1)
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" ||
		origin != parsed.Scheme+"://"+parsed.Host ||
		(parsed.Hostname() != "localhost" && parsed.Hostname() != "127.0.0.1") {
		log.Fatal("APP_ORIGIN must be a loopback HTTP origin without a trailing slash")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := pgxpool.New(startup, required("DATABASE_URL", 1))
	if err != nil {
		log.Fatal("invalid database configuration")
	}
	defer db.Close()
	// Exec without parameters sends the embedded multi-statement schema as a simple query.
	if _, err := db.Exec(startup, schema); err != nil {
		log.Fatal("database initialization failed")
	}

	firmware, err := grpc.NewClient(required("FIRMWARE_TARGET", 1),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal("invalid firmware target")
	}
	defer firmware.Close()
	live := &hub{subs: make(map[chan reading]struct{})}
	a := app{db: db, live: live, firmware: pb.NewFirmwareClient(firmware), deviceToken: deviceToken,
		key: []byte(secret), passwords: map[string]string{"operator": operator, "viewer": viewer}, origin: origin}
	listener, err := net.Listen("tcp", ":"+required("GRPC_PORT", 1))
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer(grpc.MaxRecvMsgSize(4096))
	pb.RegisterTelemetryServer(server, &telemetry{db: db, live: live, token: deviceToken})
	httpServer := &http.Server{
		Addr: ":" + required("HTTP_PORT", 1), Handler: a.routes(),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second,
	}
	errs := make(chan error, 2)
	go func() { errs <- server.Serve(listener) }()
	go func() { errs <- httpServer.ListenAndServe() }()
	select {
	case <-ctx.Done():
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server stopped: %v", err)
		}
	}
	server.Stop()
	shutdown, finish := context.WithTimeout(context.Background(), 5*time.Second)
	defer finish()
	_ = httpServer.Shutdown(shutdown)
}
