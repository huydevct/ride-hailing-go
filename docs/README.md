# Tài liệu: Ride-hailing backend (Go, Laravel for Go)

| Đọc gì | Khi nào |
|---|---|
| [system-design.md](system-design.md) | Bắt đầu ở đây: kiến trúc, tiến trình, dữ liệu nằm ở đâu, cơ chế đảm bảo tính đúng, mô hình lỗi |
| [flows.md](flows.md) | **Luồng hoạt động chi tiết**: GPS, báo giá, đặt xe, outbox, ghép cặp, accept/decline/expire, vòng đời, huỷ, surge, hồi phục, realtime, kèm sơ đồ tuần tự |
| [code-walkthrough.md](code-walkthrough.md) | **Logic code theo từng package**: đọc code từ đâu, hàm nào làm gì, vì sao viết như vậy |
| [database.md](database.md) | Bảng, index, ràng buộc Postgres; key và Lua script trong Valkey |
| [api.md](api.md) | REST, WebSocket GPS, sự kiện realtime, mã lỗi, ví dụ JSON thật |
| [realtime.md](realtime.md) | Reverb, auth kênh private, client mẫu, cách scale |
| [deployment/README.md](deployment/README.md) | Chạy local, Docker Compose, image, **biến môi trường**, checklist production |
| [deployment/kubernetes.md](deployment/kubernetes.md) | **Deploy lên Kubernetes / k3s** bằng kustomize |
| [deployment/cloudflare.md](deployment/cloudflare.md) | **Cloudflare**: DNS proxy hoặc Tunnel, TLS, WebSocket, WAF, rate limit, xử lý sự cố |
| [testing-and-benchmarks.md](testing-and-benchmarks.md) | Mỗi tuyên bố được chứng minh bằng gì, kèm số đo thật |
| [runbooks.md](runbooks.md) | Vận hành: cảnh báo, sự cố thường gặp, lệnh hay dùng |
| [adr/](adr/README.md) | 15 quyết định thiết kế (ADR) |

## Đọc theo vai trò

- **Backend dev mới vào:** system-design → flows (mục 1, 4–7) → code-walkthrough → database.
- **Mobile dev:** api → realtime → flows §2 (GPS) và §14 (realtime).
- **DevOps / SRE:** deployment/README → kubernetes → cloudflare → runbooks.
- **Reviewer kiến trúc:** system-design → adr → testing-and-benchmarks.

## Thuật ngữ

| Thuật ngữ | Nghĩa |
|---|---|
| Quote | Báo giá có hạn 5 phút; đặt xe bằng `quote_id` để chốt giá |
| Offer | Lời mời một tài xế nhận một chuyến; có hạn 10 s |
| Reservation | Trạng thái `reserved` của tài xế trong Valkey trong lúc chờ trả lời offer |
| Fence (fencing token) | Số tăng dần mỗi lần tài xế được giữ chỗ; chứng minh offer/accept thuộc đúng lần giữ chỗ hiện tại |
| Hold | Khoản tiền giữ chỗ khi đặt xe: `held → captured | released` |
| Surge | Hệ số nhân giá theo cung/cầu của ô H3 |
| H3 | Hệ lưới lục giác của Uber; res 8 có ô cạnh khoảng 0,46 km |
| Outbox / inbox | Bảng sự kiện ghi cùng transaction / bảng đánh dấu sự kiện đã xử lý |
| Tick | Vòng lặp định kỳ trong tiến trình (Laravel for Go) |
| Recovery sweep | Tick đẩy lại việc bị rơi do sự cố |
