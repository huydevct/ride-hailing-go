# Database

Hệ thống có hai kho dữ liệu: **Postgres 17 + PostGIS 3.5** là nguồn sự thật, **Valkey 8** giữ trạng thái sống và hàng đợi. Phần này mô tả từng bảng, từng index và lý do tồn tại của nó, sau đó là toàn bộ key và Lua script trong Valkey.

## Phần A: Postgres

### Sơ đồ quan hệ

```mermaid
erDiagram
  riders ||--o{ trips : "đặt"
  drivers ||--o{ trips : "chở (nullable)"
  trips ||--o{ trip_events : "lịch sử trạng thái"
  trips ||--o{ trip_offers : "offer"
  drivers ||--o{ trip_offers : "nhận"
  riders ||--o{ idempotency_keys : ""
  trips ||--|| idempotency_keys : ""
  drivers ||--o{ driver_location_samples : "(không FK)"

  riders { bigint id PK; string name; string phone UK; float rating }
  drivers { bigint id PK; string phone UK; string vehicle_plate UK; float rating; bigint offers_received; bigint offers_accepted }
  trips { bigint id PK; bigint rider_id FK; bigint driver_id FK; string status; bigint version; bigint fare; string hold_status }
  trip_offers { bigint id PK; bigint trip_id FK; bigint driver_id FK; string status; bigint fence; timestamp expires_at }
  trip_events { bigint id PK; bigint trip_id FK; string from_status; string to_status; string actor }
  outbox_events { bigint id PK; string type; jsonb payload; timestamp claimed_until; timestamp published_at }
  inbox_events { string consumer PK; bigint event_id PK }
  idempotency_keys { bigint id PK; bigint rider_id FK; string key; string request_hash; bigint trip_id FK }
  driver_location_samples { bigint id PK; bigint driver_id; geography location; timestamptz recorded_at }
```

### Schema `extensions`

Migration `enable_postgis` chạy **ngoài transaction** (`NoTransaction`):

```sql
CREATE SCHEMA IF NOT EXISTS extensions;
CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions;
```

Vì vậy `DATABASE_URL` **phải** có `search_path=public,extensions`. Lý do không cài PostGIS vào `public`: lệnh `migrate:fresh` xoá mọi bảng và view trong `public`, trong đó có view của PostGIS (`geography_columns`…), và sẽ lỗi. Tách PostGIS ra schema riêng để `public` chỉ chứa bảng của ứng dụng ([ADR-015](adr/0015-postgis-in-extensions-schema.md)).

### `riders`, `drivers`

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `phone` | varchar UNIQUE | Định danh đăng nhập (chưa có luồng OTP) |
| `rating` | double, mặc định 5,0 | Dùng khi chấm điểm ghép cặp |
| `drivers.vehicle_plate` | varchar UNIQUE | |
| `drivers.vehicle_type` | varchar, mặc định `car` | |
| `drivers.offers_received`, `offers_accepted` | bigint | Bộ đếm để tính tỉ lệ nhận chuyến; tăng trong transaction của `makeOffer` và `Accept` |

### `trips`

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `rider_id` | FK riders | |
| `driver_id` | FK drivers, nullable | Null khi chưa gán, và bị xoá về null khi tài xế huỷ |
| `city` | varchar(16) | Shard key ([ADR-003](adr/0003-city-sharding.md)) |
| `status` | varchar(32) + CHECK | `requested, matching, driver_assigned, driver_arrived, in_progress, completed, cancelled` |
| `version` | bigint, mặc định 1 | Optimistic concurrency; tăng 1 mỗi lần `Transition` |
| `pickup_lat/lng`, `dropoff_lat/lng` | double | |
| `pickup_cell` | varchar(16) | Ô H3 res 8 của điểm đón (surge, báo cáo) |
| `distance_m`, `duration_s` | bigint | Theo ETA v1 lúc báo giá |
| `surge`, `fare`, `currency` | double, bigint, char(3) | Chốt từ quote; `fare` tính bằng VND |
| `offers_count` | bigint | Số offer đã gửi cho chuyến này (SLI) |
| `hold_status` | varchar(16) | `held → captured | released` |
| `cancellation_fee`, `cancelled_by`, `cancel_reason` | | |
| `requested_at`, `assigned_at`, `arrived_at`, `started_at`, `completed_at`, `cancelled_at` | timestamp | Dùng để đo SLI (`report:dispatch`) |

