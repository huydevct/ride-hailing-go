# Test và benchmark

Theo tinh thần của ROADMAP: **mọi tuyên bố trong README đều có test hoặc benchmark chứng minh**. Tài liệu này ghi lại mỗi tuyên bố được chứng minh bằng gì, cách chạy lại, và con số đã đo.

**Môi trường đo:** 1 máy Linux 12 core, Postgres 17 + PostGIS và Valkey 8.1 chạy trong Docker trên cùng máy. Load generator, server và worker **dùng chung máy đó**, nên đây là cận dưới; tách ra các máy riêng thì số đo sẽ tốt hơn.

## 1. Tổng kết theo mục tiêu ROADMAP

| Mục tiêu (ROADMAP §1) | Kết quả | Bằng chứng |
|---|---|---|
| Ghi vị trí ≥ 10.000 update/s, p99 < 20 ms | **9.806 update/s, p99 6,57 ms**, 0 lỗi (20k socket, mỗi socket 2 s/lần) | `make loadtest-location` |
| Tìm tài xế gần: p99 < 10 ms (3 km, 50k tài xế) | Valkey GEO: **p99 11,4 ms** ở 3 km (vượt mục tiêu 1,4 ms), **1,7 ms** ở 1 km. Dispatch thật tìm vòng 1 km trước | `make bench-geo` |
| Ghép cặp p95 < 2 s | Một chuyến: **281 ms**. 500 khách đặt **cùng một lúc**: p95 request → offer **1,05 s**, request → assigned **2,12 s** (đã gồm 200–400 ms bot tài xế poll offer) | `make demo`, `make loadtest-contention` |
| 0 tài xế bị gán 2 chuyến (5.000 khách đồng thời) | **0** (kiểm bằng SQL, cả chuyến active lẫn offer chồng lấn thời gian) | `make loadtest-contention` |
| Kill matching giữa lúc gửi offer, mọi chuyến kết thúc hợp lệ | **9/9 bất biến đạt** sau `kill -9` toàn bộ worker | `make chaos-matching` |
| "Tan concert": 3.000 khách trong 1 điểm nóng | 3.000 request trong 2,96 s, 0 lỗi, surge **1,6 → 2,0 → 2,3 → 2,5** mượt, có trần 3,0 | `make loadtest-hotspot` |
| Batch matching tốt hơn greedy | ETA đón trung bình thấp hơn **15,2%** (cung dư) / **11,0%** (cung = cầu); Hungarian 67–102 µs mỗi cửa sổ | `make matching-compare` |

## 2. Unit test và feature test

```bash
make up && make test          # go test -p 1 -count=1 ./...
```

42 test, tất cả đều đạt. Feature test chạy trên **Postgres và Valkey thật** (database `ride_hailing_test`, Valkey DB 15). `tests.New(t)` reset database (`RefreshDatabase`) và `FLUSHDB` Valkey trước mỗi test. `queuetest.New(client, queuetest.Only(...))` chặn các job được chỉ định để test điều khiển thời điểm chạy chúng (`client.Attempt(job)`); `client.Travel(d)` tua đồng hồ của app.

### Unit test (logic thuần)

| Package | Test | Chứng minh |
|---|---|---|
| `models` | `TestTripStateMachine` | Bảng chuyển trạng thái đúng ADR-007 |
| `dispatch` | `TestNearerDriversRankFirst`, `TestExcludedDriversAreSkipped`, `TestPenaltiesForRatingAcceptanceAndHeading` | Công thức chấm điểm |
| `dispatch` | `TestOptimalMatchesBruteForceOnRandomMatrices` | Hungarian cho kết quả tối ưu (so với vét cạn trên ma trận ngẫu nhiên) |
| `dispatch` | `TestOptimalNeverAssignsADriverTwice`, `TestUnreachablePairsAreNeverMatched`, `TestOptimalBeatsGreedyWhenGreedyIsShortSighted` | Tính hợp lệ, và một ví dụ greedy thua |
| `pricing` | `TestFare`, `TestSurgeStaysAtOneWhenSupplyCoversDemand`, `TestSurgeRisesGraduallyAndIsCapped`, `TestSurgeDecaysWhenDemandFalls` | Cước, surge có EWMA và trần |
| `rides` | `TestCancellationFee` | Ân hạn 2 phút, phí sau khi tài xế tới |
| `support/geo` | `TestDistanceKm`, `TestETAUsesRoadFactorAndAverageSpeed`, `TestBearing`, `TestCellRoundTrip` | Hình học |

