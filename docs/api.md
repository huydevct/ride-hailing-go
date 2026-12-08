# API reference

Base URL: `https://api.example.com` (local: `http://127.0.0.1:8090`). Mọi endpoint REST có prefix `/api/v1`, nhận và trả JSON.

**Header chung**

| Header | Khi nào |
|---|---|
| `Authorization: Bearer <JWT>` | Mọi endpoint rider/driver |
| `Accept: application/json` | Nên luôn gửi, để lỗi 404/405 cũng được trả bằng JSON |
| `Content-Type: application/json` | Request có body |
| `Idempotency-Key: <≤128 ký tự>` | **Bắt buộc** với `POST /trips` |
| `X-Internal-Token` | Endpoint `/internal/*` |

**Lấy token khi dev:** `go run . token:issue rider 1` / `go run . token:issue driver 7 --ttl=24h`. Production cần một dịch vụ đăng nhập (OTP) ký token bằng cùng `JWT_SECRET`. Claim gồm `sub`, `role` (`rider|driver`), `city`, `exp`.

**Định dạng lỗi**

```json
// 422: validation
{"message": "The pickup.lat field must be between -90 and 90. (and 3 more errors)",
 "errors": {"pickup.lat": ["The pickup.lat field must be between -90 and 90."], "pickup.lng": ["The pickup.lng field is required."]}}

// 4xx khác
{"message": "You already have a trip in progress."}
```

| Mã | Ý nghĩa |
|---|---|
| 401 | Thiếu token, token sai hoặc hết hạn, sai role (token rider gọi API driver), sai `X-Internal-Token` |
| 404 | Không tồn tại hoặc **không phải của bạn** (không tiết lộ chuyến của người khác) |
| 409 | Xung đột trạng thái: chuyển trạng thái không hợp lệ, offer đã đóng hoặc hết hạn, chuyến vừa bị người khác đổi (`version`), đang có chuyến mở |
| 422 | Dữ liệu không hợp lệ, quote hết hạn, Idempotency-Key bị dùng lại cho request khác |
| 429 | Update vị trí cũ hoặc quá dày |

---

## Rider

### `POST /api/v1/quotes`: báo giá

```json
// request
{"pickup": {"lat": 21.0285, "lng": 105.8542}, "dropoff": {"lat": 21.0368, "lng": 105.8347}}

// 200
{"id": "bab427b2-ed40-408c-a8a8-d657b9c496b0", "rider_id": 1,
 "pickup": {"lat": 21.0285, "lng": 105.8542}, "dropoff": {"lat": 21.0368, "lng": 105.8347},
 "pickup_cell": "88415cb4e5fffff", "distance_m": 2892, "duration_s": 416,
 "surge": 1, "fare": 42000, "currency": "VND", "expires_at": "2026-12-08T12:19:07+07:00"}
```

Quote sống 5 phút và chốt giá: đặt xe bằng `id` này thì trả đúng `fare` kể cả khi surge đã đổi.

### `POST /api/v1/trips`: đặt xe

```http
POST /api/v1/trips
Idempotency-Key: 6f1c0a8e-booking-1
{"quote_id": "bab427b2-ed40-408c-a8a8-d657b9c496b0"}
```

| Kết quả | Mã |
|---|---|
| Tạo chuyến mới | **201** + trip |
| Retry cùng key, cùng quote | **200** + đúng chuyến đó |
| Cùng key, quote khác | 422 |
| Thiếu `Idempotency-Key` | 422 (`errors.idempotency_key`) |
| Quote hết hạn hoặc của người khác | 422 (`errors.quote_id`) |
| Đã có chuyến đang mở | 409 |

Trip:

```json
{"id": 17302, "rider_id": 1, "driver_id": null, "city": "hn", "status": "requested", "version": 1,
 "pickup_lat": 21.0285, "pickup_lng": 105.8542, "dropoff_lat": 21.0368, "dropoff_lng": 105.8347,
 "pickup_cell": "88415cb4e5fffff", "distance_m": 2892, "duration_s": 416, "surge": 1, "fare": 42000, "currency": "VND",
 "offers_count": 0, "hold_status": "held", "cancellation_fee": 0, "cancelled_by": null, "cancel_reason": null,
 "requested_at": "2026-12-08T05:14:07.030227Z", "assigned_at": null, "arrived_at": null,
 "started_at": null, "completed_at": null, "cancelled_at": null,
 "created_at": "…", "updated_at": "…"}
```

**Khuyến nghị cho client:** sinh `Idempotency-Key` (UUID) một lần khi người dùng bấm "Đặt xe" và dùng lại đúng key đó cho mọi lần retry do lỗi mạng.

### `GET /api/v1/trips/{trip}`: xem chuyến

Trả trip, kèm `driver` khi đã có tài xế (vị trí trực tiếp từ Valkey):

```json
{ "...trip fields": "…",
  "driver": {"driver_id": 1, "status": "on_trip", "trip_id": 17302,
             "location": {"lat": 21.029, "lng": 105.853}, "heading": 90, "seen_at": "2026-12-08T05:14:30Z"}}
```

Dùng để poll khi mất kết nối realtime.

### `POST /api/v1/trips/{trip}/cancellation`: khách huỷ

```json
{"reason": "changed my mind"}   // tuỳ chọn
```