Index và ràng buộc:

| Tên | Định nghĩa | Vì sao |
|---|---|---|
| `trips_one_active_trip_per_driver` | `UNIQUE (driver_id) WHERE status IN ('driver_assigned','driver_arrived','in_progress')` | **Lớp chống gán trùng cuối cùng.** Valkey có sai thế nào thì Postgres cũng không cho một tài xế có 2 chuyến active |
| `trips_one_open_trip_per_rider` | `UNIQUE (rider_id) WHERE status NOT IN ('completed','cancelled')` | Một khách chỉ có một chuyến đang mở; trả 409 `ErrOpenTrip` |
| `trips_status_check` | `CHECK (status IN (…))` | Không ghi được trạng thái rác |
| `(status, updated_at)` | btree | Recovery: tìm chuyến `matching` không đổi từ lâu |
| `(rider_id, created_at)` | btree | Lịch sử chuyến của khách |

### `trip_events`

Mỗi `Transition` ghi một dòng: `from_status` (null cho dòng đầu tiên), `to_status`, `actor` (`rider|driver|dispatcher|system`), `note` (ví dụ lý do huỷ). Index `(trip_id, id)`. Đây là audit log đầy đủ của chuyến, đồng thời dùng để tính độ trễ từng giai đoạn:

```sql
-- requested → matching mất bao lâu?
SELECT percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM e.created_at - t.requested_at))
FROM trips t JOIN trip_events e ON e.trip_id = t.id AND e.to_status = 'matching';
```

### `trip_offers`

| Cột | Ghi chú |
|---|---|
| `status` | `pending, accepted, declined, expired, cancelled` |
| `fence` | Fencing token của reservation trong Valkey tạo ra offer này. `Accept` truyền fence cho Lua `assign` |
| `eta_seconds`, `distance_m`, `score` | Lý do dispatch chọn tài xế này (để phân tích, debug) |
| `expires_at` | `created_at + 10s` |
| `responded_at` | Lúc accept/decline/expire/cancel |

| Index | Vì sao |
|---|---|
| `UNIQUE (trip_id, driver_id)` | Không offer cùng một chuyến cho cùng một tài xế hai lần |
| `trip_offers_one_pending_per_trip`: `UNIQUE (trip_id) WHERE status='pending'` | Mỗi chuyến tại một thời điểm chỉ chờ một tài xế |
| `(status, expires_at)` | Recovery: tìm offer pending quá hạn |
| `(driver_id, status)` | `GET /driver/offers` |

### `outbox_events`, `inbox_events`, `idempotency_keys`

| Bảng | Cột chính | Index |
|---|---|---|
| `outbox_events` | `aggregate_type`, `aggregate_id`, `type` (`trip.matching`, `offer.created`…), `payload jsonb`, `created_at`, `claimed_until`, `published_at` | **Partial** `(id) WHERE published_at IS NULL`: relay chỉ quét phần chưa publish, index không phình theo lịch sử |
| `inbox_events` | `consumer`, `event_id`, `processed_at` | PK `(consumer, event_id)` dùng cho `INSERT … ON CONFLICT DO NOTHING` |
| `idempotency_keys` | `rider_id`, `key`, `request_hash` (sha256 của quote_id), `trip_id` | `UNIQUE (rider_id, key)` |

