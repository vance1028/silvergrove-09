# Haijie Shipping Dispatch

A self-contained Go backend that orchestrates ocean-freight booking and dispatch
for thermal-sensitive cargo (energy-storage cabinets, power batteries, PV
components) on Haijie Shipping's "Burj Dubai" vessel. It models the full
**booking → pickup → port-collection → customs → loading** pipeline with
explicit business lead-times, bay-slot contention, standby-capacity release,
temperature control, and automatic failure recovery to the next voyage.

## Business rules implemented

- **40-minute confirmation window** — once a voyage's space-release notice is
  issued, operations must confirm each booking within 40 minutes or it is
  reassigned to the next voyage.
- **Five parallel workflow tracks** with deadlines:
  - Booking lock 36 h before cutoff (freight forwarder)
  - Terminal container entry 24 h before sailing
  - Customs arrival report 6 h before cutoff
- **Standby (候补) release** — the shipping company opens standby capacity only
  once the actual load rate reaches ≥ 90 %.
- **Thermal control** — storage cabinets are held at 18–25 °C; an out-of-range
  reading blocks loading.
- **Bay contention** — when two manufacturers target the same bay, the first to
  lock wins and the loser is frozen and reassigned to the next voyage.
- **Failure recovery** — any confirmation timeout, stage timeout or document
  gap triggers automatic reassignment. The original booking's frozen container
  quota is preserved until the successor voyage is confirmed.

## Project layout

```
cmd/server/            HTTP server entry point
internal/domain/       domain model: voyage, booking, workflow, events
internal/store/        JSON-file-backed persistence (concurrency boundary)
internal/service/      application orchestration + failure recovery
internal/transport/    HTTP API (net/http, Go 1.22+ routing)
internal/scheduler/    background timeout scanner
```

## Run

```bash
go run ./cmd/server
# listens on :49332, persists to /var/lib/shipping-dispatch/state.json
```

Override via flags or environment:

```bash
PORT=8080 DATA_FILE=./state.json go run ./cmd/server --scan-interval=15s
```

## Main HTTP API

| Method | Path | Description |
|--------|------|-------------|
| POST   | `/api/v1/voyages` | Schedule a voyage |
| GET    | `/api/v1/voyages` | List voyages |
| GET    | `/api/v1/voyages/{id}` | Voyage detail |
| POST   | `/api/v1/voyages/{id}/release` | Issue space-release notice |
| POST   | `/api/v1/voyages/{id}/standby` | Release standby capacity (≥90%) |
| POST   | `/api/v1/voyages/{id}/sail` | Mark voyage sailed |
| POST   | `/api/v1/bookings` | Create a booking |
| GET    | `/api/v1/bookings` | List bookings |
| GET    | `/api/v1/bookings/{id}` | Booking detail |
| POST   | `/api/v1/bookings/{id}/documents` | Attach a document |
| POST   | `/api/v1/bookings/{id}/distribute` | Distribute docs to forwarder/terminal/broker |
| POST   | `/api/v1/bookings/{id}/confirm` | Confirm within 40 min |
| POST   | `/api/v1/bookings/{id}/lock` | Lock a bay (freight forwarder) |
| POST   | `/api/v1/bookings/{id}/pickup` | Dispatch empty containers |
| POST   | `/api/v1/bookings/{id}/port` | Loaded-container entry |
| POST   | `/api/v1/bookings/{id}/customs` | Submit arrival report |
| POST   | `/api/v1/bookings/{id}/load` | Load cargo |
| POST   | `/api/v1/bookings/{id}/temperature` | Record storage temperature |
| POST   | `/api/v1/bookings/{id}/reassign` | Reassign to next voyage |
| GET    | `/api/v1/bookings/{id}/workflow` | Workflow state |
| GET    | `/api/v1/events` | Audit log |
| GET    | `/api/v1/health` | Health check |

### Example session

```bash
# 1. Schedule a voyage
curl -s -X POST localhost:49332/api/v1/voyages \
  -H 'Content-Type: application/json' \
  -d '{"vessel_name":"Burj Dubai","vessel_code":"HJD","voyage_number":"001W",
       "sailing_at":"2026-08-20T08:00:00Z","cutoff_at":"2026-08-19T18:00:00Z",
       "capacity":4,"standby_capacity":1}'

# 2. Release space (starts the 40-min window)
curl -s -X POST localhost:49332/api/v1/voyages/VY-1/release

# 3. Create a booking
curl -s -X POST localhost:49332/api/v1/bookings \
  -H 'Content-Type: application/json' \
  -d '{"manufacturer_name":"Yiwu Co","city":"Yiwu","voyage_id":"VY-1",
       "cargo_type":"energy_storage","dg_class":"9","container_count":2}'

# 4. Attach documents, distribute, confirm, lock...
```

## Test

```bash
go test -timeout=120s -count=1 ./...
```

Tests are self-contained (in-memory store, fake clock) and cover normal paths,
error paths, state transitions, bay-contention concurrency, timeout-driven
failure recovery, idempotency and temperature violations.

## Docker

The image builds for both amd64 and arm64. The final stage contains only the
compiled binary.

```bash
# Native build
docker build -t shipping-dispatch .

# Run on port 49332
docker run -p 49332:49332 shipping-dispatch

# Multi-arch build (amd64 + arm64)
docker buildx build --platform linux/amd64,linux/arm64 -t shipping-dispatch .
```
