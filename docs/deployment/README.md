# Deployment

| Tài liệu | Nội dung |
|---|---|
| Trang này | Chạy local, Docker Compose, image, biến môi trường, checklist production |
| [kubernetes.md](kubernetes.md) | Deploy lên Kubernetes / **k3s** bằng kustomize: kiến trúc, từng bước, nâng cấp, scale, rollback |
| [cloudflare.md](cloudflare.md) | Đặt hệ thống sau **Cloudflare**: DNS, proxy, TLS, WebSocket, Tunnel, WAF, rate limit |

## 1. Chạy local (không Docker cho app)

Yêu cầu: Go ≥ 1.27, trình biên dịch C (H3 dùng cgo: `gcc` hoặc `clang`), Docker cho Postgres và Valkey.

```bash
cp .env.example .env
make up                         # Postgres+PostGIS :55432, Valkey :56379
go run . key:generate           # điền APP_KEY vào .env
make migrate seed               # bảng + 20 rider, 50 driver

# 3 terminal:
make serve                      # API + /ws/driver  → http://127.0.0.1:8090
make worker                     # queue worker + ticks (relay, recovery, surge)
make reverb                     # tuỳ chọn: realtime (đặt BROADCAST_CONNECTION=reverb trong .env)

make demo                       # 1 rider + 3 driver chạy trọn một chuyến
```

`BROADCAST_CONNECTION=log` (mặc định ở `.env.example`) chỉ ghi sự kiện realtime ra log, không cần chạy Reverb.

`make test` chạy unit test và feature test trên database `ride_hailing_test` (do `deploy/postgres/init.sql` tạo) cùng Valkey DB 15/14. Phải dùng `-p 1` vì các package test dùng chung Valkey.

## 2. Docker Compose (toàn bộ hệ thống)

```bash
cp .env.example .env && go run . key:generate     # hoặc tự điền APP_KEY=base64:...
make app-up                                       # build image, migrate, rồi chạy api + 2 worker + reverb
curl localhost:8000/up
```

Profile `app` trong `compose.yaml` gồm `migrate` (chạy một lần, các service khác chờ nó xong), `api` (:8000), `worker` × 2, `reverb` (:8080). Biến kết nối (`DATABASE_URL`, `REDIS_URL`, `REVERB_HOST`) được ghi đè để trỏ tới tên service trong network của compose.

## 3. Image

`Dockerfile` build 2 stage:

1. `golang:1.27-bookworm`: `CGO_ENABLED=1` (bắt buộc vì H3 là thư viện C), `-trimpath -ldflags="-s -w"`, cache module và cache build bằng BuildKit.
2. `gcr.io/distroless/base-debian12:nonroot`: có glibc (H3 cần) nhưng không có shell hay package manager. Chạy với UID 65532.

Kết quả: **khoảng 22 MB**. Image chạy được mọi vai trò:

```bash
docker run --rm --env-file .env ride-hailing:dev serve
docker run --rm --env-file .env ride-hailing:dev queue:work --sleep=0 --concurrency=32
docker run --rm --env-file .env ride-hailing:dev reverb:start --host=0.0.0.0 --port=8080
docker run --rm --env-file .env ride-hailing:dev migrate --force
docker run --rm --env-file .env ride-hailing:dev list          # mọi lệnh
```

Build cho ARM (k3s trên Raspberry Pi hoặc Ampere): `docker buildx build --platform linux/amd64,linux/arm64 …`. Vì có cgo nên dưới QEMU build chậm; nên dùng runner ARM gốc.

CI (`.github/workflows/ci.yml`) chạy lint, test (service container Postgres+PostGIS và Valkey) và govulncheck. Trên `main`, CI build và push `ghcr.io/<repo>:<sha>`, rồi **ký image bằng cosign** (keyless, dùng OIDC của GitHub).

## 4. Biến môi trường

### Framework (Laravel for Go)

