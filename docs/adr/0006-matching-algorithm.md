# ADR-006: Thuật toán ghép cặp

**Trạng thái:** Chấp nhận. v1 chạy live; v2 đã cài đặt và đo, chưa bật.

## v1: greedy theo từng chuyến (đang chạy)

Mỗi chuyến tự tìm ứng viên theo vòng mở rộng 1 → 2 → 3 km, chấm điểm và giữ chỗ người tốt nhất còn rảnh:

```
cost = max(ETA, 30 s) × (1 + 0,1 × (5 − rating))
                      × (1 + 0,5 × (1 − acceptance_rate))
                      × (1,2 nếu đang chạy ngược hướng > 90° và cách > 200 m)
```

- ETA chặn dưới 30 s để chênh lệch vài chục mét không lấn át rating.
- Tỉ lệ nhận chuyến làm mượt bằng prior `(accepted+8)/(received+10)`.
- Hướng di chuyển: tài xế đang đi ra xa phải quay đầu, nên ETA thật lớn hơn ETA đường chim bay.

## v2: batch matching (Hungarian)

`dispatch.Optimal` giải bài toán gán chi phí nhỏ nhất (Hungarian, O(n³), tự bổ sung ma trận chữ nhật) trên một cửa sổ 2 s gồm mọi yêu cầu và mọi tài xế rảnh trong vùng. `dispatch.Greedy` là baseline theo lô.

`make matching-compare`:

| Kịch bản | Greedy | Hungarian |
|---|---|---|
| 30 yêu cầu / 40 tài xế | ETA tb 129 s, ghép 99,8% | **110 s (−15,2%)**, 100% |
| 40 / 40 | 165 s, 95,8% | **147 s (−11,0%)**, 100% |

Thời gian giải: 67–102 µs mỗi cửa sổ.

## Vì sao chưa bật v2 trên đường live

- Batch thêm trung bình 1 s độ trễ (nửa cửa sổ), trong khi mục tiêu ROADMAP là p95 < 2 s.
- Lợi ích chỉ có khi **nhiều yêu cầu cạnh tranh cùng một nhóm tài xế** (giờ cao điểm, điểm nóng). Khi thấp điểm, mỗi cửa sổ chỉ có 0–1 yêu cầu và batch không khác greedy.
- Bật v2 cần một bộ điều phối theo cửa sổ (một leader cho mỗi vùng H3 res 6 hoặc 7, khoá Valkey) thay vì job theo từng chuyến. Phần reserve, offer và fence giữ nguyên.

**Đề xuất:** chỉ bật batch cho các ô đang surge (đó chính là lúc có cạnh tranh), còn lại giữ greedy.
