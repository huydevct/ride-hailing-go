# Ride-hailing Backend (Go): Roadmap

> Hệ thống gọi xe kiểu Grab/Uber, tập trung vào 3 bài toán khó: **tìm kiếm không gian (geospatial search)**, **ghép cặp khách – tài xế (matching)** và **xử lý đồng thời cao (high concurrency)**.
> Theo cùng phong cách với `ticket-booking`: mọi tuyên bố trong README đều phải có test hoặc benchmark chứng minh, mỗi quyết định thiết kế lớn có một ADR.

Module: `github.com/huydevct/ride-hailing-go`

---

## 1. Mục tiêu đo được (definition of done)

| Chỉ số | Mục tiêu | Cách chứng minh |
|---|---|---|
| Ghi vị trí tài xế | **≥ 10.000 update/s** (50k tài xế gửi mỗi 5 giây) trên 1 node location, p99 < 20 ms | `make loadtest-location` (k6 / Go simulator) |
| Tìm tài xế gần | p99 **< 10 ms** cho bán kính 3 km, 50k tài xế online | benchmark Redis GEO vs H3 (ADR) |
| Thời gian ghép cặp | p95 **< 2 giây** từ lúc khách gọi xe đến lúc có tài xế nhận | `make demo` + metrics `match_latency_seconds` |
| Không gán trùng | **0 tài xế bị gán cho 2 chuyến cùng lúc** với 5.000 khách gọi đồng thời | `make loadtest-contention` |
| Chịu lỗi | Kill matching service giữa lúc đang gửi offer → mọi chuyến đều kết thúc ở trạng thái hợp lệ (đã gán hoặc huỷ và hoàn tiền giữ chỗ) | `make chaos-matching` |
| Điểm nóng | Kịch bản "tan concert": 3.000 khách trong 1 ô H3 trong 1 phút → hệ thống không sập, surge tăng đúng | `make loadtest-hotspot` |

---

## 2. Kiến trúc dự kiến

```mermaid
flowchart LR
  driver([Driver app / simulator]) -- WebSocket: GPS mỗi 3–5s --> loc[location-svc]
  rider([Rider app / simulator]) -- REST --> api[trip-api]
  loc --> valkey[(Valkey: GEO / H3 cells<br/>vị trí mới nhất + trạng thái tài xế)]
  loc -- driver.location (sample) --> kafka[(Redpanda)]
  api --> pg[(PostgreSQL + PostGIS<br/>trips, drivers, riders)]
  api -- trip.requested (outbox) --> kafka
  kafka --> match[matching-svc]
  match --> valkey
  match -- offer --> rt[realtime-gw<br/>WebSocket]
  rt --> driver
  rt --> rider
  match -- trip.assigned --> kafka
  kafka --> api
  kafka --> pricing[pricing-svc<br/>surge theo ô H3]
  pricing --> valkey
```

| Service | Vai trò |
|---|---|
| `location-svc` | Nhận GPS qua WebSocket, chỉ giữ **vị trí mới nhất** trong Valkey (không ghi DB mỗi lần update), lấy mẫu lịch sử đẩy vào Kafka. |
| `trip-api` | REST cho khách: báo giá, gọi xe (Idempotency-Key), huỷ, theo dõi chuyến. Máy trạng thái chuyến đi lưu ở Postgres, sự kiện đi qua transactional outbox. |
| `matching-svc` | Tìm ứng viên theo vòng mở rộng, chấm điểm, **giữ chỗ tài xế nguyên tử**, gửi offer có timeout, thử tài xế tiếp theo khi bị từ chối. |
| `realtime-gw` | WebSocket fan-out cho khách và tài xế (offer, vị trí tài xế trên đường tới, trạng thái chuyến). |
| `pricing-svc` | Tính cung/cầu theo ô H3 trong cửa sổ trượt → hệ số surge; ước tính ETA và giá. |
| `simulator` | Bot tài xế chạy theo tuyến đường và bot khách gọi xe theo phân phối thực tế (giờ cao điểm, điểm nóng). |