| Biến | Mặc định app | Ghi chú |
|---|---|---|
| `APP_KEY` | — | **Bí mật.** `go run . key:generate`. Dùng cho mã hoá và cookie của framework |
| `APP_ENV`, `APP_DEBUG` | `production`, `false` trong image | Không bật debug ở production |
| `SERVER_HOST`, `SERVER_PORT` | `0.0.0.0`, `8000` trong image | Local dùng 8090 |
| `SERVER_MAX_CONNECTIONS` | **65000** | Mặc định của framework là 8192, không đủ cho socket GPS |
| `SERVER_SHUTDOWN_TIMEOUT` | 25 (k8s) | Giây chờ request dở dang khi SIGTERM; nhỏ hơn `terminationGracePeriodSeconds` |
| `DATABASE_URL` | — | **Bí mật.** Phải có `search_path=public,extensions` |
| `DB_MAX_CONNECTIONS` | 50 local, 20 k8s, 5 location | Pool mỗi tiến trình ([database.md](../database.md#pool-kết-nối)) |
| `REDIS_URL`, `REDIS_DB`, `REDIS_CACHE_DB` | `0`, `1` | Queue/app dùng DB 0, cache dùng DB 1. Valkey Cluster chỉ có DB 0: khi đó đặt cả hai là 0 |
| `QUEUE_CONNECTION`, `CACHE_STORE` | `redis` | |
| `BROADCAST_CONNECTION` | `reverb` (prod), `log` (dev) | |
| `REVERB_APP_ID`, `REVERB_APP_KEY`, `REVERB_APP_SECRET` | | `SECRET` là **bí mật** |
| `REVERB_HOST`, `REVERB_PORT`, `REVERB_SCHEME` | `reverb`, `8080`, `http` | Địa chỉ **nội bộ** để app publish sự kiện |
| `LOG_CHANNEL`, `LOG_LEVEL` | `stderr`, `info` | Log JSON có cấu trúc |
| `OTEL_SDK_DISABLED` | `true` | Đặt `false` cùng `OTEL_EXPORTER_OTLP_ENDPOINT` khi có collector |

### Ứng dụng (`services/services.go`)

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `RIDE_CITY` | `hn` | Thành phố của deployment; nằm trong mọi key Valkey và claim JWT |
| `JWT_SECRET` | — | **Bí mật.** Khoá HS256 ký token rider/driver |
| `INTERNAL_TOKEN` | — | **Bí mật.** Header `X-Internal-Token` cho `/internal/*`; để trống thì API nội bộ **luôn bị khoá** |
| `DISPATCH_OFFER_TIMEOUT` | 10 | Giây tài xế có để trả lời offer |
| `DISPATCH_MATCH_DEADLINE` | 90 | Giây tối đa tìm tài xế trước khi huỷ `no_drivers_available` |
| `DISPATCH_RETRY_DELAY` | 3 | Giây giữa hai vòng khi không có ai |
| `DISPATCH_CANDIDATES` | 10 | Số ứng viên lấy mỗi vòng GEOSEARCH |
| `FLEET_HEARTBEAT_TTL` | 30 | Giây không có tín hiệu thì tài xế rảnh bị đưa về offline |
| `FLEET_MIN_UPDATE_MS` | 1000 | Khoảng tối thiểu giữa hai update vị trí được chấp nhận |
| `FLEET_SAMPLE_EVERY` | 6 | Lưu 1/N update vào lịch sử PostGIS |
| `FLEET_RESERVATION_TTL` | 20 | Giây tối đa một reservation tồn tại trước khi sweep nhả (phải > offer timeout) |
| `PRICING_BASE_FARE`, `PRICING_PER_KM`, `PRICING_PER_MINUTE`, `PRICING_MINIMUM_FARE` | 12000, 9000, 500, 20000 | VND |
| `PRICING_CANCELLATION_FEE` | 20000 | VND |
| `PRICING_H3_RESOLUTION` | 8 | Kích thước ô surge (8 tương ứng ô cạnh khoảng 0,46 km) |

## 5. Checklist production

- [ ] Sinh mới `APP_KEY`, `JWT_SECRET` (≥ 32 byte ngẫu nhiên), `INTERNAL_TOKEN`, `REVERB_APP_SECRET`, mật khẩu DB. Lưu bằng Secret / SOPS / External Secrets, **không commit**.
- [ ] Postgres có backup và PITR (managed, hoặc CloudNativePG + barman), `max_connections` đủ cho tổng pool.
- [ ] Valkey bật AOF (`appendfsync everysec`), `maxmemory-policy noeviction`. Queue nằm ở đây nên eviction sẽ làm mất job.
- [ ] `migrate --force` chạy như một bước riêng trước khi rollout.
- [ ] Ingress hoặc Tunnel định tuyến `/ws/driver` → `location`, `/api/v1/internal/*` bị chặn từ Internet.
- [ ] TLS đầu-cuối (Cloudflare Full (strict) + Origin Certificate, hoặc cert-manager).
- [ ] Reverb 1 replica, hoặc chuyển sang soketi/Pusher nếu cần HA ([realtime.md](../realtime.md)).
- [ ] Alert theo [runbooks.md](../runbooks.md#cảnh-báo-nên-có): tồn đọng outbox, độ dài queue, p95 match latency, `failed_jobs`.
- [ ] Chạy `make loadtest-contention` và `make chaos-matching` trên staging trước lần ra mắt đầu tiên.