### Feature test (HTTP + DB + Valkey)

| Nhóm | Test |
|---|---|
| Đặt xe | `TestRequestingATripIsIdempotent` (201 rồi 200, một chuyến), `TestReusingAKeyForAnotherQuoteIsRejected` (422), `TestARiderCannotHoldTwoOpenTrips` (409), `TestTripsNeedAnIdempotencyKeyAndAFreshQuote`, `TestRidersOnlySeeTheirOwnTrips`, `TestRequestsWithoutATokenAreRejected` |
| Dispatch | `TestTheNearestDriverGetsTheOffer`, `TestADeclinedOfferMovesToTheNextDriver`, `TestAnUnansweredOfferExpiresAndMovesOn`, `TestAcceptingAssignsTheTripOnce`, `TestAnotherDriverCannotAnswerSomeoneElsesOffer`, `TestATripNobodyTakesIsCancelledAndTheHoldReleased` |
| Chống gán trùng | `TestOnlyOneOfManyConcurrentReservationsWins` (**200 goroutine** cùng reserve một tài xế, đúng 1 thắng), `TestAStaleFenceCannotAssignOrRelease` |
| Hồi phục | `TestRecoveryRequeuesTripsThatLostTheirJob`, `TestARepeatedEventIsHandledOnce` (inbox) |
| Vòng đời | `TestADriverTakesATripFromPickupToCompletion`, `TestOnlyTheAssignedDriverMovesTheTrip`, `TestCancellingEarlyIsFreeAndLateCostsAFee`, `TestCancellingWhileMatchingFreesTheReservedDriver`, `TestADriverHandingBackATripSendsItBackToDispatch` |
| Fleet | `TestLocationUpdatesDropStaleAndTooFrequentOnes`, `TestSilentDriversGoOffline`, `TestABusyDriverCannotGoOffline` |
| Bảo mật | `TestInternalRoutesNeedTheInternalToken` |

## 3. Benchmark và load test (chạy trên hệ thống thật)

Các lệnh dưới đây cần `serve` và `worker` đang chạy (`make serve`, `make worker`), trừ `bench:geo` và `matching:compare`.

### 3.1. `make demo`: một chuyến trọn vẹn

1 rider, 3 driver quanh Hồ Gươm. Driver 1 (gần nhất) nhận offer và **từ chối**, driver 2 nhận và chở khách tới nơi.

Kết quả đo (tóm tắt từ output của lệnh):

- Driver 1 nhận offer sau **161 ms** kể từ lúc đặt, rồi từ chối.
- Driver 2 nhận offer kế tiếp và đồng ý; chuyến chuyển `driver_assigned` sau **281 ms** kể từ lúc đặt.
- arrival → start → completion; 6 dòng `trip_events`; cước 42.000 VND được capture.

### 3.2. `make loadtest-location`: ingest GPS

`loadtest:location --drivers=20000 --interval=2s --duration=30s`: 20k WebSocket, mỗi socket gửi một vị trí mỗi 2 s và chờ ack.

| Tài xế | Throughput | ok | ack p50 | p95 | p99 | max | Lỗi |
|---|---|---|---|---|---|---|---|
| 20.000 | **9.806 /s** | 100% | 0,51 ms | 3,38 ms | **6,57 ms** | 33 ms | 0 |
| 25.000 | 12.281 /s | 100% | — | 17 ms | 137 ms | — | 0 (bão hoà: load generator chạy cùng máy) |

Server: khoảng 1,2 GB RSS, 144% CPU với 20k socket. Valkey: 18 MB.

Hai điều học được khi đo:

- `SERVER_MAX_CONNECTIONS` mặc định của framework là **8192**. Lần đo đầu với 10k socket gặp 500 lỗi dial và khoảng 7k socket bị đóng. Đặt 65000 thì không còn lỗi.
- Gửi đúng 1 s/lần với ngưỡng throttle 1.000 ms làm một phần update bị `throttled` do jitter của mạng, nên load test dùng chu kỳ 2 s. App thật nên gửi mỗi ≥ 1,2 s.
- Một IP client chỉ mở được khoảng 28k kết nối tới một cổng (dải cổng ephemeral 32768–60999). Muốn đo > 28k socket thì cần nhiều IP hoặc nhiều máy tạo tải.

### 3.3. `make bench-geo`: chọn chỉ mục không gian (ADR-001)

