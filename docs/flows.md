# Các luồng hoạt động chi tiết

Tài liệu này đi theo từng luồng nghiệp vụ, từ request đầu tiên tới dòng dữ liệu cuối cùng được ghi: ai gọi ai, trong transaction nào, khoá gì, và chuyện gì xảy ra nếu chết giữa chừng. Tên hàm được ghi kèm để đối chiếu với code (`package.Hàm`).

Mục lục:

1. [Vòng đời một chuyến đi](#1-vòng-đời-một-chuyến-đi)
2. [Tài xế online và gửi vị trí](#2-tài-xế-online-và-gửi-vị-trí)
3. [Báo giá](#3-báo-giá)
4. [Đặt xe (idempotent)](#4-đặt-xe-idempotent)
5. [Outbox → queue → consumer](#5-outbox--queue--consumer)
6. [Một vòng ghép cặp (MatchTrip)](#6-một-vòng-ghép-cặp-matchtrip)
7. [Tài xế nhận offer](#7-tài-xế-nhận-offer)
8. [Tài xế từ chối, offer hết hạn](#8-tài-xế-từ-chối-offer-hết-hạn)
9. [Đón khách, chở, hoàn thành](#9-đón-khách-chở-hoàn-thành)
10. [Huỷ chuyến](#10-huỷ-chuyến)
11. [Không tìm được tài xế](#11-không-tìm-được-tài-xế)
12. [Surge pricing](#12-surge-pricing)
13. [Hồi phục sau sự cố](#13-hồi-phục-sau-sự-cố)
14. [Realtime tới client](#14-realtime-tới-client)

---

## 1. Vòng đời một chuyến đi

```mermaid
stateDiagram-v2
  [*] --> requested: rider POST /trips
  requested --> matching: dispatcher (MatchTrip đầu tiên)
  requested --> cancelled: rider huỷ
  matching --> driver_assigned: driver accept offer
  matching --> cancelled: rider huỷ / hết 90s không ai nhận
  driver_assigned --> driver_arrived: driver POST /arrival
  driver_assigned --> matching: driver huỷ (ghép lại)
  driver_assigned --> cancelled: rider huỷ (có thể mất phí)
  driver_arrived --> in_progress: driver POST /start
  driver_arrived --> matching: driver huỷ
  driver_arrived --> cancelled: rider huỷ (mất phí)
  in_progress --> completed: driver POST /completion
  completed --> [*]
  cancelled --> [*]
```

Bảng chuyển trạng thái hợp lệ nằm ở `models/trip.go` (`tripTransitions`). **Mọi** thay đổi trạng thái đều đi qua `rides.Transition`:

1. Kiểm tra `from.CanBecome(to)`. Nếu không hợp lệ thì trả **409** `"A <from> trip cannot become <to>."`.
2. `UPDATE trips SET status=?, version=version+1, … WHERE id=? AND version=?`. Nếu 0 dòng bị ảnh hưởng nghĩa là có người khác vừa đổi chuyến này, trả **409** `ErrStaleTrip`.
3. `model.Refresh` để struct trong bộ nhớ khớp với DB.
4. Ghi một dòng `trip_events` (from, to, actor, note).
5. Ghi một dòng `outbox_events` với type `trip.<status>` và payload `TripChanged{trip_id, rider_id, driver_id, from, to, version, actor}`.

Cả 5 bước chạy **trong transaction của caller**. Vì vậy trạng thái mới, lịch sử và sự kiện cùng commit hoặc cùng rollback.

Song song với trạng thái chuyến có **trạng thái tiền giữ** (`hold_status`). Lúc đặt là `held`, hoàn thành chuyển thành `captured`, huỷ có phí cũng là `captured` (thu `cancellation_fee`), huỷ miễn phí hoặc không ghép được thì là `released`. Đây là mô hình giả lập payment hold; chưa tích hợp cổng thanh toán.

---

## 2. Tài xế online và gửi vị trí

### 2.1. Bật/tắt nhận chuyến

`PUT /api/v1/driver/availability {"status":"available"|"offline"}` → `fleet.GoOnline` / `fleet.GoOffline` (Lua).

- `goOnline`: nếu tài xế đang `reserved` hoặc `on_trip` thì **giữ nguyên** và trả status đó. Handler trả 409 *"You are on a trip"*. Ngược lại set `status=available`, `rating`, `accept` (tỉ lệ nhận đã làm mượt), `seen=now`, ZADD heartbeat, và nếu đã có vị trí thì GEOADD vào tập `available`.
- `goOffline`: tài xế bận vẫn giữ trạng thái bận. Tài xế rảnh thì `status=offline` và ZREM khỏi GEO set, nên không còn xuất hiện khi tìm kiếm.

Tỉ lệ nhận chuyến được làm mượt bằng prior: `(accepted + 8) / (received + 10)`. Tài xế mới (0/0) được 0,8 thay vì 0 hay 1, nên không bị phạt oan và cũng không được ưu ái oan (`models.Driver.AcceptanceRate`).

### 2.2. Luồng GPS qua WebSocket

```mermaid
sequenceDiagram
  participant D as Driver app
  participant L as location pod<br/>/ws/driver
  participant V as Valkey
  participant B as buffer RAM
  participant P as Postgres (PostGIS)
  participant R as Reverb

  D->>L: GET /ws/driver?token=JWT (Upgrade)
  L->>L: identity.Parse(token, driver)
  loop mỗi 1–2 giây
    D->>L: {"seq":42,"lat":..,"lng":..,"heading":..,"speed_kmh":..,"ts":1733650000123}
    L->>V: EVALSHA updateLocation (1 round-trip)
    V-->>L: {1, status, trip} | {-1} stale | {-2} throttled
    L->>B: fleet.Sample (giữ 1/6)
    opt status=on_trip và đã ≥3s từ lần đẩy trước
      L->>R: broadcast trips.{id} "driver.location"
    end
    L-->>D: {"seq":42,"result":"ok","status":"on_trip","trip_id":17}
  end
  Note over B,P: tick location-samples mỗi 2s:<br/>INSERT … VALUES (…),(…) theo batch
```

Logic Lua `updateLocation` (`fleet/scripts.go`), chạy nguyên tử trong Valkey:

1. **Bỏ update cũ** (ADR-011): `ts` của client ≤ `ts` đã lưu thì trả `-1` (`stale`). Mạng di động hay giao gói tin lệch thứ tự, nên vị trí cũ không được đè lên vị trí mới.
2. **Giới hạn tần suất**: thời điểm server nhận (`recv`) cách lần nhận trước chưa đủ `FLEET_MIN_UPDATE_MS` (1000 ms) thì trả `-2` (`throttled`). App nhận ack `throttled` sẽ giãn nhịp gửi.
3. `HSET lat lng ts heading speed recv seen`, rồi ZADD `heartbeats` với score là now.
4. **Chỉ tài xế `available` mới được GEOADD** vào `geo:available`. Tài xế `reserved`/`on_trip` vẫn cập nhật vị trí trong hash (rider cần thấy xe đang tới) nhưng không xuất hiện khi tìm kiếm.
5. Trả về `status` và `trip` để socket gửi lại cho app trong ack. Nhờ vậy app tài xế luôn biết trạng thái server đang thấy.

`recv` và `seen` được tách riêng. `recv` chỉ đổi khi một update **được chấp nhận** (dùng cho throttle), còn `seen` là heartbeat. Nếu dùng chung một trường, lần `GoOnline` (set `seen`) sẽ làm update vị trí đầu tiên ngay sau đó bị throttle.

**Lịch sử vị trí** (`fleet.Sample` / `fleet.FlushSamples`): mỗi pod giữ 1 trên `FLEET_SAMPLE_EVERY` (6) update nhận được (bộ đếm chung của pod) vào buffer trong RAM (tối đa 50k mẫu; đầy thì bỏ mẫu và ghi log). Tick 2 giây ghi một câu `INSERT` nhiều dòng với `ST_SetSRID(ST_MakePoint(lng, lat), 4326)::geography`. Khi pod tắt, `RunOnShutdown` flush nốt. Như vậy 10k update/s chỉ còn khoảng 1 câu INSERT mỗi 2 giây cho mỗi pod, thay vì 10k INSERT/s.

**Fallback HTTP:** `POST /api/v1/driver/locations` dùng cùng logic. Stale hoặc throttled trả **429**.

**Phát hiện mất kết nối:** tick `dispatch-recovery` gọi `fleet.SweepHeartbeats`: `ZRANGEBYSCORE heartbeats -inf (now-30s)` rồi chạy Lua `expire` cho từng tài xế. Lua kiểm tra lại `seen` (tránh race với update vừa tới) và chỉ đưa tài xế `available` về `offline`. Tài xế đang có chuyến **không** bị gỡ, vì chuyến đang chạy quan trọng hơn heartbeat.

---

## 3. Báo giá

`POST /api/v1/quotes {"pickup":{"lat","lng"},"dropoff":{…}}` → `pricing.NewQuote`

1. `cell = H3(pickup, res 8)`, tức một ô lục giác cạnh khoảng 0,46 km.
2. `surge = HGET rh:{hn}:surge cell` (không có thì 1,0).
3. ETA v1 (ADR-010): `km = haversine × 1,3` (hệ số đường), `giây = km / 25 km/h`.
4. `fare = max((12.000 + 9.000×km + 500×phút) × surge, 20.000)`, làm tròn **lên** bội số 1.000 VND (`pricing.Fare`).
5. Lưu JSON vào `rh:{hn}:quote:<uuid>` với TTL 5 phút, trả về cho client.

Quote **chốt giá**: khách trả đúng số tiền đã thấy kể cả khi surge thay đổi trước lúc họ bấm đặt. Quote gắn với `rider_id`, nên rider khác dùng `quote_id` này sẽ nhận 404.

---

## 4. Đặt xe (idempotent)

`POST /api/v1/trips {"quote_id": "…"}` + header **`Idempotency-Key`** (bắt buộc, tối đa 128 ký tự) → `rides.Request`

```mermaid
sequenceDiagram
  participant R as Rider
  participant A as api
  participant V as Valkey
  participant P as Postgres

  R->>A: POST /trips (Idempotency-Key: k1)
  A->>V: GET quote (pricing.FindQuote)
  A->>P: replay: SELECT idempotency_keys WHERE rider_id, key=k1
  alt đã có key, cùng request_hash
    A-->>R: 200 + chuyến cũ
  else đã có key, khác hash
    A-->>R: 422 ErrKeyReused
  else chưa có
    A->>P: BEGIN
    A->>P: INSERT trips (status=requested, hold=held, giá từ quote)
    A->>P: INSERT idempotency_keys (rider_id, key, hash, trip_id)
    A->>P: INSERT trip_events (→requested), INSERT outbox_events (trip.requested)
    A->>P: COMMIT
    A->>V: HINCRBY demand:<phút> cell 1
    A-->>R: 201 + chuyến mới
  end
```

Các tình huống cạnh tranh:

- **Hai retry cùng key chạy song song:** cả hai cùng không thấy key nên cùng INSERT, và một bên vi phạm unique `(rider_id, key)`. Bên thua bắt `db.IsUniqueViolation`, gọi lại `replay` và trả chuyến của bên thắng (200).
- **Khách đã có một chuyến đang mở:** partial unique index `trips_one_open_trip_per_rider` (status không phải completed/cancelled) bị vi phạm, `replay` không thấy key, nên trả **409** `ErrOpenTrip`.
- `request_hash = sha256(quote_id)`. Dùng lại key cũ cho một quote khác trả **422**, vì đó gần như chắc chắn là lỗi ở client.

Demand được ghi **sau** commit. Nếu bước này lỗi thì chuyến vẫn đã tạo (chỉ log lỗi), vì sai số một điểm demand không đáng làm hỏng việc đặt xe.

---

## 5. Outbox → queue → consumer

Đây là "đường ống thần kinh" nối các bước với nhau. Không có bước nào gọi trực tiếp bước kế tiếp. Mỗi bước **ghi một sự kiện vào outbox trong transaction của mình**, rồi relay biến sự kiện thành job.

```mermaid
sequenceDiagram
  participant T as Transaction nghiệp vụ
  participant O as outbox_events
  participant RL as Relay (tick 100ms, mọi worker)
  participant Q as Queue (Valkey)
  participant C as DeliverEvent (worker)
  participant I as inbox_events

  T->>O: INSERT (cùng COMMIT với thay đổi trạng thái)
  loop mỗi 100ms
    RL->>O: BEGIN; SELECT … WHERE published_at IS NULL<br/>AND (claimed_until IS NULL OR < now)<br/>ORDER BY id LIMIT 200 FOR UPDATE SKIP LOCKED
    RL->>O: UPDATE claimed_until = now+30s; COMMIT
    RL->>Q: queue.Dispatch(DeliverEvent) × n
    RL->>O: UPDATE published_at = now WHERE id IN (…)
  end
  Q->>C: DeliverEvent{event_id, type, payload}
  C->>I: BEGIN; INSERT … ON CONFLICT DO NOTHING (consumer='delivery', event_id)
  alt dòng mới
    C->>C: xử lý theo type (đẩy MatchTrip, broadcast)
    C->>I: COMMIT
  else đã xử lý rồi
    C->>I: COMMIT (bỏ qua)
  end
```

Vì sao relay làm 3 bước (claim → deliver → mark)?

- Nếu giữ transaction mở trong lúc đẩy lên queue, transaction sẽ kéo dài theo network I/O tới Valkey.
- Nếu đánh dấu published **trước** khi deliver, relay chết giữa chừng sẽ làm **mất** sự kiện.
- Làm theo thứ tự claim → deliver → mark thì relay chết giữa chừng chỉ làm sự kiện bị **gửi lặp** sau khi lease 30 s hết hạn. Inbox xử lý được việc gửi lặp.

Một tick relay lặp tối đa 20 batch × 200 sự kiện (`relayOutbox`) rồi nhường cho tick sau, để không giữ worker quá lâu khi có backlog.

**Bảng định tuyến của `DeliverEvent.Handle`** (`jobs/deliver_event.go`):

| Sự kiện | Hành động |
|---|---|
| `trip.requested` | Đẩy `MatchTrip` (vòng ghép đầu tiên) |
| `trip.matching` với `from ≠ requested` | Đẩy `MatchTrip` (tài xế huỷ nên cần ghép lại). Nếu `from = requested` thì không đẩy, vì vòng ghép đang chạy chính là vòng đã tạo ra sự kiện này |
| mọi `trip.*` | Broadcast `trip.updated` lên `private-trips.{id}`; nếu có tài xế thì broadcast thêm lên `private-drivers.{driver}` |
| `offer.created` | Broadcast `offer.created` lên `private-drivers.{driver}` |
| `offer.declined`, `offer.expired` | Đẩy `MatchTrip` (thử người tiếp theo) + broadcast `offer.closed` cho tài xế cũ |

Job này publish trực tiếp (`broadcast.SendNow`) thay vì xếp thêm một job broadcast vào queue: nó đã là consumer bất đồng bộ rồi, thêm một hop queue chỉ làm tăng độ trễ (đã đo được: p50 request → offer giảm từ 2,5 s xuống 1,5 s khi bỏ hop này).

**Thứ tự:** queue không đảm bảo thứ tự giữa hai sự kiện của cùng một chuyến. Payload luôn kèm `version`, và client **bỏ cập nhật có version nhỏ hơn version đang hiển thị**.

---

## 6. Một vòng ghép cặp (MatchTrip)

`dispatch.Match(ctx, tripID)`, chạy trong worker:

```mermaid
flowchart TD
  A[MatchTrip trip_id] --> B{SET NX rh:hn:matching:id 15s}
  B -- đã có người khác giữ --> Z[return nil]
  B -- giữ được --> C[TX: LockTrip FOR UPDATE<br/>requested → matching]
  C --> D{status = matching<br/>và không có offer pending?}
  D -- không --> Z
  D -- có --> E{quá 90s kể từ requested_at?}
  E -- có --> GU[giveUp: TX → cancelled<br/>no_drivers_available]
  E -- không --> F[loại các tài xế đã từng được offer chuyến này]
  F --> G[candidates: GEOSEARCH vòng 1km → 2km → 3km<br/>dừng ở vòng đầu tiên có người]
  G --> H[Rank: ETA × rating × acceptance × heading]
  H --> I{còn ứng viên?}
  I -- hết --> RT[retryLater: SET NX retry key 3s<br/>queue.Delay 3s MatchTrip]
  I -- có --> J[Lua reserve: available → reserved<br/>fence++]
  J -- fence=0 bị người khác giữ --> I
  J -- fence>0 --> K[TX makeOffer]
  K -- ok --> OK[return]
  K -- trip đã đổi --> REL[Lua release với fence] --> Z
```

Chi tiết từng bước:

1. **Khoá theo chuyến** `rh:{hn}:matching:<trip>` (`SET NX EX 15`). Hai vòng ghép cho cùng một chuyến chạy song song là vô ích, vì vòng sau chỉ thấy offer vòng trước vừa tạo. Khoá được xoá bằng `defer`; worker chết thì khoá tự hết hạn sau 15 s.
2. **`startMatching`** (transaction): `LockTrip` (`SELECT … FOR UPDATE`). Nếu đang `requested` thì `Transition → matching` (actor `dispatcher`). Sau đó chỉ tiếp tục nếu chuyến đang `matching` **và** chưa có offer `pending`. Mọi trường hợp khác (đã gán, đã huỷ, đang chờ một tài xế trả lời) đều trả `errTripMoved` và kết thúc job một cách bình thường. Điều này làm `MatchTrip` **idempotent**: đẩy thừa bao nhiêu lần cũng không sao.
3. **Deadline:** quá `DISPATCH_MATCH_DEADLINE` (90 s) kể từ `requested_at` thì `giveUp` (xem [mục 11](#11-không-tìm-được-tài-xế)).
4. **Loại trừ:** `SELECT driver_id FROM trip_offers WHERE trip_id=?` (mọi trạng thái). Tài xế đã từ chối hoặc để hết giờ **không** được offer lại chuyến đó.
5. **Tìm ứng viên** (`candidates` → `fleet.Nearby`): `GEOSEARCH rh:{hn}:geo:available FROMLONLAT … BYRADIUS r km ASC COUNT (10 + số đã loại) WITHDIST WITHCOORD`, rồi một pipeline `HMGET heading rating accept` cho từng ứng viên. Thử lần lượt bán kính 1 → 2 → 3 km và dừng ở vòng đầu tiên còn ứng viên sau khi loại trừ. Lý do: không gửi offer cho người cách 3 km khi có người cách 500 m.
6. **Chấm điểm** (`dispatch.Score`, chi phí thấp là tốt):

   ```
   cost = max(ETA, 30s) × (1 + 0,1 × (5 − rating))        # mỗi sao thiếu +10%
                        × (1 + 0,5 × (1 − acceptance))     # nhận 50% offer → +25%
                        × (1,2 nếu đang chạy ngược hướng >90° và cách >200m)
   ```
   ETA được chặn dưới ở 30 s để hai tài xế cách 50 m và 150 m không bị coi là chênh nhau 3 lần. Khi bằng điểm thì xếp theo `driver_id` để kết quả ổn định (test được).
7. **Giữ chỗ nguyên tử** (`fleet.Reserve`, Lua `reserve`): chỉ khi `status == available` thì `fence = HINCRBY fence 1`, `status = reserved`, `trip = <id>`, ZREM khỏi GEO, ZADD `reservations` với score `now + 20s`. Trả `fence`, hoặc `0` nếu tài xế đã bị matcher khác giữ. Khi đó thử ứng viên tiếp theo. **Đây là điểm chống gán trùng chính**: 200 goroutine cùng reserve một tài xế thì đúng 1 thắng (`tests/feature/dispatch_test.go`).
8. **`makeOffer`** (transaction):
   - `LockTrip` lại và kiểm tra lại: vẫn `matching`, vẫn chưa có offer `pending`. Có thể khách vừa huỷ trong lúc ta đang reserve.
   - `INSERT trip_offers (status=pending, fence, eta, distance, score, expires_at = now+10s)`.
   - `trips.offers_count += 1`, `drivers.offers_received += 1`.
   - Outbox `offer.created` với payload `OfferMade` (pickup, dropoff, fare, ETA, expires_at), là thứ app tài xế hiển thị.
   - `queue.Delay(10s).Dispatch(ExpireOffer{offer_id})`. Job được dispatch **trong** transaction nên chỉ thực sự được đẩy lên queue **sau khi commit**. Rollback thì job không tồn tại.
9. Nếu `makeOffer` lỗi thì **nhả tài xế bằng đúng fence vừa lấy** để không giữ oan họ.
10. **Không có ai:** `retryLater` dùng `SET NX rh:{hn}:retry:<trip> EX 3` rồi `queue.Delay(3s).Dispatch(MatchTrip)`. Khoá retry gộp các chuỗi retry trùng nhau (ví dụ recovery và retry cùng lúc) thành một.

---

## 7. Tài xế nhận offer

`POST /api/v1/driver/offers/{offer}/acceptance` → `dispatch.Accept`

```mermaid
sequenceDiagram
  participant D as Driver
  participant A as api
  participant P as Postgres
  participant V as Valkey

  D->>A: POST /driver/offers/91/acceptance
  A->>P: SELECT offer WHERE id=91 AND driver_id=me (404 nếu không phải của mình)
  A->>P: BEGIN
  A->>P: SELECT trip FOR UPDATE     (khoá trip trước)
  A->>P: SELECT offer FOR UPDATE    (rồi tới offer)
  alt offer không còn pending
    A-->>D: 409 "This offer is no longer open."
  else now ≥ expires_at
    A-->>D: 409 "This offer has expired."
  end
  A->>V: Lua assign(driver, trip, fence)
  alt status≠reserved / trip khác / fence khác
    A-->>D: 409 ErrOfferExpired (rollback)
  end
  A->>P: Transition matching → driver_assigned (driver_id, assigned_at)
  A->>P: offer.status = accepted; drivers.offers_accepted += 1
  A->>P: COMMIT
  A-->>D: 200 trip
  Note over A,V: Nếu COMMIT lỗi sau khi assign thành công<br/>→ fleet.Release(driver, trip, 0) để không kẹt on_trip
```

Các điểm cần lưu ý:

- **Thứ tự khoá cố định: trip → offer.** Huỷ chuyến (`CancelByRider`) và đóng offer (`closeOffer`) cũng khoá theo đúng thứ tự này, nên không thể deadlock.
- **Fence chứng minh quyền sở hữu.** Kịch bản cần chặn: offer A cho tài xế X với fence 5. Worker chết, sweep nhả X sau 20 s, X được reserve cho chuyến B với fence 6. Lúc này X bấm accept offer A (đã cũ): `assign` thấy `trip=B` và `fence=6`, nên trả 0 và accept thất bại. Không có fence thì X sẽ bị gán cho cả A lẫn B.
- **Lớp phòng thủ cuối:** kể cả khi Valkey mất toàn bộ dữ liệu và assign thành công nhầm, `UPDATE trips SET driver_id=X, status='driver_assigned'` vẫn vi phạm `trips_one_active_trip_per_driver` nếu X đang có chuyến active khác. Transaction rollback và tài xế được nhả.

---

## 8. Tài xế từ chối, offer hết hạn

**Từ chối:** `POST /api/v1/driver/offers/{offer}/rejection` → `dispatch.Decline` → `closeOffer(offer, declined)`.

**Hết hạn:** job `ExpireOffer` chạy sau 10 s:

1. Không tìm thấy offer, hoặc offer không còn `pending`: không làm gì (offer đã được trả lời).
2. Chưa tới `expires_at` (job chạy sớm do lệch đồng hồ hoặc được recovery đẩy): `queue.Release(wait)` để chạy lại đúng lúc.
3. Ngược lại `closeOffer(offer, expired)`.

`closeOffer` (dùng chung cho cả hai trường hợp):

1. Transaction: `LockTrip` → `lockOpenOffer` (offer phải đang `pending`, nếu không thì `ErrOfferClosed`). Sau đó `status = declined|expired`, `responded_at = now`. Outbox `offer.declined|expired` (payload `OfferAnswered`).
2. Sau commit: `fleet.Release(driver, trip, fence)`. Lua `release` chỉ nhả nếu tài xế vẫn `reserved` cho **đúng chuyến này với đúng fence**, rồi đưa họ về `available` và GEOADD lại với vị trí cuối cùng.
3. Relay giao `offer.declined|expired` cho `DeliverEvent`, consumer này đẩy `MatchTrip`. Vòng ghép mới loại tài xế cũ ra và offer cho người tiếp theo.

Đã đo trên hệ thống thật (`make demo`): tài xế 1 nhận offer sau 161 ms rồi từ chối, tài xế 2 nhận offer kế tiếp, chuyến được gán sau **281 ms** tính từ lúc đặt. Khi không ai trả lời thì offer chuyển sang người kế tiếp sau khoảng 10,3 s.

---

## 9. Đón khách, chở, hoàn thành

Tài xế gọi lần lượt (mỗi bước là một `Transition` trong transaction, kiểm tra `trip.driver_id == me`, nếu không thì 404):

| Endpoint | Chuyển trạng thái | Ghi thêm |
|---|---|---|
| `POST /driver/trips/{trip}/arrival` | `driver_assigned → driver_arrived` | `arrived_at` |
| `POST /driver/trips/{trip}/start` | `driver_arrived → in_progress` | `started_at` |
| `POST /driver/trips/{trip}/completion` | `in_progress → completed` | `completed_at`, `hold_status = captured` |

Sau khi `completion` commit thì gọi `fleet.Release(driver, trip, 0)`. Fence 0 nghĩa là bỏ qua kiểm tra fence vì chuyến đã kết thúc. Tài xế quay về `available` tại vị trí cuối và có thể nhận chuyến mới ngay.

Gọi sai thứ tự (ví dụ `start` khi chưa `arrival`) trả **409** từ state machine. Gọi lặp (retry mạng) cũng nhận 409 và không gây tác dụng phụ.

---

## 10. Huỷ chuyến

### 10.1. Khách huỷ

`POST /api/v1/trips/{trip}/cancellation {"reason": "…"}` → `rides.CancelByRider`

1. Transaction, `LockTrip`. Không phải chuyến của mình thì 404; đang `in_progress` thì 409.
2. **Phí huỷ** (`rides.CancellationFee`):
   - `requested`, `matching`: 0.
   - `driver_assigned`: 0 nếu chưa quá **2 phút** kể từ `assigned_at` (khoảng ân hạn), sau đó **20.000 VND**.
   - `driver_arrived`: 20.000 VND (tài xế đã mất công tới).
3. `hold_status = captured` nếu có phí, `released` nếu không.
4. **Đóng mọi offer đang pending** chỉ bằng một câu SQL: `UPDATE trip_offers SET status='cancelled' … WHERE trip_id=? AND status='pending' RETURNING driver_id, fence`.
5. `Transition → cancelled` (`cancelled_at`, `cancelled_by`, `cancel_reason`, `cancellation_fee`, `hold_status`).
6. Sau commit: nhả mọi tài xế liên quan (tài xế của offer pending, dùng đúng fence; tài xế đã được gán, dùng fence 0).

Nếu `ExpireOffer` của offer đã bị huỷ chạy sau đó, nó thấy offer không còn pending nên không làm gì.

### 10.2. Tài xế huỷ

`POST /api/v1/driver/trips/{trip}/cancellation` → `rides.CancelByDriver`

Chuyến **không kết thúc** mà quay về `matching` (`driver_id`, `assigned_at`, `arrived_at` được xoá về null). Khách giữ nguyên booking. Sự kiện `trip.matching` với `from = driver_assigned` làm `DeliverEvent` đẩy `MatchTrip`, nên dispatch tìm tài xế khác, và tài xế vừa huỷ bị loại vì đã có offer trong `trip_offers`. Tài xế được nhả về `available`.

---

## 11. Không tìm được tài xế

Mỗi vòng `MatchTrip` đều kiểm tra `now − requested_at > 90s`. Nếu đúng thì gọi `giveUp`: transaction, `LockTrip`, xác nhận vẫn `matching` và không có offer pending, rồi `rides.CancelUnmatched` (`status = cancelled`, `cancelled_by = system`, `cancel_reason = no_drivers_available`, `hold_status = released`). Khách nhận `trip.updated` với status `cancelled` qua realtime.

Trong 90 s đó, một chuyến không có ứng viên sẽ thử lại mỗi 3 s (`DISPATCH_RETRY_DELAY`).

---

## 12. Surge pricing

```mermaid
flowchart LR
  A[POST /trips thành công] -->|HINCRBY demand:YYYYMMDDHHmm cell| D[(demand theo phút<br/>TTL 15')]
  G[(geo:available)] -->|ZSCAN + GEOPOS → H3| S[supply theo ô]
  D -->|5 bucket gần nhất| T[tick surge 15s<br/>khoá cluster]
  S --> T
  P[(surge hiện tại)] --> T
  T -->|HSET / HDEL| P
  P -->|HGET cell| Q[NewQuote]
```

Công thức (`pricing.Surge`, ADR-009):

```
ratio = demand_5_phút / max(supply_hiện_tại, 1)
raw   = clamp(1 + 0,5 × (ratio − 1), 1, 3,0)
next  = prev + 0,3 × (raw − prev)              # EWMA, α = 0,3
next  = round(next, 0,1)
```

- **Cửa sổ trượt 5 phút** bằng 5 bucket theo phút (mỗi bucket là một hash có TTL 15 phút), nên không cần dọn dẹp.
- **Làm mượt EWMA:** surge tiến tới giá trị đích qua nhiều tick chứ không nhảy ngay lập tức. Ví dụ đích là 3,0: tick 1 lên 1,6, tick 2 lên 2,0… Làm tròn 0,1 để giá không dao động giữa các giá trị gần bằng nhau.
- Ô có `next ≤ 1` bị **xoá** khỏi hash, nên hash chỉ chứa các ô đang surge.
- Supply được đếm bằng `ZSCAN` từng lô 1.000 cộng `GEOPOS`. ZSCAN có thể trả trùng phần tử nên phải khử trùng bằng map.
- Heatmap: `GET /api/v1/internal/surges` trả `[{cell, center, surge}]`.

---

## 13. Hồi phục sau sự cố

Tick `dispatch-recovery` (mỗi 5 s, có khoá cluster) gọi `dispatch.Recover`:

| Điều kiện | Ý nghĩa | Hành động |
|---|---|---|
| `status = requested` và `requested_at < now − 5s` | Sự kiện `trip.requested` bị rơi | Đẩy `MatchTrip` |
| `status = matching`, `updated_at < now − 15s`, **không** có offer pending | `MatchTrip` bị rơi (worker chết giữa vòng, retry không được đẩy) | Đẩy `MatchTrip` |
| offer `pending` và `expires_at < now − 3s` | `ExpireOffer` bị rơi | Đẩy `ExpireOffer` |
| ZSET `reservations` có score < now | Tài xế bị giữ quá 20 s (matcher chết giữa reserve và offer) | `SweepReservations`: nhả bằng fence hiện tại |
| ZSET `heartbeats` có score < now − 30s | Tài xế mất kết nối | `SweepHeartbeats` |

Đẩy lại một việc vẫn đang chạy là vô hại vì mọi bước đều idempotent (khoá theo chuyến, kiểm tra trạng thái trong transaction, inbox). Mỗi truy vấn giới hạn 500 dòng để một backlog lớn không làm tick chạy quá lâu.

Kịch bản chaos `scripts/chaos-matching.sh` chứng minh điều này: `kill -9` cả hai worker trong lúc 150 offer đang pending, khởi động lại worker, rồi `chaos:verify` kiểm tra 9 bất biến. Kết quả: **tất cả đều đạt** (xem [testing-and-benchmarks.md](testing-and-benchmarks.md)).

---

## 14. Realtime tới client

```mermaid
sequenceDiagram
  participant C as Client (pusher-js / laravel-echo)
  participant RV as reverb (ws.example.com)
  participant A as api (/broadcasting/auth)
  participant W as worker

  C->>RV: WSS connect (app key)
  RV-->>C: socket_id
  C->>A: POST /broadcasting/auth {socket_id, channel_name: private-trips.17}<br/>Authorization: Bearer <rider JWT>
  A->>A: routes/channels.go: JWT hợp lệ? chuyến 17 của rider này?
  A-->>C: {auth: "<key>:<hmac>"}
  C->>RV: subscribe private-trips.17 + auth
  W->>RV: HTTP publish trip.updated
  RV-->>C: event trip.updated {trip_id, from, to, version, …}
```

| Kênh | Ai được subscribe | Sự kiện |
|---|---|---|
| `private-trips.{trip}` | Rider của chuyến; driver đang được gán | `trip.updated`, `driver.location` (mỗi ≥ 3 s khi đang chở) |
| `private-drivers.{driver}` | Chính tài xế đó | `offer.created`, `offer.closed`, `trip.updated` |

Chi tiết payload xem [api.md](api.md#sự-kiện-realtime). Cách triển khai Reverb và các lựa chọn thay thế khi scale xem [realtime.md](realtime.md).
