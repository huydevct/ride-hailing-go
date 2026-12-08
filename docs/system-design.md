# System design

Tài liệu này mô tả kiến trúc tổng thể của backend gọi xe: hệ thống gồm những tiến trình nào, dữ liệu nằm ở đâu, các thành phần nói chuyện với nhau ra sao, và vì sao lại thiết kế như vậy. Chi tiết từng luồng nằm ở [flows.md](flows.md), logic từng package nằm ở [code-walkthrough.md](code-walkthrough.md).

## 1. Bài toán

Một nền tảng gọi xe trong một thành phố (mặc định Hà Nội, `RIDE_CITY=hn`):

- **Tài xế** gửi vị trí GPS 1–2 giây/lần. Với 20k tài xế online, hệ thống phải nhận **≥ 10.000 update/giây**.
- **Khách** xin báo giá, đặt xe; hệ thống tìm tài xế gần nhất, gửi **offer** cho từng người, chờ tối đa 10 giây; người đó từ chối hoặc hết giờ thì chuyển cho người tiếp theo.
- **Bất biến quan trọng nhất:** một tài xế **không bao giờ** bị gán cho hai chuyến cùng lúc, kể cả khi 5.000 khách đặt xe đồng thời hoặc worker bị `kill -9` giữa chừng.
- Giá có **surge** theo cung/cầu từng ô H3, được làm mượt và có trần.
- Khách nhận cập nhật realtime (trạng thái chuyến, vị trí tài xế); tài xế nhận offer realtime.

## 2. Tổng quan kiến trúc

```mermaid
flowchart LR
  subgraph Clients
    RA[Rider app]
    DA[Driver app]
  end

  subgraph Edge["Cloudflare / Ingress"]
    E1[api.example.com]
    E2[ws.example.com]
  end

  subgraph App["Một binary Go: ./app"]
    API["api<br/>serve<br/>REST /api/v1"]
    LOC["location<br/>serve<br/>WS /ws/driver"]
    W["worker × N<br/>queue:work<br/>+ ticks"]
    RV["reverb<br/>reverb:start<br/>Pusher protocol"]
  end

  subgraph Data
    PG[("Postgres 17<br/>+ PostGIS")]
    VK[("Valkey 8<br/>GEO · Lua · queue")]
  end

  RA -- HTTPS --> E1 --> API
  DA -- HTTPS --> E1
  DA -- WSS GPS --> E1 --> LOC
  RA & DA -- WSS subscribe --> E2 --> RV

  API --> PG & VK
  LOC --> VK
  LOC -. "mẫu lịch sử (batch 2s)" .-> PG
  W --> PG & VK
  W -- broadcast --> RV
  API -- "/broadcasting/auth" --- RA
```

