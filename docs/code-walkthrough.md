# Đọc code: logic theo từng package

Tài liệu dẫn đường cho người mới đọc code: mỗi package làm gì, hàm nào quan trọng, và những chỗ *không hiển nhiên* vì sao lại viết như vậy. Luồng chạy từ đầu tới cuối xem [flows.md](flows.md).

## Bản đồ thư mục

```
main.go                     điểm vào: laravel.Run(bootstrap.Options())
bootstrap/app.go            cấu hình app: routes, middleware, DB, queue, jobs, commands, ticks, services
routes/                     api.go (REST), bare.go (WebSocket GPS), channels.go (auth kênh realtime)
handlers/<resource>/        mỗi resource một package, động từ CRUD (Index/Show/Store/Update)
identity/                   JWT cho rider/driver, guard, middleware X-Internal-Token
models/                     Rider, Driver, Trip (+ state machine), Offer, OutboxEvent, IdempotencyKey
services/                   tham số cấu hình đọc từ env (Services) và services.From(ctx)
fleet/                      trạng thái sống của tài xế trong Valkey: Lua, GEO, sweep, lịch sử vị trí
dispatch/                   ghép cặp: tìm, chấm điểm, giữ chỗ, offer, accept/decline/expire, recovery
rides/                      state machine chuyến đi: Transition, đặt xe idempotent, vòng đời, huỷ
pricing/                    báo giá, cước, surge theo H3
outbox/                     transactional outbox, relay, inbox
jobs/                       DeliverEvent (consumer duy nhất của outbox) + danh sách job
support/geo/                haversine, ETA, bearing, H3
simulator/                  client HTTP/WS giả lập rider/driver (dùng cho demo và load test)
commands/                   lệnh console: token:issue, demo, loadtest:*, bench:geo, matching:compare, report:dispatch, chaos:verify
database/                   migrations, factories, seeders
tests/                      helper + tests/feature (HTTP feature test với Postgres + Valkey thật)
deploy/                     init.sql cho Postgres, manifest Kubernetes (kustomize)
scripts/                    chaos-matching.sh
```

Quy tắc phụ thuộc (không có vòng):

```
handlers ─► dispatch ─► rides ─► outbox ─► models
   │           │          │
   │           └─► fleet ◄┘  pricing ─► fleet? (không: pricing đọc trực tiếp key GEO)
   └─► jobs ─► dispatch, rides
support/geo, services: lá, ai cũng dùng
```

---

## `bootstrap/app.go`

