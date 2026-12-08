# ADR-002: Đường ghi vị trí

**Trạng thái:** Chấp nhận

## Bối cảnh

10.000 update/s, mỗi update khoảng 100 byte. Chỉ vị trí **mới nhất** cần cho dispatch; lịch sử chỉ cần cho báo cáo và replay, và không cần đủ từng điểm.

## Quyết định

- Vị trí mới nhất chỉ được ghi vào **Valkey** (`HSET` trong Lua `updateLocation`). **Không** có câu ghi Postgres nào trên đường nóng.
- Lịch sử: mỗi pod giữ **1 trên `FLEET_SAMPLE_EVERY` (6)** update vào buffer trong RAM (tối đa 50k mẫu). Tick 2 s ghi xuống PostGIS bằng `INSERT` nhiều dòng (lô 1.000). `RunOnShutdown` flush nốt khi pod tắt.
- ROADMAP gợi ý đi qua Kafka rồi ClickHouse. Bản này ghi thẳng PostGIS theo lô vì đã bỏ Kafka ([ADR-013](0013-queue-instead-of-kafka.md)); có thể đổi đích ghi sang ClickHouse mà không đụng tới đường nóng.

## Hệ quả

- 10k update/s chỉ còn khoảng 1 INSERT / 2 s cho mỗi pod (≈ 833 dòng/giây cho toàn hệ thống).
- Pod bị kill -9 thì mất tối đa 2 s mẫu lịch sử của pod đó. Chấp nhận được vì đây là dữ liệu thống kê.
- Buffer có trần, nên DB chậm không làm pod hết RAM: mẫu bị bỏ và có log cảnh báo.

## Bằng chứng

`make loadtest-location`: 9.806 update/s, p99 6,57 ms, 0 lỗi, Valkey dùng 18 MB.
