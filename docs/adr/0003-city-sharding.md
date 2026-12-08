# ADR-003: Chia shard theo thành phố

**Trạng thái:** Chấp nhận

## Bối cảnh

Một chuyến đi không bao giờ vượt ranh giới thành phố, nên thành phố là shard key tự nhiên. Lua script thao tác nhiều key cùng lúc (hash tài xế + GEO + ZSET); trong Valkey Cluster, mọi key của một script phải nằm cùng một slot.

## Quyết định

- Mọi key có tiền tố `rh:{<city>}:`. Phần `{…}` là hash tag, nên mọi key của một thành phố cùng một slot.
- Mỗi deployment phục vụ đúng một `RIDE_CITY`. JWT mang claim `city` và bị từ chối ở thành phố khác.
- Bảng `trips` có cột `city`.
- Thay cho partition key Kafka của ROADMAP (đã bỏ Kafka): queue dùng chung, nhưng mỗi thành phố có thể dùng queue riêng bằng cách đặt `REDIS_QUEUE`.

## Hệ quả

- Scale ngang bằng cách thêm thành phố: thêm một bộ Deployment, và Valkey Cluster phân phối slot.
- Một thành phố rất lớn vẫn nằm trong **một** slot, nên bị giới hạn bởi một shard Valkey (khoảng 100k thao tác Lua/s, gấp khoảng 10 lần mức đã đo). Muốn hơn nữa thì chia theo vùng (`{hn-north}`, `{hn-south}`), nhưng lúc đó cần xử lý tài xế ở gần ranh giới vùng.