**Dọn dẹp:** outbox đã publish và inbox cũ hơn vài ngày có thể xoá định kỳ. Việc này chưa tự động hoá; xem [runbooks.md](runbooks.md#dọn-outbox--inbox).

### `driver_location_samples`

```sql
CREATE TABLE driver_location_samples (
  id bigserial PRIMARY KEY,
  driver_id bigint NOT NULL,          -- không FK: ghi theo lô, không muốn khoá drivers
  trip_id bigint NULL,
  location geography(Point, 4326) NOT NULL,
  heading real NULL,
  speed_kmh real NULL,
  recorded_at timestamptz NOT NULL
);
CREATE INDEX … USING gist (location);
CREATE INDEX … (driver_id, recorded_at);
```

Ví dụ truy vấn báo cáo: "tài xế nào đã đi qua bán kính 500 m quanh Hồ Gươm trong 1 giờ qua":

```sql
SELECT DISTINCT driver_id FROM driver_location_samples
WHERE recorded_at > now() - interval '1 hour'
  AND ST_DWithin(location, ST_SetSRID(ST_MakePoint(105.8522, 21.0287), 4326)::geography, 500);
```

Với khối lượng lớn nên partition theo ngày (`PARTITION BY RANGE (recorded_at)`) và đặt retention, hoặc đẩy sang ClickHouse như ROADMAP gợi ý.

### Bảng của framework

`migrations`, `cache`, `cache_locks` (store cache `database`; app dùng `CACHE_STORE=redis` nên hai bảng này gần như trống), `jobs` (chỉ dùng khi `QUEUE_CONNECTION=database`), `job_batches`, `job_batch_jobs`, `failed_jobs` (job thất bại hết số lần retry được lưu ở đây: `go run . queue:failed`, `queue:retry`).

### Pool kết nối

Mỗi tiến trình có một pool `DB_MAX_CONNECTIONS` (mặc định của framework là 10; app đặt 50 ở local, 20 cho api/worker và 5 cho location trên k8s). **Pool 10 là nút thắt đã đo được**: với 5.000 khách đặt xe đồng thời, p50 request → assigned là 6,7 s; nâng lên 50 thì còn 4,0 s. Công thức giới hạn:

```
Σ (replicas × DB_MAX_CONNECTIONS) + migrate + kết nối admin  <  max_connections (compose/k3s đặt 300)
```

Khi có nhiều pod hơn nên đặt PgBouncer (transaction mode) phía trước. Ứng dụng không dùng prepared statement giữ qua nhiều transaction, nên tương thích với transaction mode.

---

## Phần B: Valkey

Mọi key của ứng dụng có tiền tố `rh:{<city>}`. Phần `{…}` là **hash tag**: trong Valkey Cluster, mọi key của một thành phố rơi vào cùng một slot, nên Lua script chạm nhiều key (driver hash + GEO + ZSET) vẫn hợp lệ ([ADR-003](adr/0003-city-sharding.md)).

### Key

| Key | Kiểu | TTL | Nội dung |
|---|---|---|---|
| `rh:{hn}:driver:<id>` | HASH | — | `status`, `lat`, `lng`, `ts` (ms, của client), `heading`, `speed`, `recv` (ms, lần update được nhận gần nhất), `seen` (ms, heartbeat), `rating`, `accept`, `fence`, `trip` |
| `rh:{hn}:geo:available` | GEO (ZSET) | — | **Chỉ** tài xế `available` có vị trí |
| `rh:{hn}:heartbeats` | ZSET | — | member = driver id, score = `seen` |
| `rh:{hn}:reservations` | ZSET | — | member = driver id, score = hạn của reservation (ms) |
| `rh:{hn}:quote:<uuid>` | STRING (JSON) | 5 phút | Quote đã chốt giá |
| `rh:{hn}:demand:<YYYYMMDDHHmm>` | HASH | 15 phút | cell → số chuyến đặt trong phút đó |
| `rh:{hn}:surge` | HASH | — | cell → hệ số (chỉ các ô > 1) |
| `rh:{hn}:matching:<trip>` | STRING | 15 s | Khoá: một vòng ghép mỗi chuyến |
| `rh:{hn}:retry:<trip>` | STRING | 3 s | Gộp các chuỗi retry trùng nhau |
| `rh:{hn}:lock:<tick>` | STRING | ≈ chu kỳ | Khoá tick (`dispatch-recovery`, `surge`) |
| `queues:{default}`, `…:delayed`, `…:reserved`, `…:payloads`, `…:attempts`, `…:notify` | LIST / ZSET / HASH | — | Queue của Laravel for Go: danh sách job sẵn sàng, job hẹn giờ (score = thời điểm chạy), job đang được worker giữ (score = hạn lease; worker chết thì job được giao lại khi lease hết), payload, số lần thử |
| (DB `REDIS_CACHE_DB`) | | | Cache của framework |

### Máy trạng thái của tài xế

```mermaid
stateDiagram-v2
  [*] --> offline
  offline --> available: goOnline
  available --> offline: goOffline / expire (mất heartbeat 30s)
  available --> reserved: reserve (fence++)
  reserved --> on_trip: assign (trip + fence khớp)
  reserved --> available: release (decline / expire / huỷ / sweep 20s)
  on_trip --> available: release fence=0 (hoàn thành / huỷ)
```

Tập `geo:available` luôn bằng đúng `{tài xế có status = available và có vị trí}`. Mọi script chuyển trạng thái đều cập nhật hash và GEO set **trong cùng một lần thực thi**.

### Lua scripts (`fleet/scripts.go`)

| Script | KEYS | ARGV | Trả về | Logic |
|---|---|---|---|---|
| `updateLocation` | driver, geo, heartbeats | id, lat, lng, ts, heading, speed, now, min_interval | `{1, status, trip}`, `{-1}` stale, `{-2}` throttled | `ts ≤ ts cũ` thì stale; `now − recv < min` thì throttled; ngược lại HSET + ZADD heartbeat; GEOADD nếu available |
| `goOnline` | driver, geo, heartbeats | id, now, rating, accept | status | Đang bận thì giữ nguyên; ngược lại available + GEOADD nếu có vị trí |
| `goOffline` | driver, geo | id | status | Đang bận thì giữ nguyên; ngược lại offline + ZREM |
| `reserve` | driver, geo, reservations | id, trip, until | fence hoặc 0 | Chỉ khi available: `HINCRBY fence`, `status=reserved`, `trip`, ZREM geo, ZADD reservations |
| `assign` | driver, reservations | id, trip, fence | 1/0 | Chỉ khi `reserved`, `trip` khớp, `fence` khớp: `on_trip`, ZREM reservations |
| `release` | driver, geo, reservations | id, trip, fence | 1/0 | Chỉ khi `reserved|on_trip` và `trip` khớp, và `fence` khớp nếu ≠ 0: `available`, HDEL trip, ZREM reservations, GEOADD vị trí cuối |
| `expire` | driver, geo, heartbeats | id, cutoff | 1/0 | `seen ≥ cutoff` thì không làm gì (race); ZREM heartbeat; available thì offline + ZREM geo |

Vì sao dùng Lua thay vì `MULTI/WATCH`? Lua đọc và ghi trong một bước nguyên tử, chỉ tốn **một round-trip**, và không bao giờ phải retry khi tranh chấp. Với 10k update/s và 5.000 reserve đồng thời, `WATCH` sẽ làm số lần retry bùng nổ. Script được gọi qua `EVALSHA` (go-redis tự `SCRIPT LOAD` lại khi Valkey restart).

### Bền vững dữ liệu

| Dữ liệu | Mất khi Valkey restart không persistence? | Hệ quả |
|---|---|---|
| Vị trí / status tài xế | Có | Tài xế xuất hiện lại sau update kế tiếp (≤ 2 s). Tài xế đang `on_trip` mất trạng thái bận, nhưng **Postgres vẫn chặn gán trùng** bằng partial unique index |
| Quote | Có | Khách nhận 422 "quote expired" và xin báo giá lại |
| Demand / surge | Có | Surge về 1,0, tăng lại dần theo EWMA |
| **Queue** | Có | Job đang chờ bị mất; recovery sweep đẩy lại cho mọi chuyến kẹt trong vòng 5–15 s |

Ở local, compose tắt persistence cho nhanh. Trên k3s bật AOF `appendfsync everysec`, nên một lần restart mất tối đa khoảng 1 s dữ liệu.