Toàn bộ hệ thống là **một binary Go duy nhất** viết bằng [Laravel for Go](https://laravel.com/go) (`go.laravel.com` v0.2.0). Cùng một image được chạy với các vai trò khác nhau:

| Vai trò | Lệnh | Tương ứng trong ROADMAP | Việc làm |
|---|---|---|---|
| `api` | `app serve` | trip-api, pricing | REST cho rider/driver, `/broadcasting/auth`, API nội bộ |
| `location` | `app serve` | location-svc | WebSocket `/ws/driver` nhận GPS, ghi Valkey, lấy mẫu lịch sử |
| `worker` | `app queue:work --sleep=0 --concurrency=32` | matching-svc + consumers | Ghép cặp, hết hạn offer, phát sự kiện realtime; tick outbox relay, recovery, surge |
| `reverb` | `app reverb:start` | realtime-gw | WebSocket server theo giao thức Pusher cho rider/driver subscribe |
| `migrate` | `app migrate --force` | — | Job chạy một lần mỗi release |

`api` và `location` là **cùng một lệnh** `serve`. Chúng được tách thành hai Deployment chỉ để scale và drain độc lập: hàng chục nghìn socket sống lâu không nên chung pod với REST ngắn hạn. Ingress định tuyến `/ws/driver` sang `location`, còn lại sang `api`.

> Vì sao không làm 5 microservice như ROADMAP? Xem [ADR-012](adr/0012-modular-monolith.md). Tóm tắt: ranh giới giữa các domain vẫn được giữ bằng package (`fleet`, `dispatch`, `rides`, `pricing`, `outbox`), còn phần giao tiếp liên tiến trình (outbox → queue) vẫn giống hệt bản phân tán. Nhờ vậy ta có các đặc tính quan trọng (at-least-once, idempotent consumer, fencing) mà không phải trả chi phí vận hành 5 service, Kafka và gRPC.

## 3. Dữ liệu nằm ở đâu

| Dữ liệu | Nơi lưu | Lý do |
|---|---|---|
| Vị trí mới nhất, trạng thái tài xế (`available/reserved/on_trip`), fence | **Valkey** hash `rh:{hn}:driver:<id>` | Ghi 10k/s; cần thao tác nguyên tử bằng Lua |
| Chỉ mục tìm tài xế rảnh gần nhất | **Valkey** GEO `rh:{hn}:geo:available` | `GEOSEARCH` theo bán kính, chỉ chứa tài xế rảnh ([ADR-001](adr/0001-spatial-index.md)) |
| Heartbeat, reservation hết hạn | **Valkey** ZSET | Sweep theo score là timestamp |
| Báo giá (TTL 5 phút), demand theo phút, surge theo ô H3 | **Valkey** | Dữ liệu ngắn hạn, tự hết hạn |
| Hàng đợi job | **Valkey** (driver `redis` của Laravel queue) | Thay Kafka ([ADR-013](adr/0013-queue-instead-of-kafka.md)) |
| Chuyến đi, offer, lịch sử trạng thái | **Postgres** | Nguồn sự thật; ràng buộc unique là lớp chống gán trùng cuối cùng |
| Outbox / inbox / idempotency key | **Postgres** | Ghi cùng transaction với thay đổi trạng thái ([ADR-008](adr/0008-idempotency-outbox-inbox.md)) |
| Lịch sử vị trí (1/6 mẫu) | **Postgres + PostGIS** `geography(Point)` | Báo cáo, replay; không nằm trên đường nóng ([ADR-002](adr/0002-location-write-path.md)) |

**Nguyên tắc:** Valkey giữ trạng thái *sống* và có thể dựng lại được: tài xế gửi vị trí tiếp theo là state quay lại trong vòng một heartbeat. Postgres giữ trạng thái *đúng*. Khi hai bên lệch nhau (ví dụ Valkey restart), Postgres thắng, và recovery sweep đưa Valkey về khớp với Postgres.

## 4. Các vòng lặp nền (ticks)

Laravel for Go có khái niệm *tick*: một hàm chạy định kỳ bên trong tiến trình. Các tick được khai báo trong `bootstrap/app.go`:

| Tick | Chu kỳ | Chạy ở | Khoá | Việc làm |
|---|---|---|---|---|
| `outbox-relay` | 100 ms | worker | không (dùng `SKIP LOCKED`) | Lấy tối đa 20 × 200 sự kiện outbox chưa publish, đẩy thành job `DeliverEvent` |
| `dispatch-recovery` | 5 s ± 1 s | worker | `rh:{hn}:lock:dispatch-recovery` (4 s) | Đẩy lại `MatchTrip`/`ExpireOffer` bị rơi, sweep reservation và heartbeat |
| `surge` | 15 s | worker | `rh:{hn}:lock:surge` (14 s) | Tính lại hệ số surge cho mọi ô H3 |
| `location-samples` | 2 s (và khi tắt) | server | không | Ghi buffer mẫu vị trí xuống PostGIS theo batch |

Mọi worker đều chạy tất cả tick. Tick nào cần chạy *một lần mỗi chu kỳ trên toàn cluster* thì lấy khoá `SET NX PX` trên Valkey. Relay không cần khoá vì nhiều relay song song nhận các tập dòng rời nhau nhờ `FOR UPDATE SKIP LOCKED`.

## 5. Các job trong queue

Mọi job dùng chung queue `default` ([ADR-014](adr/0014-single-queue-sleep-zero.md)):

| Job | Đẩy bởi | Tries / retry | Việc làm |
|---|---|---|---|
| `events.deliver` (`DeliverEvent`) | outbox relay | 5 lần, backoff 1 s, 5 s | Consumer duy nhất của outbox: đẩy `MatchTrip` khi cần, broadcast realtime. Có inbox nên chạy lại không sinh tác dụng phụ |
| `dispatch.match_trip` (`MatchTrip`) | DeliverEvent, retry, recovery | 3 lần, backoff 1 s | Một vòng ghép cặp cho một chuyến |
| `dispatch.expire_offer` (`ExpireOffer`) | `makeOffer` (delay 10 s), recovery | retry trong 1 phút | Đóng offer quá hạn, nhả tài xế |

## 6. Các cơ chế đảm bảo tính đúng

1. **Fencing token khi giữ chỗ tài xế** ([ADR-004](adr/0004-atomic-driver-reservation.md)). Lua `reserve` chỉ chuyển `available → reserved` và tăng `fence`. Lua `assign` chỉ thành công khi `status=reserved`, đúng `trip` và đúng `fence`. Một accept tới muộn, sau khi reservation đã bị nhả rồi giữ lại cho chuyến khác, sẽ thất bại.
2. **Partial unique index** `trips_one_active_trip_per_driver`. Kể cả khi Valkey mất dữ liệu, Postgres vẫn từ chối chuyến active thứ hai của cùng một tài xế.
3. **Optimistic concurrency** trên `trips.version` ([ADR-007](adr/0007-trip-state-machine.md)), kèm `SELECT … FOR UPDATE` theo một thứ tự khoá cố định: trip trước, offer sau.
4. **Một offer pending mỗi chuyến**: partial unique index `trip_offers_one_pending_per_trip`.
5. **Transactional outbox + inbox**: thay đổi trạng thái và sự kiện được commit cùng nhau. Relay có thể gửi lặp nhưng không làm mất sự kiện; consumer bỏ qua bản lặp.
6. **Idempotency-Key** khi đặt xe: retry trả lại đúng chuyến cũ (HTTP 200 thay vì 201).
7. **Recovery sweep**: mọi bước ghép cặp đều idempotent, nên đẩy lại một việc đang chạy là vô hại, còn đánh rơi việc thì không chấp nhận được.

Cả 7 cơ chế đều có test hoặc kịch bản chaos chứng minh, xem [testing-and-benchmarks.md](testing-and-benchmarks.md).

## 7. Mở rộng

| Thành phần | Cách scale | Giới hạn đã đo |
|---|---|---|
| `location` | Ngang (HPA theo CPU), sticky không cần | 1 pod ≈ 10k update/s với p99 6,6 ms (12 core dùng chung với load generator) |
| `api` | Ngang | Stateless |
| `worker` | Ngang | 1 → 4 worker: p95 request → assigned từ 3,9 s xuống 2,1 s (500 khách cùng lúc) |
| `reverb` | **1 replica** | Reverb tích hợp giữ state trong RAM. Muốn nhiều hơn thì thay bằng soketi + Redis adapter hoặc Pusher (xem [realtime.md](realtime.md)) |
| Valkey | Mọi key có hash tag `{city}` | Shard theo thành phố bằng Valkey Cluster mà Lua multi-key vẫn hợp lệ ([ADR-003](adr/0003-city-sharding.md)) |
| Postgres | Dọc + read replica cho báo cáo | `DB_MAX_CONNECTIONS` × số pod phải nhỏ hơn `max_connections` |

**Shard theo thành phố:** mỗi deployment phục vụ một `RIDE_CITY`. Thêm thành phố thì thêm một bộ Deployment với `RIDE_CITY=hcm`. Hai thành phố có thể dùng chung Postgres và Valkey Cluster vì key đã tách theo `{city}`.

## 8. Mô hình lỗi

| Sự cố | Hệ quả | Cơ chế hồi phục |
|---|---|---|
| Worker bị `kill -9` giữa vòng ghép cặp | Job mất, tài xế có thể kẹt ở `reserved` | Job chưa ack được queue giao lại; recovery đẩy lại `MatchTrip`; `SweepReservations` nhả reservation quá `FLEET_RESERVATION_TTL` (20 s) |
| Worker chết sau khi commit offer, trước khi đẩy `ExpireOffer` | Offer pending mãi | Job dispatch trong transaction chỉ được đẩy sau commit; recovery tìm offer quá hạn 3 s và đẩy lại `ExpireOffer` |
| Relay chết sau khi đẩy job, trước khi mark published | Sự kiện bị giao lặp | Lease `claimed_until` 30 s hết thì relay khác gửi lại; inbox bỏ qua bản lặp |
| Tài xế mất mạng | Vẫn nằm trong GEO set | `SweepHeartbeats` đưa tài xế `available` về `offline` sau 30 s |
| Valkey restart (mất dữ liệu) | Mất vị trí và queue | Vị trí quay lại sau 1 heartbeat; recovery quét Postgres và đẩy lại việc cho mọi trip kẹt ([runbooks.md](runbooks.md)) |
| Postgres failover | Request lỗi 5xx trong vài giây | Job retry; client retry với cùng Idempotency-Key |
| Reverb chết | Client mất realtime | Client fallback sang poll `GET /trips/{id}` và `GET /driver/offers`; trạng thái thật vẫn ở Postgres |

## 9. Bảo mật

- Rider/driver xác thực bằng **JWT HS256** (`identity.Issue/Parse`), claim `role` + `city`, guard tách riêng `identity.Rider` và `identity.Driver`. Token rider không dùng được cho API tài xế và ngược lại.
- API `/api/v1/internal/*` yêu cầu header `X-Internal-Token` (so sánh constant-time) và bị chặn ở edge (Traefik/Cloudflare).
- Kênh realtime đều là **private**. `/broadcasting/auth` kiểm tra JWT: rider chỉ subscribe được `trips.{id}` của chuyến mình, driver chỉ subscribe được `drivers.{id}` của chính mình.
- Container chạy distroless, nonroot, root filesystem read-only, drop mọi capability. NetworkPolicy mặc định chặn hết.

## 10. Khác biệt so với ROADMAP

| ROADMAP | Bản triển khai | Lý do |
|---|---|---|
| Monorepo `go.work`, 5 service, gRPC/proto | 1 module, 1 binary, nhiều vai trò | [ADR-012](adr/0012-modular-monolith.md) |
| Redpanda/Kafka | Outbox → Laravel queue trên Valkey | [ADR-013](adr/0013-queue-instead-of-kafka.md) |
| sqlc + goose | Laravel model/query builder + migration Go | Framework được yêu cầu |
| ETA v2 bằng OSRM | Chỉ có v1 (haversine × 1,3, 25 km/h) | [ADR-010](adr/0010-eta.md) |
| Batch matching chạy live | Thuật toán Hungarian đã có và đã benchmark, live dispatch vẫn dùng greedy theo từng chuyến | [ADR-006](adr/0006-matching-algorithm.md) |
| Prometheus/Grafana/Tempo | OpenTelemetry tích hợp sẵn của framework (tắt mặc định), log có cấu trúc ra stderr | Bật bằng `OTEL_*` khi có collector |