50.000 tài xế ngẫu nhiên trong hộp toạ độ Hà Nội, 5.000 truy vấn "20 tài xế gần nhất trong bán kính r", một client tuần tự.

**r = 3 km:**

| Chỉ mục | Bộ nhớ | p50 | p95 | p99 | qps (1 client) |
|---|---|---|---|---|---|
| Valkey `GEOSEARCH` | 3,2 MiB | 1,87 ms | 6,25 ms | 11,44 ms | 424 |
| Valkey ô H3 (res 8, gridDisk k=4) + lọc khoảng cách trong Go | 2,4 MiB | 11,03 ms | 18,71 ms | 26,61 ms | 88 |
| PostGIS GiST `ST_DWithin` + `ORDER BY <->` | 7,9 MiB | **0,17 ms** | 0,29 ms | 0,46 ms | 5.255 |

**r = 1 km:** GEOSEARCH p50 0,38 / p99 1,71 ms; H3 p50 4,53 / p99 14,38 ms; PostGIS p50 0,16 / p99 0,61 ms.

**5.000 tài xế, r = 3 km:** GEOSEARCH p99 0,57 ms; H3 p99 5,90 ms; PostGIS p99 0,38 ms.

Đọc kết quả thế nào: xem [ADR-001](adr/0001-spatial-index.md). Tóm tắt: PostGIS **đọc** nhanh nhất khi bảng tĩnh, nhưng đường nóng là **ghi** 10k vị trí/s cộng đọc. Valkey hấp thụ lượng ghi đó trong một round-trip Lua, còn Postgres phải trả giá MVCC, WAL và cập nhật GiST cho mỗi update. H3 trong Valkey thua cả hai vì phải SUNION 61 ô rồi lấy toạ độ của mọi tài xế về để lọc.

### 3.4. `make loadtest-contention`: không gán trùng

`loadtest:contention --riders=5000 --drivers=1000`: 1.000 tài xế rảnh trong bán kính 2 km quanh Hồ Gươm. 5.000 khách **cùng bấm đặt xe một lúc** (mọi goroutine chờ cùng một barrier). Mỗi tài xế là một bot poll `GET /driver/offers` mỗi 200–400 ms và nhận mọi offer. Sau 40 s, chương trình kiểm tra bằng SQL:

```sql
-- (1) tài xế có ≥ 2 chuyến active: luôn 0 nhờ partial unique index
SELECT driver_id FROM trips WHERE status IN ('driver_assigned','driver_arrived','in_progress')
GROUP BY driver_id HAVING count(*) > 1;

-- (2) kiểm tra thật sự cho lớp Valkey: hai offer của cùng tài xế, khác chuyến, có khoảng thời gian chồng lấn
SELECT a.driver_id FROM trip_offers a JOIN trip_offers b
  ON a.driver_id = b.driver_id AND a.id < b.id AND a.trip_id <> b.trip_id
WHERE tstzrange(a.created_at, coalesce(a.responded_at, a.expires_at))
   && tstzrange(b.created_at, coalesce(b.responded_at, b.expires_at));
```

| Cấu hình | Request | Kết quả | request → assigned | Gán trùng | Offer chồng lấn |
|---|---|---|---|---|---|
| 1 worker ×64, `DB_MAX_CONNECTIONS=10` | 5.000 trong 8,9 s | 1.000 assigned, 4.000 matching | p50 6,65 s, p95 12,8 s | **0** | **0** |
| 1 worker ×64, `DB_MAX_CONNECTIONS=50` | 5.000 trong 5,4 s | 1.000 assigned, 4.000 matching | p50 3,99 s, p95 7,30 s | **0** | **0** |
| 4 worker ×32, 500 khách / 1.000 tài xế | 500 | 500 assigned | p50 1,49 s, **p95 2,12 s**, p99 2,38 s | **0** | **0** |

4.000 chuyến `matching` là đúng như mong đợi: chỉ có 1.000 tài xế. Các chuyến này tiếp tục thử lại mỗi 3 s và bị huỷ `no_drivers_available` sau 90 s.

**Phân rã độ trễ** (1 worker, 500 khách, trước khi tối ưu), lấy từ `trip_events`, `outbox_events` và `inbox_events`:

| Giai đoạn | p50 | p95 |
|---|---|---|
| outbox: created → published | 0,36 s | 0,53 s |
| published → consumer xử lý (thời gian chờ trong queue) | 0,9–1,5 s | 2,2 s |
| matching → offer (vòng ghép) | 21 ms | 94 ms |
| offer → accepted (bot poll) | 217 ms | 475 ms |

Phần lớn thời gian nằm ở **hàng đợi**, không phải ở thuật toán. Hai tối ưu đã áp dụng, cùng kết quả:

1. Broadcast gửi thẳng (`broadcast.SendNow`) thay vì xếp thêm một job: p50 2,70 → 1,80 s.
2. Scale worker 1 → 4: p50 1,80 → 1,49 s, p95 3,90 → **2,12 s**. Thời gian chờ queue p95 giảm xuống 0,05–0,2 s.

### 3.5. `make chaos-matching`: kill -9 giữa lúc đang offer

`scripts/chaos-matching.sh`:

1. Chạy `serve` và 2 worker. `DISPATCH_MATCH_DEADLINE=30` để kịch bản kết thúc nhanh.
2. 400 khách, 150 tài xế; tài xế **chờ 4 s** rồi mới nhận, nên lúc bị kill có hàng trăm offer đang pending.
3. Giây thứ 2: `kill -9` **cả hai worker**. Chờ 5 s rồi khởi động lại.
4. Đợi quá deadline rồi chạy `chaos:verify`:

```
Postgres:
  ok    no trip stuck in requested/matching past the deadline
  ok    no pending offer long past its expiry
  ok    at most one pending offer per trip
  ok    cancelled trips have their hold settled
  ok    completed trips captured their hold
  ok    trips with a driver are in a driver state
  ok    no driver holds two active trips
  ok    every outbox event was published
Valkey vs Postgres:
  ok    every busy driver in Valkey matches Postgres
All invariants hold.
```

Kết quả của lần chạy đó: 150 assigned, 235 cancelled `no_drivers_available` (hold đã release), 0 gán trùng; mọi offer đều ở trạng thái cuối (`accepted`/`expired`/`cancelled`).

`chaos:verify` dùng được độc lập trên production để kiểm tra sức khoẻ (chỉ đọc).

### 3.6. `make loadtest-hotspot`: "tan concert"

3.000 khách trong bán kính 0,4 km (khoảng 3 ô H3 res 8), 300 tài xế, 4 worker:

```
3000 requests accepted in 2.955s, 0 refused        ← không sập, không lỗi
request → assigned: n=300 p50=1.918s p95=2.293s
No driver was double-assigned.

surge theo thời gian (cả 3 ô):
t+8s   —      (tick surge chưa chạy)
t+16s  1.6
t+32s  2.0
t+48s  2.3
t+64s  2.5    → tiến dần tới trần 3.0 nhờ EWMA α=0.3
```

### 3.7. `make matching-compare`: greedy vs batch Hungarian (ADR-006)

200 cửa sổ 2 giây; mỗi cửa sổ có N yêu cầu và M tài xế rảnh trong bán kính 2,5 km quanh một điểm nóng. Chi phí là ETA đón khách; cặp cách nhau > 3 km thì không ghép được.

| Kịch bản | Chiến lược | Ghép được | ETA đón trung bình |
|---|---|---|---|
| 30 yêu cầu / 40 tài xế | greedy | 99,8% | 129 s |
| | **Hungarian** | **100%** | **110 s (−15,2%)** |
| 40 / 40 | greedy | 95,8% | 165 s |
| | **Hungarian** | **100%** | **147 s (−11,0%)** |

Hungarian giải mỗi cửa sổ trong **67–102 µs**, hoàn toàn đủ nhanh để chạy live.

### 3.8. `make report`: SLI từ dữ liệu thật

`report:dispatch --since=1h` tính từ bảng `trips` và `trip_offers`: phân vị request → offer đầu tiên, request → assigned, phân bố trạng thái cuối, số offer trung bình mỗi chuyến. Nên chạy định kỳ hoặc đưa vào dashboard.

## 4. Tái lập

```bash
make up migrate
make serve &                # terminal riêng
make worker &               # chạy 4 lần để có 4 worker
make demo
make loadtest-location
make loadtest-contention
make loadtest-hotspot
make chaos-matching         # tự khởi động serve + worker riêng; hãy tắt các tiến trình ở trên trước
make bench-geo
make matching-compare
make report
```

Trước mỗi load test nên reset dữ liệu: `go run . migrate:fresh --force` và `docker compose exec valkey valkey-cli flushall`.
