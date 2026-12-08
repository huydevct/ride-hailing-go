# ADR-004: Giữ chỗ tài xế nguyên tử, có fencing token

**Trạng thái:** Chấp nhận

## Bối cảnh

Hai vòng ghép cặp cho hai chuyến khác nhau có thể cùng chọn một tài xế gần nhất. Nếu chỉ dựa vào "đọc trạng thái rồi ghi", hai bên đều thấy `available` và tài xế bị gán hai chuyến. Thêm vào đó: worker có thể chết sau khi giữ chỗ, reservation bị nhả, tài xế được giữ cho chuyến khác, và **sau đó** tài xế bấm nhận offer cũ.

## Quyết định

Ba lớp bảo vệ:

1. **Lua `reserve`**: kiểm tra `status == available` và chuyển sang `reserved` trong một bước nguyên tử, đồng thời `fence = HINCRBY fence 1` và ghi `trip`. Bên thua nhận 0 và thử ứng viên tiếp theo.
2. **Fencing token**: fence được lưu vào `trip_offers.fence`. Lua `assign` chỉ chuyển `reserved → on_trip` khi `trip` **và** `fence` khớp; `release` cũng kiểm tra fence. Reservation cũ hay accept muộn đều thất bại, và sweep nhả bằng fence cũ không ảnh hưởng reservation mới.
3. **Postgres partial unique index** `trips_one_active_trip_per_driver`: kể cả khi Valkey mất dữ liệu hoặc có bug trong Lua, database vẫn không cho một tài xế có hai chuyến active.

Reservation có hạn (`FLEET_RESERVATION_TTL` = 20 s > offer timeout 10 s), ghi trong ZSET `reservations`; `SweepReservations` nhả các reservation quá hạn.

## Phương án đã loại

- `WATCH/MULTI`: phải retry khi tranh chấp; 5.000 request đồng thời sẽ làm số lần retry bùng nổ.
- Khoá phân tán (Redlock) theo tài xế: thêm round-trip và vẫn cần fencing.
- Chỉ dùng `SELECT … FOR UPDATE` trong Postgres: đúng, nhưng chuyển toàn bộ tranh chấp nóng vào DB chính.

## Bằng chứng

- `TestOnlyOneOfManyConcurrentReservationsWins`: 200 goroutine cùng reserve một tài xế, đúng 1 thắng.
- `TestAStaleFenceCannotAssignOrRelease`.
- `make loadtest-contention`: 5.000 khách / 1.000 tài xế, **0** chuyến active trùng, **0** offer chồng lấn thời gian.
- `make chaos-matching`: kill -9 worker giữa lúc offer pending, Valkey vẫn khớp Postgres.
