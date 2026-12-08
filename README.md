# Ride-hailing backend (Go)

Backend gọi xe kiểu Grab/Uber, viết bằng [Laravel for Go](https://laravel.com/go) (`go.laravel.com` v0.2.0), tập trung vào 3 bài toán khó: **tìm kiếm không gian**, **ghép cặp khách – tài xế** và **xử lý đồng thời cao**. Kế hoạch gốc nằm ở [ROADMAP.md](ROADMAP.md); tài liệu chi tiết nằm ở [docs/](docs/README.md).

## Measured

Mọi con số dưới đây được đo trên hệ thống thật (1 máy 12 core, load generator chạy cùng máy) và có thể tái lập bằng lệnh ở cột cuối. Chi tiết xem [docs/testing-and-benchmarks.md](docs/testing-and-benchmarks.md).

| Tuyên bố | Kết quả | Chứng minh |
|---|---|---|
| Ghi vị trí ≥ 10k update/s, p99 < 20 ms | **9.806 update/s, p99 6,57 ms**, 0 lỗi (20k WebSocket) | `make loadtest-location` |
| Tìm tài xế gần (50k tài xế) | Valkey GEO p99 **1,7 ms** (1 km) / 11,4 ms (3 km) | `make bench-geo` |
| Ghép cặp nhanh | Một chuyến: **281 ms** từ lúc đặt tới lúc gán; 500 khách cùng lúc: p95 **2,1 s** | `make demo`, `make loadtest-contention` |
| Không gán trùng tài xế | **0** với 5.000 khách đặt cùng lúc / 1.000 tài xế | `make loadtest-contention` |
| Chịu lỗi | `kill -9` mọi worker giữa lúc offer pending: **9/9 bất biến đạt** | `make chaos-matching` |
| Điểm nóng "tan concert" | 3.000 khách trong 3 s, 0 lỗi, surge tăng mượt 1,6 → 2,5 (trần 3,0) | `make loadtest-hotspot` |
| Batch matching | ETA đón **−11% đến −15%** so với greedy; giải trong < 0,1 ms | `make matching-compare` |

## Kiến trúc trong 30 giây

Một binary, bốn vai trò: `serve` (REST và WebSocket GPS), `queue:work` (ghép cặp, consumer, tick), `reverb:start` (realtime), `migrate`. Valkey giữ trạng thái sống của tài xế (GEO + Lua script nguyên tử có fencing token) và hàng đợi. Postgres + PostGIS là nguồn sự thật (state machine có `version`, partial unique index chống gán trùng, transactional outbox/inbox, lịch sử vị trí).

```
Driver ──WS GPS──► location ──Lua──► Valkey (GEO, trạng thái, fence)
Rider ──REST──► api ──TX──► Postgres (trips, offers, outbox) ──relay──► queue ──► worker
                                                                          │  MatchTrip: GEOSEARCH → rank → reserve → offer
Rider/Driver ◄──WS (Pusher)── reverb ◄──────────── broadcast ─────────────┘
```

Xem [docs/system-design.md](docs/system-design.md) và [docs/flows.md](docs/flows.md).

## Bắt đầu nhanh

```bash
cp .env.example .env
make up                    # Postgres+PostGIS, Valkey (Docker)
go run . key:generate
make migrate seed
make serve                 # terminal 1: http://127.0.0.1:8090
make worker                # terminal 2
make demo                  # terminal 3: 1 khách, 3 tài xế, trọn một chuyến
make test                  # 42 test
```

Yêu cầu: Go ≥ 1.27, trình biên dịch C (H3 dùng cgo), Docker. Mọi target: `make help`.

## Deploy

- Docker Compose: `make app-up`
- Kubernetes / k3s: `kubectl apply -k deploy/k8s/overlays/k3s`, xem [docs/deployment/kubernetes.md](docs/deployment/kubernetes.md)
- Sau Cloudflare (DNS proxy hoặc Tunnel): [docs/deployment/cloudflare.md](docs/deployment/cloudflare.md)

## Cấu trúc

```
bootstrap/  routes/  handlers/     app, routing, HTTP (Laravel for Go)
fleet/      trạng thái tài xế trong Valkey (Lua, GEO, sweep, lịch sử vị trí)
dispatch/   ghép cặp, offer, recovery, Hungarian
rides/      state machine chuyến đi, đặt xe idempotent, huỷ
pricing/    báo giá, surge H3
outbox/     transactional outbox + inbox
jobs/       consumer sự kiện
commands/   demo, load test, benchmark, chaos
deploy/     init Postgres, manifest k8s (kustomize)
docs/       tài liệu (tiếng Việt)
```
