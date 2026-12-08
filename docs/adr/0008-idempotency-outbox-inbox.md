# ADR-008: Idempotency, outbox và inbox

**Trạng thái:** Chấp nhận

## Bối cảnh

Mạng di động hay retry. Worker có thể chết giữa chừng. Mọi bước đều có thể bị **lặp**, và không bước nào được **mất**.

## Quyết định

**Idempotency-Key khi đặt xe** (`POST /trips`, header bắt buộc):

- Bảng `idempotency_keys (rider_id, key) UNIQUE`, `request_hash = sha256(quote_id)`, `trip_id`. Bản ghi được tạo trong cùng transaction với chuyến.
- Cùng key + cùng hash trả **200** và chuyến cũ; cùng key + khác hash trả **422**; hai request song song cùng key thì bên thua bắt unique violation và trả chuyến của bên thắng.

**Transactional outbox:**

- Thay đổi trạng thái và sự kiện (`outbox_events`) được commit **cùng một transaction**.
- Relay (tick 100 ms trên mọi worker): **claim** (`FOR UPDATE SKIP LOCKED`, lease `claimed_until` 30 s) → **deliver** (đẩy job `DeliverEvent`) → **mark** `published_at`. Chết giữa chừng thì sự kiện bị giao lặp sau 30 s, không bao giờ bị mất.

**Inbox:**

- `outbox.Once(consumer, event_id, fn)`: `INSERT … ON CONFLICT DO NOTHING` vào `inbox_events`, rồi chạy `fn` trong **cùng transaction**. Bản lặp không làm gì; nếu `fn` lỗi thì inbox cũng rollback và lần retry sau xử lý lại.

**Retry và DLQ:** thay cho retry topic và DLQ của Kafka: `Tries`/`Backoff` của job, rồi bảng `failed_jobs` (`queue:failed`, `queue:retry`).

## Bằng chứng

`TestRequestingATripIsIdempotent`, `TestReusingAKeyForAnotherQuoteIsRejected`, `TestARepeatedEventIsHandledOnce`; chaos: "every outbox event was published".