**Stack:** Go, PostgreSQL + PostGIS (pgx, sqlc, goose), Valkey (GEO, Lua), Redpanda (franz-go), gRPC + Protobuf (buf), WebSocket, Uber H3 (`h3-go`), OpenTelemetry, Prometheus, Grafana, k6, Docker, Kubernetes (k3s, Argo CD). Hạ tầng và CI dùng lại từ `ticket-booking`.

---

## 3. Các quyết định thiết kế cần viết ADR

1. **Chỉ mục không gian:** Redis `GEOSEARCH` vs ô **H3** (resolution 8–9) trong Valkey vs PostGIS. Benchmark cả 3 với 50k tài xế. Dự kiến: H3 + Valkey cho vị trí nóng, PostGIS cho lịch sử và báo cáo.
2. **Đường ghi vị trí:** giữ vị trí mới nhất trong bộ nhớ hoặc Valkey, không ghi Postgres mỗi lần update. Lịch sử lấy mẫu qua Kafka (có thể đẩy sang ClickHouse).
3. **Chia shard theo thành phố hoặc vùng:** partition key của Kafka và key Valkey có prefix theo city, để mở rộng ngang.
4. **Giữ chỗ tài xế nguyên tử:** Lua script `available → reserved(trip_id, ttl)` kèm fencing token, để 2 matcher không giữ cùng một tài xế.
5. **Vòng đời offer:** gửi offer cho từng tài xế, timeout 10 giây, từ chối hoặc hết giờ thì nhả chỗ và thử ứng viên tiếp theo. Ghi lại số offer cho mỗi chuyến.
6. **Thuật toán ghép cặp:** v1 greedy (gần nhất / ETA thấp nhất) → v2 **batch matching** theo cửa sổ 2 giây (Hungarian hoặc min-cost) để tối ưu toàn cục. So sánh tổng thời gian đón khách.
7. **Máy trạng thái chuyến:** `requested → matching → driver_assigned → driver_arrived → in_progress → completed / cancelled`. Chuyển trạng thái dùng optimistic concurrency (cột `version`).
8. **Idempotency:** `POST /v1/trips` có Idempotency-Key; consumer idempotent (bảng inbox); retry topic + DLQ.
9. **Surge pricing:** cung/cầu theo ô H3 trong cửa sổ 5 phút, có trần và làm mượt (smoothing) để giá không nhảy liên tục.
10. **ETA:** v1 haversine × hệ số đường; v2 (tuỳ chọn) dùng OSRM với dữ liệu OpenStreetMap của Hà Nội.
11. **Backpressure:** giới hạn tốc độ update vị trí theo tài xế, bỏ update cũ (so timestamp), xử lý tài xế mất kết nối (TTL heartbeat).

---

## 4. Lộ trình theo giai đoạn

### Phase 0: Khung dự án (≈ 3 ngày)
- [ ] `go.work` monorepo: `services/{location,trip,matching,realtime,pricing}`, `pkg/`, `proto/`, `simulator/`
- [ ] `compose.yaml`: Postgres + PostGIS, Valkey, Redpanda, Prometheus, Grafana, Tempo
- [ ] Makefile (`up`, `app-up`, `test`, `lint`, `demo`), CI GitHub Actions (lint, test, govulncheck, buf breaking)
- [ ] Bộ khung OpenTelemetry, log có cấu trúc, lỗi theo RFC 9457 (copy từ `ticket-booking/pkg`)

### Phase 1: Location service + simulator (≈ 1 tuần)
- [ ] WebSocket ingest; xác thực tài xế bằng JWT
- [ ] Lưu vị trí mới nhất vào Valkey; bỏ update cũ; TTL heartbeat → tự chuyển tài xế sang offline
- [ ] `GET /v1/drivers/nearby?lat&lng&radius` (nội bộ)
- [ ] Simulator: N tài xế chạy theo polyline thật ở Hà Nội
- [ ] **Benchmark và ADR-1:** Redis GEO vs H3 vs PostGIS (p50/p99, CPU, RAM)
- [ ] Load test 10k update/s

