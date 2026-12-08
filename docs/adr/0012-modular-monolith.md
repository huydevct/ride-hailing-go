# ADR-012: Modular monolith trên Laravel for Go

**Trạng thái:** Chấp nhận (khác với ROADMAP)

## Bối cảnh

ROADMAP dự kiến monorepo `go.work` với 5 service (location, trip, matching, realtime, pricing), gRPC/proto, sqlc/goose. Yêu cầu triển khai lại là dùng **Laravel for Go** (`go.laravel.com`).

## Quyết định

Một module Go (`app`), một binary, **nhiều vai trò khi chạy**:

| Vai trò (ROADMAP) | Ở đây |
|---|---|
| location-svc | `serve` (Deployment `location`, chỉ nhận `/ws/driver`) |
| trip-api + pricing | `serve` (Deployment `api`) |
| matching-svc | `queue:work` (Deployment `worker`) |
| realtime-gw | `reverb:start` |

Ranh giới domain được giữ bằng **package** (`fleet`, `dispatch`, `rides`, `pricing`, `outbox`) với phụ thuộc một chiều. Giao tiếp *bất đồng bộ* giữa các bước vẫn đi qua outbox → queue → consumer idempotent, đúng như hệ phân tán.

## Hệ quả

- Không cần gRPC, proto, service discovery, hay hợp đồng phiên bản giữa các service. Mỗi lần deploy là một image.
- Vẫn scale độc lập từng vai trò (Deployment riêng, HPA riêng).
- Mất: cách ly lỗi ở mức tiến trình giữa các domain cùng vai trò (bug ở pricing có thể làm sập pod `api`), và khả năng dùng ngôn ngữ khác cho từng service.
- Khi cần tách thật (ví dụ đội riêng cho location), ranh giới package đã sẵn: `fleet` chỉ phụ thuộc Valkey.