- `Options()` trả về toàn bộ cấu hình của Laravel for Go: `Routes` (API với prefix `/api/v1`, `Bare` cho WebSocket, `Channels`, health `/up`), `Middleware` (tin proxy trong dải IP private để lấy IP client thật sau Ingress/Cloudflare), driver `postgres`, migrations, seeders, commands, `Jobs: jobs.All`, `Ticks`, `Services: laravel.BuildServices(services.New)`.
- `configure`: queue Redis đặt `BlockFor = 1s`. Worker chặn trên `BLPOP` tối đa 1 s thay vì ngủ, và chạy với `--sleep=0` để job mới được nhận ngay ([ADR-014](adr/0014-single-queue-sleep-zero.md)).
- `Ticks`: 4 vòng lặp nền, mô tả ở [system-design.md §4](system-design.md#4-các-vòng-lặp-nền-ticks). `relayOutbox` gọi `outbox.Relay(ctx, 200, jobs.Deliver)` tối đa 20 lần và dừng sớm khi một batch trả về chưa đủ 200.

## `services/`

`Services` là struct cấu hình được dựng **một lần** khi khởi động, từ env (`services.New`), và lấy ra bằng `services.From(ctx)`. Mọi giá trị "ma thuật" (bán kính tìm kiếm, timeout offer, giá cước, TTL heartbeat…) đều nằm ở đây. Test có thể đổi chúng qua `.env.testing`. Danh sách biến môi trường đầy đủ xem [deployment/README.md](deployment/README.md#biến-môi-trường).

## `identity/`

- `Issue(ctx, role, id, ttl)` ký JWT HS256 với claim `sub=<id>`, `role=rider|driver`, `city`. `Parse(ctx, token, role)` từ chối token sai role hoặc sai city. Token của Hà Nội không dùng được ở deployment Sài Gòn.
- `Rider(r)` / `Driver(r)` là **guard** cho `auth.Via(...)`: đọc bearer token, parse, load model. Handler lấy user bằng `models.CurrentRider(r)` / `models.CurrentDriver(r)`.
- `Internal{}` là middleware cho `/internal/*`: so sánh `X-Internal-Token` bằng `subtle.ConstantTimeCompare`. Nếu `INTERNAL_TOKEN` rỗng thì **luôn từ chối** (fail closed).

## `models/`

- `trip.go`: `TripStatus` và `tripTransitions` (state machine), cùng `CanBecome`, `IsFinal`, `HasDriver`. `Trip` có cột `version` cho optimistic concurrency. `HoldStatus` gồm `held/captured/released`.
- `driver.go`: `AcceptanceRate()` = `(accepted + 8) / (received + 10)`, tức Bayesian prior 80% với trọng số 10 offer.
- `offer.go`: bảng `trip_offers`, trạng thái `pending/accepted/declined/expired/cancelled`, cột `fence` lưu fencing token của reservation tạo ra offer.
- `outbox.go`: `OutboxEvent` (`claimed_until`, `published_at`) và `IdempotencyKey`.

## `fleet/`: trạng thái sống của tài xế

Package này **không bao giờ chạm Postgres trên đường nóng**. Mọi chuyển trạng thái của tài xế là **một Lua script**, tức một round-trip nguyên tử.

| Hàm Go | Lua | Ghi chú |
|---|---|---|
| `UpdateLocation` | `updateLocation` | Trả `ErrStale` / `ErrThrottled`; trả `Update{Status, TripID}` cho ack |
| `GoOnline` / `GoOffline` | `goOnline` / `goOffline` | Không đổi trạng thái của tài xế đang bận |
| `Reserve` | `reserve` | `available → reserved`, trả fence > 0 hoặc 0 |
| `Assign` | `assign` | `reserved → on_trip` khi trip và fence khớp |
| `Release` | `release` | `reserved|on_trip → available` nếu trip khớp (và fence khớp khi fence ≠ 0) |
| `SweepHeartbeats` | `expire` | Kiểm tra lại `seen` bên trong Lua để tránh race |
| `SweepReservations` | (`release`) | Nhả bằng fence **hiện tại**. Nếu tài xế vừa được giữ lại (fence mới) thì lần nhả bằng fence cũ không có tác dụng |

- `Nearby(p, radius, limit)` là `GEOSEARCH … WITHDIST WITHCOORD ASC COUNT limit` cộng một **pipeline** `HMGET heading rating accept` (2 round-trip cho cả danh sách).
- `Lookup(id)` trả `Snapshot` (vị trí, status, trip, `seen_at`) cho `GET /trips/{id}`.
- `WithLock(name, ttl, fn)` dùng `SET NX PX` để chạy `fn` một lần mỗi chu kỳ trên toàn cluster. Khoá **không được xoá** khi xong mà để tự hết hạn: mục đích là giới hạn tần suất, không phải loại trừ lẫn nhau.
- `history.go`: `Sample` dùng một bộ đếm nguyên tử chung cho cả pod để giữ 1/N update (tính trên toàn bộ luồng update, không theo từng tài xế; mỗi tài xế gửi đều đặn nên tỉ lệ theo từng người vẫn xấp xỉ 1/N), thêm vào slice có mutex (tối đa 50k phần tử). `FlushSamples` hoán đổi slice ra rồi INSERT theo lô 1.000 dòng.

Vì sao `recv` khác `seen`, vì sao GEO set chỉ chứa tài xế rảnh: xem [flows.md §2](flows.md#22-luồng-gps-qua-websocket).

## `dispatch/`: ghép cặp

- `match.go`:
  - `MatchTrip` (job) gọi `Match`, gồm `lockTrip` (khoá Valkey theo chuyến), `startMatching` (transaction, chuyển `requested → matching`), kiểm tra deadline, loại trừ, `candidates` (vòng 1/2/3 km), `Rank`, rồi vòng lặp `Reserve` → `makeOffer`.
  - Mọi nhánh "không cần làm gì" đều trả `errTripMoved` và được nuốt thành `nil`. Job chỉ lỗi (và được retry) khi có lỗi hạ tầng thật.
  - `makeOffer` kiểm tra lại trạng thái **sau** khi đã reserve. Từ lúc đọc trạng thái tới lúc reserve có thể vài ms đã trôi qua và khách đã huỷ.
  - `retryLater` dùng khoá Valkey để gộp các chuỗi retry trùng lặp.
- `score.go`: `Score` là công thức chi phí (ETA × rating × acceptance × heading), `Rank` lọc và sắp xếp ổn định.
- `offers.go`: `Accept`, `Decline`, job `ExpireOffer`, `closeOffer`. Thứ tự khoá luôn là **trip trước, offer sau**.
- `recovery.go`: `Recover` tìm việc bị rơi và đẩy lại (xem [flows.md §13](flows.md#13-hồi-phục-sau-sự-cố)).
- `assignment.go`: hai thuật toán **batch**: `Greedy` (lần lượt chọn cặp có chi phí nhỏ nhất toàn cục) và `Optimal` (Hungarian O(n³), tự bổ sung ma trận chữ nhật thành ma trận vuông). `Unreachable` là chi phí "không thể ghép" cho cặp ngoài bán kính. Hai thuật toán chưa nằm trên đường live: `matching:compare` dùng chúng để đo lợi ích ([ADR-006](adr/0006-matching-algorithm.md)).

## `rides/`: state machine của chuyến đi

- `transitions.go`: `Transition` là **cửa duy nhất** để đổi `trips.status` (xem [flows.md §1](flows.md#1-vòng-đời-một-chuyến-đi)). `LockTrip` = `SELECT … FOR UPDATE`.
- `requests.go`: `Request` gồm `replay` (kiểm tra idempotency key), `book` (transaction), xử lý unique violation, rồi `RecordDemand`.
- `lifecycle.go`: `Arrive`, `Start`, `Complete`. Hàm dùng chung `progress` khoá chuyến, kiểm tra quyền sở hữu, gọi `Transition`. `Complete` nhả tài xế sau commit.
- `cancellations.go`: `CancellationFee` (hàm thuần, có unit test), `CancelByRider`, `CancelByDriver` (đưa chuyến về `matching`), `CancelUnmatched`.

Mọi hàm ghi đều nhận `ctx`. Bên trong `db.Transaction` thì `ctx` mang transaction, nên `model.*`, `outbox.Record` và `queue.Dispatch` gọi bên trong tự động tham gia transaction đó.

## `pricing/`

- `pricing.go`: `NewQuote` (H3 cell → surge → ETA v1 → `Fare` → lưu Valkey TTL 5 phút), `FindQuote` (kiểm tra `rider_id`), `Fare` (cước tối thiểu, làm tròn lên 1.000).
- `surge.go`: `RecordDemand`, `SurgeAt`, `Surge` (hàm thuần, có unit test), `RecomputeSurge`, `SurgeMap`. `supplyByCell` đọc trực tiếp key GEO của `fleet` để tránh vòng phụ thuộc.

## `outbox/`

- `Record(ctx, aggregateType, id, type, payload)`: INSERT trong transaction của caller.
- `Relay(ctx, batch, deliver)`: claim (`FOR UPDATE SKIP LOCKED` + lease 30 s), deliver, mark published. Nếu deliver lỗi ở giữa batch thì vẫn đánh dấu phần đã gửi được.
- `Once(ctx, consumer, eventID, fn)`: `INSERT … ON CONFLICT DO NOTHING` vào `inbox_events`, rồi chạy `fn` **trong cùng transaction**. `fn` lỗi thì dòng inbox cũng rollback, lần retry sau sẽ chạy lại.

## `jobs/`

- `All` là danh sách job đăng ký với framework: `DeliverEvent`, `MatchTrip`, `ExpireOffer`.
- `DeliverEvent`: định tuyến sự kiện (bảng ở [flows.md §5](flows.md#5-outbox--queue--consumer)). Payload hỏng thì `queue.Fail` (không retry vô ích). `TripChannel` / `DriverChannel` là tên kênh private.

## `handlers/`

Tuân theo quy ước của Laravel for Go: **mỗi resource một package, chỉ dùng động từ CRUD**. Các thao tác không phải CRUD được mô hình hoá thành **sub-resource**:

| Hành động | Resource | Handler |
|---|---|---|
| Nhận offer | `offers/{offer}/acceptance` | `offeracceptances.Store` |
| Từ chối offer | `offers/{offer}/rejection` | `offerrejections.Store` |
| Đã tới điểm đón | `trips/{trip}/arrival` | `triparrivals.Store` |
| Bắt đầu chở | `trips/{trip}/start` | `tripstarts.Store` |
| Hoàn thành | `trips/{trip}/completion` | `tripcompletions.Store` |
| Huỷ (rider/driver) | `trips/{trip}/cancellation` | `tripcancellations.Store` / `drivertripcancellations.Store` |

Handler chỉ làm 3 việc: đọc và validate input (`r.Validate[T]`, `r.Query[T]`, `r.PathInt`), gọi một hàm domain, rồi trả response. Lỗi domain được khai báo sẵn bằng `web.Errorf(status, …)`, nên `web.Fail(err)` tự trả đúng mã HTTP.

`locationsocket` là ngoại lệ duy nhất. Nó là `http.HandlerFunc` thuần (đăng ký ở `routes/bare.go` với `Timeout(0)`) vì một WebSocket sống hàng giờ không hợp với vòng đời request/response và timeout mặc định.

## `simulator/` và `commands/`

- `simulator.API` là client JSON có token; `Socket` là WebSocket GPS; `DriverApp`/`RiderApp` mô phỏng hành vi app. `Landmarks` là 10 điểm ở Hà Nội; `Around`/`Move` sinh vị trí ngẫu nhiên.
- `commands/*` là các lệnh chứng minh mọi tuyên bố trong README; cách chạy và kết quả xem [testing-and-benchmarks.md](testing-and-benchmarks.md).

## Quy ước code

- Lỗi nghiệp vụ là biến package `ErrX = web.Errorf(status, message)`, so sánh bằng `errors.Is`.
- Không có repository hay interface "phòng khi cần". Domain gọi thẳng `model.Query[T]()` / `db.*`.
- Comment chỉ giải thích *vì sao*, kèm tham chiếu ADR khi đó là một quyết định thiết kế.
- Test HTTP dùng `tests.New(t)` với Postgres và Valkey thật (`RefreshDatabase` + `FLUSHDB`), chạy `go test -p 1` vì các package dùng chung Valkey.
