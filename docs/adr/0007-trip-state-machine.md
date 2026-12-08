# ADR-007: Máy trạng thái chuyến đi

**Trạng thái:** Chấp nhận

## Quyết định

```
requested → matching → driver_assigned → driver_arrived → in_progress → completed
    └──────────┴──────────────┴─────────────────┴→ cancelled
driver_assigned / driver_arrived → matching   (tài xế huỷ: ghép lại, khách giữ booking)
```

- Bảng chuyển hợp lệ là **dữ liệu** (`models.tripTransitions`), có unit test.
- **Một cửa duy nhất**: `rides.Transition`. Hàm này kiểm tra chuyển hợp lệ; chạy `UPDATE … SET version = version + 1 WHERE id = ? AND version = ?` (**optimistic concurrency**; 0 dòng thì trả 409 `ErrStaleTrip`); ghi `trip_events`; ghi outbox `trip.<status>`. Tất cả trong transaction của caller.
- Các thao tác có cạnh tranh (accept, huỷ, đóng offer, ghép cặp) **còn** khoá hàng bằng `SELECT … FOR UPDATE` theo thứ tự cố định **trip → offer**. Cột `version` bảo vệ phần còn lại (request song song từ hai thiết bị) và cho client sắp xếp sự kiện realtime.
- `CHECK` constraint trên `status` chặn giá trị rác ngay ở DB.

## Hệ quả

- Lịch sử đầy đủ trong `trip_events` dùng cho audit và đo độ trễ từng giai đoạn.
- Client nhận `version` trong mọi sự kiện và bỏ sự kiện cũ tới muộn.
