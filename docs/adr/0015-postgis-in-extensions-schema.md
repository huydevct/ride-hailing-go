# ADR-015: PostGIS trong schema `extensions`

**Trạng thái:** Chấp nhận

## Bối cảnh

Image `postgis/postgis` cài PostGIS vào `public` của `POSTGRES_DB`. Lệnh `migrate:fresh` của framework xoá mọi bảng và view trong `public`, gặp view của PostGIS (`geography_columns`, `geometry_columns`) và thất bại.

## Quyết định

- Migration `enable_postgis` (chạy ngoài transaction): `CREATE SCHEMA extensions; CREATE EXTENSION postgis SCHEMA extensions`.
- `DATABASE_URL` có `search_path=public,extensions`, nên SQL dùng `ST_*` và `geography` không cần ghi tiền tố schema.
- Database của ứng dụng được tạo **trống** bằng `deploy/postgres/init.sql` (compose) hoặc ConfigMap `postgres-init` (k3s), không dùng `POSTGRES_DB`.

## Hệ quả

`public` chỉ chứa bảng của ứng dụng, nên `migrate:fresh` chạy được ở local và trong test. Quên `search_path` sẽ gây lỗi `type "geography" does not exist`: [deployment/README.md](../deployment/README.md) ghi rõ yêu cầu này.