### Phase 2: Trip API + ghép cặp cơ bản (≈ 1 tuần)
- [ ] Schema Postgres: riders, drivers, trips, trip_events; migration bằng goose; truy vấn bằng sqlc
- [ ] Báo giá → gọi xe (idempotent) → outbox `trip.requested`
- [ ] Matching v1: tìm theo vòng mở rộng (1 → 2 → 3 km), chọn tài xế gần nhất, **giữ chỗ nguyên tử bằng Lua**
- [ ] Máy trạng thái + optimistic concurrency
- [ ] **Load test tranh chấp:** 5.000 khách gọi cùng lúc, 1.000 tài xế → 0 tài xế bị gán trùng

### Phase 3: Offer, realtime, trải nghiệm chuyến đi (≈ 1 tuần)
- [ ] Gửi offer qua `realtime-gw`; nhận/từ chối/timeout; thử ứng viên tiếp theo
- [ ] Khách theo dõi vị trí tài xế đang tới (WebSocket); tài xế báo đã tới, bắt đầu, kết thúc chuyến
- [ ] Huỷ chuyến từ cả 2 phía (có phí huỷ theo thời điểm)
- [ ] `make demo`: 1 khách, 3 tài xế, tài xế 1 từ chối, tài xế 2 nhận → quay GIF cho README

### Phase 4: Matching thông minh + giá (≈ 1–1,5 tuần)
- [ ] Batch matching theo cửa sổ 2 giây; so sánh với greedy (tổng ETA đón khách, tỉ lệ ghép thành công)
- [ ] Chấm điểm tài xế: ETA, rating, tỉ lệ nhận chuyến, hướng di chuyển
- [ ] Surge theo ô H3, có smoothing và trần; hiển thị heatmap trên Grafana
- [ ] ETA v1; (tuỳ chọn) OSRM

### Phase 5: Độ tin cậy + chaos (≈ 1 tuần)
- [ ] Consumer idempotent (inbox), retry topic + DLQ, partition theo `trip_id`
- [ ] Chaos: kill `matching-svc` giữa offer; kill Valkey primary; tài xế rớt mạng hàng loạt
- [ ] Kịch bản điểm nóng "tan concert"
- [ ] SLO: thời gian ghép cặp, tỉ lệ ghép thành công; cảnh báo burn-rate (unit test cho rule)

### Phase 6: Production + tài liệu (≈ 1 tuần)
- [ ] Kustomize + Argo CD trên k3s (dùng lại cluster `ticket-booking`), HPA cho `location-svc` theo số kết nối
- [ ] NetworkPolicy, image distroless, ký image bằng cosign
- [ ] README có bảng **Measured**, sơ đồ kiến trúc, GIF demo; `docs/adr/`, `docs/runbooks.md`

**Tổng thời gian ước tính:** 6–7 tuần (làm ngoài giờ).

---

## 5. Ngoài phạm vi
- Thanh toán (đã làm trong `ticket-booking`; chỉ mock "giữ tiền / thanh toán").
- App mobile, bản đồ UI (chỉ có trang web debug đơn giản và Grafana).
- Chỉ đường turn-by-turn.

## 6. Bullet dự kiến cho CV (điền số thật sau khi đo)
- Built a ride-hailing backend in Go: H3/Valkey geospatial index ingesting **X k location updates/s**, nearby-driver search p99 **Y ms**.
- Matching with atomic driver reservation (**0 double-assigned** under N concurrent requests), offer/timeout re-dispatch, batch matching that cut average pickup ETA by **Z%**.
- Trip state machine with outbox + idempotent consumers; chaos-tested on k3s + Argo CD with surge pricing per H3 cell.
