# Realtime

Hệ thống có **hai** kênh WebSocket với mục đích khác nhau:

| | `/ws/driver` (location) | Reverb (`ws.example.com`) |
|---|---|---|
| Chiều | Driver → server (kèm ack) | Server → rider/driver |
| Giao thức | JSON thuần, tự định nghĩa | Pusher protocol |
| Tải | 10k message/s, nhỏ | Ít, theo sự kiện |
| Code | `handlers/locationsocket` | `reverb:start` của framework + `broadcast.SendNow` |
| Scale | Ngang, bao nhiêu pod cũng được | 1 tiến trình (xem bên dưới) |

Tách riêng hai kênh vì ingest GPS cần throughput cao, một round-trip Valkey cho mỗi message và ack theo `seq`, trong khi fan-out sự kiện cần subscribe theo kênh, auth kênh private và thư viện client có sẵn (pusher-js, laravel-echo, SDK Pusher cho iOS/Android).

## Reverb

`app reverb:start --host=0.0.0.0 --port=8080` chạy một server WebSocket tương thích Pusher. Worker và api publish sự kiện bằng HTTP tới Reverb (`BROADCAST_CONNECTION=reverb`, `REVERB_HOST`, `REVERB_PORT`, `REVERB_APP_ID/KEY/SECRET`).

### Auth kênh private

`routes/channels.go`:

- `drivers.{driver}`: token driver và `sub == {driver}`.
- `trips.{trip}`: token rider là chủ chuyến, **hoặc** token driver đang được gán chuyến.

Rider và driver không có session cookie, nên client phải gửi **bearer token** tới endpoint auth.

### Client mẫu (JavaScript, laravel-echo + pusher-js)

```js
import Echo from 'laravel-echo';
import Pusher from 'pusher-js';
window.Pusher = Pusher;

const echo = new Echo({
  broadcaster: 'reverb',
  key: 'ride-hailing-key',                 // REVERB_APP_KEY
  wsHost: 'ws.example.com', wsPort: 443, wssPort: 443, forceTLS: true,
  enabledTransports: ['ws', 'wss'],
  authEndpoint: 'https://api.example.com/broadcasting/auth',
  auth: { headers: { Authorization: `Bearer ${riderJwt}` } },
});

let shownVersion = 0;
echo.private(`trips.${tripId}`)
  .listen('.trip.updated', (e) => {
    if (e.version <= shownVersion) return;   // bỏ sự kiện cũ tới muộn
    shownVersion = e.version;
    render(e.to);
  })
  .listen('.driver.location', (e) => moveCar(e.location, e.heading));
```

(Tên sự kiện bắt đầu bằng `.` để Echo không tự thêm namespace.)

App tài xế subscribe `drivers.${driverId}` và nghe `.offer.created`, `.offer.closed`, `.trip.updated`.

### Fallback khi mất realtime

Realtime chỉ là đường **thông báo**; trạng thái thật luôn ở API. Khi WebSocket rớt:

- Rider poll `GET /trips/{id}` mỗi 3–5 s cho tới khi kết nối lại.
- Driver poll `GET /driver/offers` mỗi 1–2 s (load test `loadtest:contention` dùng đúng cách này).

### Giới hạn và cách scale

Reverb tích hợp trong Laravel for Go giữ danh sách subscription **trong bộ nhớ một tiến trình** và được tài liệu framework mô tả cho môi trường dev. Vì vậy manifest k8s chạy **1 replica** với `strategy: Recreate`. Khi deploy, mọi client kết nối lại (vài giây) và trong lúc đó dùng fallback.

Khi cần nhiều hơn (nhiều chục nghìn kết nối đồng thời hoặc HA thật), thay `reverb` bằng một server tương thích Pusher có khả năng cluster. **Không phải sửa code**, chỉ đổi biến môi trường:

| Lựa chọn | Cách làm |
|---|---|
| **soketi** (tự host) | Deployment `quay.io/soketi/soketi` với `SOKETI_ADAPTER_DRIVER=redis` trỏ vào Valkey, nhiều replica. Đặt `REVERB_HOST=soketi`, `REVERB_PORT=6001`, cùng app id/key/secret |
| **Pusher Channels** (managed) | `REVERB_HOST=api-<cluster>.pusher.com`, `REVERB_PORT=443`, `REVERB_SCHEME=https`, app id/key/secret của Pusher |

Cả hai đều dùng cùng HTTP API publish và cùng chữ ký auth, nên `broadcast.SendNow` và `/broadcasting/auth` giữ nguyên.

## `/ws/driver`

Mô tả giao thức xem [api.md](api.md#get-wsdriver-websocket-gps-khuyến-nghị), logic xem [flows.md §2](flows.md#22-luồng-gps-qua-websocket).

Điểm cần biết khi vận hành:

- **Mỗi pod giữ socket trong RAM.** Đã đo: 20k socket chiếm khoảng 1,2 GB RSS và 144% CPU ở 10k msg/s. Manifest đặt `limits.memory: 1Gi` cho khoảng 15k socket mỗi pod; nhiều hơn thì tăng limit hoặc tăng replica.
- `SERVER_MAX_CONNECTIONS` (mặc định của framework là **8192**) phải lớn hơn số socket mỗi pod. Nếu không, kết nối thứ 8193 bị từ chối: load test 10k socket ban đầu đã gặp 500 lỗi dial. App đặt 65000.
- Ack theo `seq` cho phép app đo RTT và tự giãn nhịp gửi.
- Lúc rolling update, socket bị đóng và app kết nối lại sang pod mới. `maxSurge: 1, maxUnavailable: 0` cùng PDB giữ đủ pod nhận kết nối.
- Qua Cloudflare, WebSocket được hỗ trợ sẵn nhưng có **timeout idle 100 s**. App gửi vị trí mỗi 1–2 s nên không bao giờ chạm tới giới hạn này (xem [deployment/cloudflare.md](deployment/cloudflare.md)).
