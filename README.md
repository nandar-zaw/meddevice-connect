# MedDevice Connect

[![CI](https://github.com/nandar-zaw/meddevice-connect/actions/workflows/ci.yaml/badge.svg?branch=main&event=push)](https://github.com/nandar-zaw/meddevice-connect/actions/workflows/ci.yaml)

MedDevice Connect is a medical device connectivity and manufacturing test automation prototype. A Python virtual device emits synthetic motor telemetry. A Go backend stores readings in PostgreSQL and streams them to a browser dashboard. Operators can start, stop, and reset the simulated machine while viewers can monitor it.

![Operator dashboard receiving live temperature, vibration, and motor speed while the virtual device is running](docs/screenshots/dashboard-live.png)

## Key features

- Live temperature, vibration, motor speed, and firmware state with recent reading history.
- Simulated machine control with IDLE, RUNNING, STOPPED, and latched FAULT states.
- Short-lived JWT sessions, viewer and operator roles, service authentication, and PostgreSQL audit events.
- Automated operating range, state transition, fault recovery, and end-to-end manufacturing tests.

## Architecture

```mermaid
flowchart LR
    Browser["Vanilla JavaScript dashboard"]
    Go["Go backend"]
    Sim["Python virtual device"]
    DB[("PostgreSQL")]
    Sim -->|"gRPC Telemetry.Publish"| Go
    Go -->|"gRPC Firmware.Apply"| Sim
    Go -->|"Readings and audit events"| DB
    Browser -->|"REST sessions, history, and commands"| Go
    Go -->|"WebSocket committed readings"| Browser
```

The [Protocol Buffers contract](proto/device.proto) defines the messages and RPCs shared by Go and Python. The simulator sends one synthetic sample per second during normal operation. Go validates it, inserts it into PostgreSQL, and broadcasts the committed reading. The dashboard merges recent REST history and live events by reading ID.

**Stack** · Go 1.25, Python 3.13, REST, gRPC and Protocol Buffers, WebSockets, PostgreSQL 16, HTML/CSS/JavaScript, Docker Compose, GitHub Actions.

| Path | Purpose |
| --- | --- |
| [main.go](main.go), [http.go](http.go), [auth.go](auth.go), [telemetry.go](telemetry.go) | Backend startup, REST, WebSockets, sessions, and telemetry ingestion |
| [proto/](proto/), [gen/](gen/) | Shared RPC contract and generated Go bindings |
| [simulator/](simulator/) | Python state machine, gRPC adapter, and manufacturing unit tests |
| [schema.sql](schema.sql) | Database tables and reading constraints |
| [web/](web/), [docs/screenshots/](docs/screenshots/) | Dashboard assets and portfolio screenshots |
| [scripts/](scripts/), [.github/workflows/](.github/workflows/) | Credential setup, integration checks, and CI |

## Quick start

Requires Docker Compose v2 and OpenSSL. From the repository root:

```sh
./scripts/init-env.sh
docker compose up --build -d --wait
```

Open [localhost:8080](http://localhost:8080). Sign in as `operator` with `OPERATOR_PASSWORD` from the generated `.env`. Select **Start**, **Stop**, then **Reset**. Sign in as `viewer` with `VIEWER_PASSWORD` to see the read-only dashboard. Keep `localhost` in the URL because WebSocket upgrades check the configured origin.

`docker compose down` stops the stack and retains the database volume. Keep the same `.env` for that volume because PostgreSQL initializes its password only when creating the database.

### Environment variables

[.env.example](.env.example) lists the configuration keys. The initializer creates unique random values for all five credentials and makes the local file readable only by its owner.

| Variable | Purpose | Default |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | PostgreSQL password | Generated |
| `JWT_SECRET` | Session signing key | Generated |
| `DEVICE_TOKEN` | Shared credential for the internal gRPC calls | Generated |
| `OPERATOR_PASSWORD` | Machine control account | Generated |
| `VIEWER_PASSWORD` | Read-only account | Generated |
| `MEDDEVICE_PORT` | Loopback HTTP port | `8080` |
| `FAULT_AFTER_SAMPLES` | Running samples before injected FAULT. Zero disables injection. | `0` |

## API and authentication

Login sets a signed JWT in an HttpOnly, SameSite=Strict cookie. Sessions expire after 15 minutes. Read endpoints and WebSocket upgrades accept both roles. Command dispatch requires the operator role and an audit record before execution. JSON POST bodies use `Content-Type: application/json`.

| Method and route | Access | Behavior |
| --- | --- | --- |
| `GET /healthz` | Public | Database readiness, returning `200` or `503` |
| `POST /api/login` | Public | Accepts `{"username":"operator","password":"<local password>"}` and returns the role |
| `GET /api/session` | Signed in | Returns the session role |
| `POST /api/logout` | Any | Clears the cookie and returns `204` |
| `GET /api/readings` | Signed in | Returns the latest 30 readings, newest ID first |
| `POST /api/commands` | Operator | Accepts `{"action":"START"}`, `STOP`, or `RESET`. Returns the simulator state and an audit operation ID |
| `GET /ws` | Signed in | Same-origin WebSocket upgrade delivering new JSON readings |

Readings include `id`, `received_at`, `device_id`, `temperature_c`, `vibration_mm_s`, `motor_rpm`, and `state`. Commands return `400` for invalid input, `401` for missing authentication, `403` for insufficient privileges, and `409` for invalid state transitions. After an uncertain command response, check telemetry before retrying.

The Compose network carries two authenticated unary gRPC calls. `Telemetry.Publish` on `backend:50051` validates and persists a reading from the simulator. `Firmware.Apply` on `simulator:50052` applies a command and returns its resulting state. Both use a bearer credential in gRPC metadata. Python bindings are generated during image build, and the repository includes the generated Go bindings.

## Manufacturing validation and fault demo

Run the fault-enabled simulator, then choose **Start** as the operator:

```sh
FAULT_AFTER_SAMPLES=8 docker compose up -d --wait simulator
```

At the eighth running sample, the virtual device reports FAULT, 85 °C, and zero RPM. **Start** is rejected while faulted. **Reset** returns the device to IDLE and allows another start. To restore normal settings, rerun the Compose command without the temporary fault variable.

| Current state | START | STOP | RESET |
| --- | --- | --- | --- |
| IDLE | RUNNING | Rejected | IDLE |
| RUNNING | Rejected | STOPPED | Rejected |
| STOPPED | RUNNING | Rejected | IDLE |
| FAULT | Rejected | Rejected | IDLE |

![Fault telemetry with zero motor speed and a rejected Start command](docs/screenshots/fault-detected.png)

[Stopped machine](docs/screenshots/machine-stopped.png) · [Reset to IDLE after fault](docs/screenshots/fault-recovery.png) · [Viewer dashboard](docs/screenshots/viewer-dashboard.png)

### Run the automated checks

```sh
go test -race ./...
go vet ./...
python3 -m unittest discover -s simulator -v
node --check web/dashboard.js
```

GitHub Actions runs the unit tests and starts a fresh Compose stack for integration checks. The smoke test verifies role boundaries, WebSocket authentication and origin checks, persisted live readings, fault recovery, and logout. The audit check verifies recorded denials and the relationship between a command request and its outcome.

To reproduce the integration checks locally alongside the demo:

```sh
export COMPOSE_PROJECT_NAME=meddevice-validation MEDDEVICE_PORT=8081
export MEDDEVICE_ORIGIN=http://localhost:8081 FAULT_AFTER_SAMPLES=8
./scripts/init-env.sh
docker compose up --build -d --wait
set -a
. ./.env
set +a
python3 -m venv .venv
. .venv/bin/activate
python -m pip install websockets==15.0.1
python scripts/smoke.py
./scripts/check-audit.sh
docker compose down -v
```

The last command deletes only the isolated validation project's database volume when `COMPOSE_PROJECT_NAME` is set as shown.

![Recorded output from the Python manufacturing tests, Go race tests, Compose smoke test, and audit check](docs/screenshots/manufacturing-validation.png)

## Security and limitations

This local demo uses synthetic telemetry and account names. It contains no patient information and makes no HIPAA compliance claim. Its role checks, authentication, and audit trail illustrate technical safeguards described by HHS. [HHS summary of the HIPAA Security Rule](https://www.hhs.gov/hipaa/for-professionals/security/laws-regulations/index.html)

- HTTP is published on loopback. PostgreSQL and gRPC stay on the Compose network. Demo transport uses plaintext HTTP and gRPC.
- The API bounds incoming data, checks browser origin, and uses parameterized SQL and database constraints. Audit records omit credential values. A command request is written before dispatch, and the result shares its operation ID.
- Firmware and machine control run entirely in a normal Python process. Sensor ranges and faults are fictional. The demo has no embedded code, physical hardware connections, or real-time safety guarantees.
- The MVP supports one synthetic device and one backend. Firmware state resets when the simulator restarts. Disconnected samples can be lost. Logout clears the browser cookie while issued JWTs remain valid until they expire. Command dispatch and audit outcomes can diverge during an outage.

**Potential future work** · TLS and device-specific identities, server-side session revocation, command idempotency, and audit retention with tamper detection.