200 + trip `cancelled`, với `cancellation_fee` (0 hoặc 20.000) và `hold_status` (`released` hoặc `captured`). Chuyến đang `in_progress` trả 409. Quy tắc phí xem [flows.md §10](flows.md#10-huỷ-chuyến).

---

## Driver (`/api/v1/driver/...`)

### `PUT /api/v1/driver/availability`

```json
{"status": "available"}   // hoặc "offline"
// 200 {"status": "available"}
// 409 khi đang reserved / on_trip
```

### `GET /ws/driver`: WebSocket GPS (khuyến nghị)

Kết nối `wss://api.example.com/ws/driver?token=<driver JWT>` (hoặc header `Authorization: Bearer`). Mỗi message là một vị trí; mỗi message nhận về đúng một ack:

```json
// client → server  (ts: epoch ms do thiết bị đo, tăng dần)
{"seq": 42, "lat": 21.0290, "lng": 105.8530, "heading": 90, "speed_kmh": 20, "ts": 1733634847123}

// server → client
{"seq": 42, "result": "ok", "status": "on_trip", "trip_id": 17302}
```

| `result` | Ý nghĩa | App nên làm gì |
|---|---|---|
| `ok` | Đã lưu | `status`/`trip_id` là trạng thái server đang thấy; nếu lệch với app thì đồng bộ lại |
| `stale` | `ts` ≤ `ts` đã lưu | Bỏ qua (gói đến trễ) |
| `throttled` | Gửi nhanh hơn 1 lần/giây | Giãn nhịp gửi |
| `invalid` | JSON hỏng hoặc toạ độ không hợp lệ | Sửa client |
| `error` | Lỗi server | Retry sau |

Message tối đa 1 KB. Socket bị đóng nếu không có message nào trong 60 s. Khi socket đóng (deploy, scale), app kết nối lại với backoff 1–5 s có jitter.

### `POST /api/v1/driver/locations`: fallback HTTP

Body giống message WebSocket (không có `seq`). 200 `{"status": "available"}` (kèm `trip_id` khi có chuyến). Stale hoặc throttled trả 429.

### `GET /api/v1/driver/offers`: offer đang chờ mình trả lời

```json
[{"id": 4803, "trip_id": 17302, "driver_id": 1, "status": "pending", "fence": 1,
  "eta_seconds": 26, "distance_m": 136, "score": 34.16,
  "expires_at": "2026-12-08T05:14:17.064494Z", "responded_at": null, "created_at": "…", "updated_at": "…"}]
```

Offer cũng được đẩy realtime qua kênh `private-drivers.{id}` (sự kiện `offer.created`, kèm pickup/dropoff/fare).

### `POST /api/v1/driver/offers/{offer}/acceptance`

200 + trip `driver_assigned`. 409 `"This offer is no longer open."` (đã từ chối, đã hết hạn, hoặc khách đã huỷ) hoặc `"This offer has expired."`. Offer của người khác trả 404.

### `POST /api/v1/driver/offers/{offer}/rejection`

**204 No Content**. Dispatch chuyển offer sang tài xế tiếp theo ngay lập tức.

### Vòng đời chuyến (tài xế)

| Endpoint | Từ → tới |
|---|---|
| `POST /api/v1/driver/trips/{trip}/arrival` | `driver_assigned → driver_arrived` |
| `POST /api/v1/driver/trips/{trip}/start` | `driver_arrived → in_progress` |
| `POST /api/v1/driver/trips/{trip}/completion` | `in_progress → completed` |
| `POST /api/v1/driver/trips/{trip}/cancellation` `{"reason": "…"}` | `driver_assigned|driver_arrived → matching` (ghép lại cho khách) |

Tất cả trả 200 + trip. Sai thứ tự trả 409; không phải chuyến của mình trả 404.

---

## Internal (`/api/v1/internal/...`)

Yêu cầu `X-Internal-Token: $INTERNAL_TOKEN`. Bị chặn từ Internet ở edge; chỉ dùng trong cluster hoặc cho công cụ vận hành.

### `GET /api/v1/internal/drivers/nearby?lat=&lng=&radius=&limit=`

`radius` tính bằng km (0–10, mặc định 3), `limit` 0–100 (mặc định 20). Trả danh sách tài xế **rảnh** gần nhất:

```json
[{"driver_id": 1, "location": {"lat": 21.029, "lng": 105.853}, "distance_km": 0.136,
  "heading": 90, "rating": 4.8, "acceptance_rate": 0.8}]
```

### `GET /api/v1/internal/surges`

```json
[{"cell": "88415cb4e5fffff", "center": {"lat": 21.0281, "lng": 105.8539}, "surge": 1.6}]
```

---

## Health

`GET /up` trả 200 khi tiến trình sống (dùng cho readiness/liveness probe).

---

## Sự kiện realtime

Giao thức Pusher, qua Reverb (`wss://ws.example.com/app/<REVERB_APP_KEY>`). Auth kênh private: `POST https://api.example.com/broadcasting/auth` với `Authorization: Bearer <JWT>`. Chi tiết xem [realtime.md](realtime.md).

### `private-trips.{trip}` → `trip.updated`

```json
{"trip_id": 17302, "rider_id": 1, "driver_id": 1, "from": "matching", "to": "driver_assigned",
 "version": 3, "actor": "driver"}
```

Client **bỏ qua sự kiện có `version` nhỏ hơn version đang hiển thị** (queue không đảm bảo thứ tự). Cần chi tiết thì gọi `GET /trips/{id}`.

### `private-trips.{trip}` → `driver.location` (tối đa 1 lần / 3 s, chỉ khi đang có chuyến)

```json
{"driver_id": 1, "location": {"lat": 21.0291, "lng": 105.8533}, "heading": 92, "at": "2026-12-08T05:15:02Z"}
```

### `private-drivers.{driver}` → `offer.created`

```json
{"offer_id": 4803, "trip_id": 17302, "driver_id": 1,
 "pickup": {"lat": 21.0285, "lng": 105.8542}, "dropoff": {"lat": 21.0368, "lng": 105.8347},
 "fare": 42000, "eta_seconds": 26, "distance_m": 136, "expires_at": "2026-12-08T05:14:17.064Z"}
```

### `private-drivers.{driver}` → `offer.closed`

```json
{"offer_id": 4803, "trip_id": 17302, "driver_id": 1, "status": "expired"}   // hoặc "declined"
```

### `private-drivers.{driver}` → `trip.updated`

Giống payload trên kênh trip. Tài xế biết khách huỷ (`to: "cancelled"`) hoặc chuyến đã được trả lại cho dispatch.
