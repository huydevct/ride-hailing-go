# ADR-011: Backpressure cho update vị trí

**Trạng thái:** Chấp nhận

## Quyết định (tất cả nằm trong Lua `updateLocation`, một round-trip)

1. **Bỏ update cũ:** `ts` của client ≤ `ts` đã lưu thì trả ack `stale`. Gói tin đến lệch thứ tự không đè lên vị trí mới hơn.
2. **Throttle theo tài xế:** cách update được chấp nhận trước đó < `FLEET_MIN_UPDATE_MS` (1.000 ms) thì trả `throttled`; app giãn nhịp gửi. Throttle dùng thời gian của **server** (`recv`), không tin đồng hồ của thiết bị.
3. **Heartbeat TTL 30 s:** `seen` được ghi trong ZSET `heartbeats`; sweep đưa tài xế `available` im lặng về `offline` (chỉ tài xế rảnh, không gỡ tài xế đang chở khách).
4. **Ack theo `seq`** cho mọi message, để app đo RTT và tự điều tiết.
5. Giới hạn kích thước message 1 KB, timeout đọc 60 s, `SERVER_MAX_CONNECTIONS` 65.000.

## Bằng chứng

`TestLocationUpdatesDropStaleAndTooFrequentOnes`, `TestSilentDriversGoOffline`; load test 20k socket: 0 lỗi.
