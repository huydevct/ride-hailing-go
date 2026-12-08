# Architecture Decision Records

Mỗi quyết định thiết kế lớn có một ADR: bối cảnh, quyết định, các phương án đã cân nhắc, hệ quả, và **bằng chứng** (test hoặc benchmark). ADR 001–011 tương ứng với danh sách trong ROADMAP §3; ADR 012–015 ghi lại các điểm triển khai khác với ROADMAP.

| # | Quyết định | Trạng thái |
|---|---|---|
| [001](0001-spatial-index.md) | Chỉ mục không gian: Valkey GEO cho vị trí nóng, PostGIS cho lịch sử; H3 chỉ dùng cho surge | Chấp nhận |
| [002](0002-location-write-path.md) | Vị trí mới nhất chỉ nằm ở Valkey; lịch sử lấy mẫu 1/6, ghi theo lô | Chấp nhận |
| [003](0003-city-sharding.md) | Shard theo thành phố: hash tag `{city}` trong mọi key | Chấp nhận |
| [004](0004-atomic-driver-reservation.md) | Giữ chỗ tài xế bằng Lua + fencing token, cộng partial unique index | Chấp nhận |
| [005](0005-offer-lifecycle.md) | Offer tuần tự, timeout 10 s, recovery sweep | Chấp nhận |
| [006](0006-matching-algorithm.md) | Greedy theo từng chuyến (live); Hungarian theo lô đã đo, chờ bật | Chấp nhận |
| [007](0007-trip-state-machine.md) | State machine + optimistic concurrency (`version`) | Chấp nhận |
| [008](0008-idempotency-outbox-inbox.md) | Idempotency-Key, transactional outbox, inbox | Chấp nhận |
| [009](0009-surge-pricing.md) | Surge theo ô H3, cửa sổ 5 phút, EWMA, trần 3,0 | Chấp nhận |
| [010](0010-eta.md) | ETA v1 = haversine × 1,3 ở 25 km/h | Chấp nhận (v2 OSRM: hoãn) |
| [011](0011-backpressure.md) | Bỏ update cũ, throttle 1/giây, heartbeat TTL 30 s | Chấp nhận |
| [012](0012-modular-monolith.md) | Modular monolith trên Laravel for Go thay vì 5 microservice | Chấp nhận |
| [013](0013-queue-instead-of-kafka.md) | Outbox → queue trên Valkey thay vì Kafka/Redpanda | Chấp nhận |
| [014](0014-single-queue-sleep-zero.md) | Một queue duy nhất, worker `--sleep=0` | Chấp nhận |
| [015](0015-postgis-in-extensions-schema.md) | PostGIS trong schema `extensions` | Chấp nhận |
