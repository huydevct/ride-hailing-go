# Runbooks vận hành

Mỗi mục gồm: triệu chứng, cách xác nhận, và cách xử lý. Các lệnh `app …` chạy trong pod, ví dụ `kubectl -n ride-hailing exec deploy/worker -- /app/app …`. Ở local thì dùng `go run . …`.

## Lệnh hay dùng

| Mục đích | Lệnh |
|---|---|
| SLI ghép cặp 1 giờ qua | `app report:dispatch --since=1h` |
| Kiểm tra bất biến (chỉ đọc) | `app chaos:verify` |
| Job thất bại | `app queue:failed`, `app queue:retry <id|all>`, `app queue:forget <id>` |
| Tạm dừng / chạy lại queue | `app queue:pause default`, `app queue:continue default` |
| Khởi động lại worker một cách êm | `app queue:restart` (worker xong job hiện tại rồi thoát; k8s tạo lại pod) |
| Token để debug | `app token:issue rider 123 --ttl=10m` |
| Độ dài queue | `valkey-cli llen 'queues:{default}'`; số job hẹn giờ: `valkey-cli zcard 'queues:{default}:delayed'` |
| Tài xế rảnh trong thành phố | `valkey-cli zcard 'rh:{hn}:geo:available'` |
| Trạng thái một tài xế | `valkey-cli hgetall 'rh:{hn}:driver:42'` |

## Cảnh báo nên có

| Cảnh báo | Truy vấn / nguồn | Ngưỡng gợi ý |
|---|---|---|
| Outbox tồn đọng | `SELECT count(*), extract(epoch FROM now() - min(created_at)) FROM outbox_events WHERE published_at IS NULL` | > 1.000 dòng hoặc dòng cũ nhất > 30 s |
| Queue dài | `LLEN queues:{default}` | > 5.000 trong 2 phút |
| Ghép cặp chậm | `report:dispatch`, p95 request → assigned | > 5 s trong 10 phút |
| Tỉ lệ huỷ do không có xe | `SELECT count(*) FILTER (WHERE cancel_reason='no_drivers_available')::float / count(*) FROM trips WHERE requested_at > now() - interval '15 min'` | > 20% |
| Job thất bại | `SELECT count(*) FROM failed_jobs WHERE failed_at > now() - interval '5 min'` | > 0 |
| Socket GPS | `rate(container_cpu)` của `location`, số pod ở `maxReplicas` | HPA chạm trần |
| Valkey bộ nhớ | `INFO memory` `used_memory` / `maxmemory` | > 80% (policy `noeviction`: đầy thì ghi lỗi) |

---

## 1. Khách chờ lâu, không có tài xế nhận

**Xác nhận**

```bash
app report:dispatch --since=15m
valkey-cli zcard 'rh:{hn}:geo:available'          # có tài xế rảnh không?
valkey-cli llen 'queues:{default}'                # queue có tồn đọng không?
```

**Xử lý theo nguyên nhân**

- **Không có tài xế rảnh** (`geo:available` gần 0): đây là thiếu cung thật. Surge sẽ tăng giá (xem `/internal/surges`). Có thể nới `DISPATCH_MATCH_DEADLINE` để khách chờ lâu hơn trước khi bị huỷ.
- **Có tài xế nhưng offer liên tục `expired`**: app tài xế không nhận được offer (Reverb chết hoặc app không poll). Kiểm tra `kubectl get pods -l app.kubernetes.io/name=reverb` và tỉ lệ `expired` trong `trip_offers`.
- **Queue dài**: worker không theo kịp. `kubectl scale deploy/worker --replicas=<n>` (hoặc nâng `maxReplicas` của HPA). Nhớ rằng mỗi worker dùng `DB_MAX_CONNECTIONS` kết nối DB.
- **Outbox tồn đọng nhưng queue ngắn**: relay không chạy, tức là không có worker nào sống. Kiểm tra pod `worker`.

## 2. Nghi ngờ một tài xế bị gán 2 chuyến

Trường hợp này về nguyên tắc **không thể xảy ra** (partial unique index). Xác nhận:

```bash
app chaos:verify
```

```sql
SELECT driver_id, array_agg(id) FROM trips
WHERE status IN ('driver_assigned','driver_arrived','in_progress')
GROUP BY driver_id HAVING count(*) > 1;
```

Nếu có kết quả thì là bug nghiêm trọng: lưu lại `trip_events` và `trip_offers` của các chuyến đó, rồi mở sự cố.

## 3. Tài xế kẹt ở `reserved` / `on_trip` trong Valkey

**Triệu chứng:** tài xế báo "không nhận được chuyến", `hgetall` thấy `status=reserved` hoặc `on_trip` mà Postgres không có offer pending hoặc chuyến active tương ứng. `chaos:verify` báo FAIL ở mục *every busy driver in Valkey matches Postgres*.

**Tự hồi phục:** `reserved` quá `FLEET_RESERVATION_TTL` (20 s) sẽ được `SweepReservations` nhả trong vòng 5 s. `on_trip` **không** tự nhả (sweep không đoán được chuyến đã xong chưa).

**Xử lý thủ công** cho `on_trip` lệch (ví dụ do Valkey bị restore từ bản cũ):

