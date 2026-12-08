# ADR-001: Chỉ mục không gian cho "tìm tài xế gần"

**Trạng thái:** Chấp nhận

## Bối cảnh

Mỗi vòng ghép cặp cần "N tài xế **rảnh** gần điểm đón nhất trong bán kính r". Cùng lúc đó, chỉ mục phải hấp thụ khoảng 10.000 cập nhật vị trí mỗi giây. ROADMAP yêu cầu benchmark 3 phương án với 50k tài xế:

1. Valkey `GEOSEARCH` (geohash 52 bit trong sorted set).
2. Ô **H3** res 8 trong Valkey: mỗi ô là một SET; khi tìm thì `gridDisk(k)` rồi `SUNION`, và lọc khoảng cách trong ứng dụng.
3. PostGIS: cột `geography(Point)` + GiST, `ST_DWithin` + `ORDER BY <->`.

## Đo được (`make bench-geo`, 50k tài xế, 5.000 truy vấn, top 20)

| | Bộ nhớ | p50 (3 km) | p99 (3 km) | p99 (1 km) |
|---|---|---|---|---|
| Valkey GEOSEARCH | 3,2 MiB | 1,87 ms | 11,44 ms | 1,71 ms |
| Valkey H3 cells | 2,4 MiB | 11,03 ms | 26,61 ms | 14,38 ms |
| PostGIS GiST | 7,9 MiB | **0,17 ms** | **0,46 ms** | 0,61 ms |

Ngoài dự đoán của ROADMAP ("H3 + Valkey cho vị trí nóng"), **H3 thua cả hai**. Với r = 3 km phải gộp 61 ô, kéo toạ độ của *mọi* tài xế trong vùng về ứng dụng rồi mới lọc. PostGIS **đọc** nhanh nhất vì GiST + KNN `<->` dừng ngay khi đủ 20 kết quả.

## Quyết định

- **Vị trí nóng và tìm kiếm: Valkey GEO** (`rh:{city}:geo:available`, chỉ chứa tài xế rảnh).
- **Lịch sử, báo cáo: PostGIS** (`driver_location_samples`).
- **H3** chỉ dùng làm đơn vị tổng hợp cho surge ([ADR-009](0009-surge-pricing.md)), không dùng để tìm kiếm.

## Vì sao không dùng PostGIS cho đường nóng dù đọc nhanh hơn

Benchmark đo **đọc trên bảng tĩnh**. Đường nóng thật là 10k `UPDATE`/s cộng đọc đồng thời:

- Mỗi update vị trí trong Postgres là một tuple MVCC mới, kèm WAL, cập nhật GiST và autovacuum. Với 10k/s, phần ghi đó sẽ chiếm phần lớn I/O của chính database đang phục vụ chuyến đi, offer và outbox.
- Trạng thái `available → reserved` phải nguyên tử **cùng với** vị trí. Trong Valkey đó là một Lua script và một round-trip; trong Postgres là transaction cộng khoá hàng, cạnh tranh với 5.000 reserve đồng thời.
- Valkey cho phép chỉ giữ tài xế **rảnh** trong chỉ mục (Lua thêm/bớt khi đổi trạng thái), nên không cần lọc `WHERE status = 'available'` lúc tìm.

## Hệ quả

- p99 11,4 ms ở 3 km vượt mục tiêu 10 ms của ROADMAP một chút trong benchmark tuần tự một client. Dispatch thật tìm **vòng 1 km trước** (p99 1,7 ms) và chỉ mở rộng khi vòng trong không có ai.
- Nếu Valkey trở thành nút thắt khi tìm kiếm ở mật độ rất cao, phương án dự phòng đã có số đo: bản sao chỉ-đọc của vị trí trong PostGIS, cập nhật theo lô.
