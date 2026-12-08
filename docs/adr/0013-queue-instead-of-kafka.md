# ADR-013: Queue trên Valkey thay vì Kafka/Redpanda

**Trạng thái:** Chấp nhận (khác với ROADMAP)

## Bối cảnh

ROADMAP dùng Redpanda cho các sự kiện `trip.*`, `offer.*` và mẫu vị trí. Laravel for Go có sẵn queue (driver redis/database/sqs), job hẹn giờ, retry/backoff, `failed_jobs` và tick.

## Quyết định

- Sự kiện: **transactional outbox** (Postgres), relay đẩy thành job `DeliverEvent` trên queue Valkey. Consumer là job có inbox.
- Job hẹn giờ (hết hạn offer, retry ghép cặp) dùng `queue.Delay` của framework, thay cho topic delay tự dựng trên Kafka.
- Mẫu vị trí: buffer trong pod rồi ghi PostGIS theo lô ([ADR-002](0002-location-write-path.md)), không qua message bus.

## Đánh đổi

| | Kafka | Queue Valkey + outbox |
|---|---|---|
| Thứ tự theo key | Có (partition) | Không: client sắp xếp theo `version` |
| Replay lịch sử | Có (log giữ lại) | Không, nhưng outbox giữ sự kiện 7 ngày và có thể publish lại |
| Nhiều consumer group độc lập | Có | Một consumer (`DeliverEvent`) định tuyến; thêm consumer bằng cách thêm nhánh hoặc thêm job |
| Vận hành | Cụm broker, schema registry | Valkey (vốn đã cần cho GEO) |
| Job hẹn giờ | Phải tự làm | Có sẵn |

Hệ thống cần độ trễ thấp và tính đúng (đã đạt), không cần stream analytics. Khi cần thêm (ví dụ đẩy sự kiện sang data warehouse), relay có thể giao **thêm** cho Kafka mà không đổi phần còn lại.
