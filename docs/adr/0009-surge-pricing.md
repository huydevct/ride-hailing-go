# ADR-009: Surge pricing

**Trạng thái:** Chấp nhận

## Quyết định

- Đơn vị: ô **H3 res 8** (cạnh khoảng 0,46 km), `PRICING_H3_RESOLUTION`.
- **Cầu:** mỗi chuyến đặt thành công `HINCRBY rh:{city}:demand:<phút> <cell> 1` (TTL 15 phút). Cửa sổ trượt 5 phút bằng tổng 5 bucket.
- **Cung:** số tài xế `available` hiện tại trong ô (quét GEO set rồi đổi toạ độ sang H3).
- **Công thức** (tick 15 s, khoá cluster):

  ```
  ratio = cầu / max(cung, 1)
  raw   = clamp(1 + 0,5 × (ratio − 1), 1, 3,0)
  next  = prev + 0,3 × (raw − prev)        # EWMA
  làm tròn 0,1; ô nào ≤ 1 thì xoá
  ```
- Quote chốt surge trong 5 phút, nên khách trả đúng giá đã thấy.

## Vì sao làm mượt và có trần

Không làm mượt thì một đợt 20 request trong 1 phút làm giá nhảy từ 1,0 lên 3,0 rồi rơi về 1,0 ngay tick sau: khách thấy giá "giật". EWMA α = 0,3 cần khoảng 6 tick (90 s) để đi được khoảng 90% quãng tới đích. Trần 3,0 là giới hạn nghiệp vụ.

## Bằng chứng

Unit test `TestSurgeRisesGraduallyAndIsCapped`, `TestSurgeDecaysWhenDemandFalls`, `TestSurgeStaysAtOneWhenSupplyCoversDemand`. `make loadtest-hotspot` (3.000 khách trong 0,4 km): surge đi 1,6 → 2,0 → 2,3 → 2,5 qua các tick.
