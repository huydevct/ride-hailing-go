# ADR-014: Một queue duy nhất, worker `--sleep=0`

**Trạng thái:** Chấp nhận

## Bối cảnh

Bản đầu chia job thành queue `dispatch` và `events`. Đo được: request → offer khoảng **2,4 s** dù vòng ghép cặp chỉ mất khoảng 20 ms.

Nguyên nhân (đọc mã nguồn driver redis của framework):

1. Worker nghe nhiều queue sẽ BLPOP **lần lượt** từng queue với `BlockFor`, nên job ở queue thứ hai chờ hết thời gian block của queue thứ nhất.
2. Khi không có job, worker **ngủ** `--sleep` (mặc định 3 s) trước khi hỏi lại.

## Quyết định

- Mọi job vào queue `default`.
- `BlockFor = 1s` (`bootstrap/app.go`) và worker chạy `queue:work --sleep=0`. BLPOP vẫn chặn phía Valkey, nên đây **không** phải busy-loop.

## Kết quả

request → offer: 2,4 s → **128 ms** (đo một chuyến). Nếu sau này cần ưu tiên (ví dụ `ExpireOffer` trước broadcast), dùng worker riêng cho từng queue thay vì một worker nghe nhiều queue.