```bash
# xem chuyến Valkey đang giữ
valkey-cli hmget 'rh:{hn}:driver:42' status trip fence
# xác nhận trong Postgres chuyến đó đã kết thúc
psql -c "select id,status from trips where id = <trip>"
# đưa tài xế về offline; tài xế bật lại "nhận chuyến" trong app là xong
valkey-cli hset 'rh:{hn}:driver:42' status offline
valkey-cli hdel 'rh:{hn}:driver:42' trip
```

## 4. Valkey restart / mất dữ liệu

**Ảnh hưởng:** vị trí và trạng thái tài xế, quote, surge, **queue**.

**Diễn biến tự động:**

1. Tài xế gửi vị trí tiếp theo, `updateLocation` ghi lại vị trí nhưng `status` lúc này là `offline`. App nhận ack `status: offline`, khác với trạng thái app đang có, nên **gọi lại `PUT /availability`** (app phải làm việc này).
2. Recovery sweep (5 s) tìm chuyến `requested`/`matching` không có offer pending và offer pending đã quá hạn, rồi đẩy lại job.
3. Surge về 1,0 rồi tăng dần lại.

**Cần làm:**

- Khách đang giữ quote sẽ nhận 422 *"quote expired"*; app tự xin báo giá lại.
- Tài xế đang chở khách mất trạng thái `on_trip`. Chuyến vẫn chạy bình thường vì Postgres là nguồn sự thật, nhưng tài xế có thể xuất hiện `available` nếu bấm online. Chặn cuối cùng vẫn là unique index: accept một offer mới sẽ thất bại. Để chắc chắn, sau sự cố chạy:

```sql
-- danh sách tài xế đang có chuyến active; đối chiếu và set lại on_trip nếu cần
SELECT driver_id, id AS trip_id FROM trips WHERE status IN ('driver_assigned','driver_arrived','in_progress');
```

## 5. Postgres failover / mất kết nối

API trả 5xx trong lúc failover; job lỗi được retry (`MatchTrip` 3 lần, `DeliverEvent` 5 lần). Client đặt xe retry với **cùng `Idempotency-Key`**, nên không tạo chuyến trùng. Sau khi DB lên lại, recovery sweep đẩy lại các chuyến dở dang. Job hết số lần retry nằm trong `failed_jobs`:

```bash
app queue:failed
app queue:retry all
```

(Mọi job đều idempotent, nên retry lại toàn bộ là an toàn.)

## 6. Reverb chết hoặc mất realtime

Client chuyển sang poll (`GET /trips/{id}`, `GET /driver/offers`). `DeliverEvent` thất bại khi không publish được tới Reverb và sẽ retry (backoff 1 s, 5 s). Sau 5 lần thì job vào `failed_jobs`. Sự kiện realtime bị bỏ lỡ **không** ảnh hưởng tính đúng: offer vẫn hết hạn và chuyển người khác, chuyến vẫn đúng trạng thái.

```bash
kubectl -n ride-hailing rollout restart deploy/reverb
app queue:retry all          # gửi lại các sự kiện còn ý nghĩa (tuỳ chọn)
```

Đẩy lại sự kiện cũ là vô hại vì client bỏ qua sự kiện có `version` nhỏ hơn version đang hiển thị.

## 7. Surge quá cao hoặc kẹt

```bash
curl -H "X-Internal-Token: $INTERNAL_TOKEN" http://api.ride-hailing.svc/api/v1/internal/surges
```

Hạ khẩn cấp: `valkey-cli del 'rh:{hn}:surge'`. Giá về 1,0 ngay; tick kế tiếp (≤ 15 s) tính lại từ dữ liệu thật và chỉ tăng dần theo EWMA. Quote đã phát vẫn giữ giá cũ tới khi hết hạn (5 phút).

Hiện **chưa có công tắc tắt hẳn surge** (không thể scale worker về 0 vì worker cũng làm dispatch). Nếu nghiệp vụ cần, thêm cờ `PRICING_SURGE_ENABLED` vào `services.Pricing` và kiểm tra cờ này trong tick `surge`.

## 8. Deploy hỏng

```bash
kubectl -n ride-hailing rollout undo deploy/api deploy/location deploy/worker
```

Migration là forward-only và luôn tương thích ngược, nên image cũ chạy được trên schema mới (xem [deployment/kubernetes.md §6](deployment/kubernetes.md#6-nâng-cấp-release-mới)).

## Dọn outbox / inbox

Bảng `outbox_events` và `inbox_events` tăng theo số sự kiện (khoảng 6–8 sự kiện mỗi chuyến). Dọn định kỳ (ví dụ CronJob hằng ngày):

```sql
DELETE FROM outbox_events WHERE published_at < now() - interval '7 days';
DELETE FROM inbox_events  WHERE processed_at < now() - interval '7 days';
DELETE FROM idempotency_keys WHERE created_at < now() - interval '2 days';
```

Inbox phải được giữ **lâu hơn** thời gian tối đa một sự kiện có thể bị giao lặp (lease 30 s cộng số lần retry), nên 7 ngày là rất an toàn. Bảng `driver_location_samples` nên partition theo ngày và drop partition cũ (ví dụ giữ 30 ngày).
