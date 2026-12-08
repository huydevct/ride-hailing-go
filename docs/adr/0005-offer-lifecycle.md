# ADR-005: Vòng đời offer và hồi phục

**Trạng thái:** Chấp nhận

## Quyết định

- Offer được gửi **tuần tự**: mỗi chuyến tại một thời điểm chỉ chờ **một** tài xế (`trip_offers_one_pending_per_trip`). Gửi song song cho nhiều người thì nhanh hơn, nhưng sẽ giữ chỗ nhiều tài xế cho một khách và phải huỷ offer của người tới sau.
- Timeout **10 s** (`DISPATCH_OFFER_TIMEOUT`) bằng job `ExpireOffer` được hẹn giờ. Job này dispatch **trong** transaction tạo offer, nên chỉ thực sự được đẩy lên queue sau khi commit.
- Từ chối hoặc hết hạn: nhả tài xế (đúng fence), ghi outbox `offer.declined|expired`, consumer đẩy `MatchTrip`. Tài xế đã nhận offer cho chuyến này bị loại vĩnh viễn khỏi chuyến đó.
- Ghi lại số offer cho mỗi chuyến (`trips.offers_count`) và cho mỗi tài xế (`offers_received`/`offers_accepted`, dùng cho tỉ lệ nhận chuyến).
- Quá **90 s** (`DISPATCH_MATCH_DEADLINE`) không ai nhận: huỷ `no_drivers_available`, hoàn tiền giữ chỗ.

## Hồi phục

Mọi bước đều **idempotent** (khoá theo chuyến, kiểm tra trạng thái trong transaction, inbox), nên chiến lược hồi phục rất đơn giản: **thà đẩy lại thừa còn hơn đánh rơi**. Tick `dispatch-recovery` (5 s, khoá cluster) quét:

- chuyến `requested` > 5 s, hoặc `matching` không có offer pending và không đổi > timeout + 5 s → `MatchTrip`;
- offer pending quá hạn > 3 s → `ExpireOffer`;
- reservation quá hạn và heartbeat quá hạn trong Valkey.

## Bằng chứng

`TestAnUnansweredOfferExpiresAndMovesOn`, `TestADeclinedOfferMovesToTheNextDriver`, `TestATripNobodyTakesIsCancelledAndTheHoldReleased`, `TestRecoveryRequeuesTripsThatLostTheirJob`; `make chaos-matching` (9/9 bất biến đạt sau kill -9).
