# Đặt hệ thống sau Cloudflare

Cloudflare đứng trước cluster để lo TLS, chống DDoS, WAF và rate limit, đồng thời ẩn IP thật của origin. Có hai cách kết nối Cloudflare với cluster:

| | **A. DNS proxy (đám mây cam)** | **B. Cloudflare Tunnel** (khuyến nghị cho k3s) |
|---|---|---|
| Origin cần IP public, mở cổng 443 | Có | **Không**: cloudflared tự mở kết nối ra ngoài |
| Ingress trong cluster | Traefik (`overlays/k3s`) | Không cần (`overlays/cloudflare-tunnel`) |
| TLS tới origin | Origin Certificate trên Traefik | Kênh mã hoá của tunnel |
| Hợp với | VPS hoặc cloud có IP tĩnh | Máy chủ sau NAT, homelab, muốn đóng mọi cổng inbound |

Cả hai cách dùng hai hostname:

| Hostname | Tới | Ghi chú |
|---|---|---|
| `api.example.com` | `/ws/driver` → `location`; `/api/*`, `/broadcasting/auth`, `/up` → `api` | `/api/v1/internal/*` bị chặn |
| `ws.example.com` | `reverb:8080` | WebSocket theo giao thức Pusher cho rider/driver subscribe |

---

## Phần chung (cả A và B)

### 1. Thêm domain

Dashboard → **Add a site**, rồi đổi nameserver ở nhà đăng ký tên miền sang nameserver Cloudflare cấp.

### 2. WebSocket

**Network → WebSockets: On** (mặc định đã bật trên mọi gói). Cả `/ws/driver` lẫn Reverb đều cần.

Giới hạn cần biết:

- **Timeout idle 100 giây** trên kết nối qua proxy. App tài xế gửi vị trí mỗi 1–2 s và Reverb ping theo chu kỳ (`REVERB_APP_PING_INTERVAL`, mặc định 60 s), nên không chạm tới giới hạn này.
- Khi Cloudflare cập nhật hạ tầng, một số WebSocket có thể bị đóng. App **bắt buộc** phải tự kết nối lại (backoff 1–5 s, có jitter), và việc này cũng cần sẵn cho lúc deploy.

### 3. SSL/TLS

- **SSL/TLS → Overview → Full (strict).** Không dùng *Flexible*: đoạn Cloudflare → origin sẽ là HTTP thuần.
- **Edge Certificates:** bật *Always Use HTTPS*, *Minimum TLS Version 1.2*, *TLS 1.3*.
- HSTS: chỉ bật khi chắc chắn mọi subdomain đều có HTTPS.

### 4. Quy tắc bảo mật

**Security → WAF → Custom rules:**

| Tên | Biểu thức | Hành động |
|---|---|---|
| Chặn API nội bộ | `(http.host eq "api.example.com" and starts_with(http.request.uri.path, "/api/v1/internal"))` | Block |
| Chỉ cho phép method cần dùng | `(http.host eq "api.example.com" and not http.request.method in {"GET" "POST" "PUT" "OPTIONS" "HEAD"})` | Block |

**Security → WAF → Rate limiting rules** (giá trị tham khảo, chỉnh theo traffic thật):

| Đường dẫn | Ngưỡng | Đặc tính đếm | Hành động |
|---|---|---|---|
| `/api/v1/quotes` | 30 req / 10 s | IP | Block 60 s |
| `/api/v1/trips` (POST) | 10 req / 10 s | IP | Block 60 s |
| `/broadcasting/auth` | 60 req / 10 s | IP | Block 60 s |

Throttle vị trí GPS đã nằm trong app (Lua, 1 update/giây/tài xế). **Không** đặt rate limit theo IP cho `/ws/driver`: nhiều tài xế đi qua cùng một IP NAT của nhà mạng di động (CGNAT) sẽ bị chặn oan.

**Không bật Bot Fight Mode, "I'm Under Attack" hay Managed Challenge cho `api.example.com` và `ws.example.com`.** App mobile không giải được challenge JavaScript, nên mọi request sẽ thất bại. Nếu cần lọc bot, dùng WAF rule theo đường dẫn hoặc header, hoặc bật challenge riêng cho hostname web.

### 5. Cache

API trả JSON động. Cloudflare mặc định không cache JSON, nhưng nên tạo rule tường minh để không bao giờ cache nhầm: **Caching → Cache Rules**, `http.host in {"api.example.com" "ws.example.com"}` → **Bypass cache**.

### 6. IP thật của client

Cloudflare gửi IP người dùng trong header `CF-Connecting-IP` và `X-Forwarded-For`. App tin `X-Forwarded-For` từ proxy nằm trong dải IP private (`bootstrap/app.go`, `m.Proxies`), tức là Traefik hoặc cloudflared trong cluster. Phần còn lại phụ thuộc vào cách kết nối:

- **Tunnel (B):** cloudflared gắn `X-Forwarded-For` và kết nối tới pod từ IP pod (private), nên không cần làm gì thêm.
- **DNS proxy (A):** Traefik phải tin dải IP của Cloudflare (xem bước A.3).

---

## A. DNS proxy → Traefik trên k3s

### A.1. DNS

| Type | Name | Content | Proxy |
|---|---|---|---|
| A | `api` | IP public của node k3s (hoặc của load balancer) | **Proxied** (đám mây cam) |
| A | `ws` | cùng IP | **Proxied** |

Nhiều node: tạo nhiều bản ghi A (Cloudflare sẽ round-robin) hoặc dùng Cloudflare Load Balancing có health check `GET /up`.

### A.2. Origin Certificate cho Traefik

**SSL/TLS → Origin Server → Create Certificate**: chọn hostname `api.example.com, ws.example.com` (hoặc `*.example.com`), thời hạn 15 năm, định dạng PEM.

```bash
kubectl -n ride-hailing create secret tls origin-tls --cert=origin.pem --key=origin-key.pem
```

`IngressRoute` trong `overlays/k3s/ingressroute.yaml` đã dùng `tls.secretName: origin-tls`. Origin Certificate chỉ được Cloudflare tin, nên mọi truy cập thẳng vào IP origin sẽ gặp lỗi chứng chỉ. Đây là điều mong muốn.

Muốn chặt hơn nữa thì bật **Authenticated Origin Pulls** (mTLS từ Cloudflare tới origin): cấu hình `TLSOption` của Traefik với `clientAuth.secretNames` chứa CA của Cloudflare.

### A.3. Traefik tin IP của Cloudflare, và chặn mọi nguồn khác

k3s cấu hình Traefik qua `HelmChartConfig`:

```yaml
# /var/lib/rancher/k3s/server/manifests/traefik-config.yaml   (k3s tự áp dụng)
apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: traefik
  namespace: kube-system
spec:
  valuesContent: |-
    ports:
      websecure:
        forwardedHeaders:
          trustedIPs: &cf
            # https://www.cloudflare.com/ips-v4  và  /ips-v6  (kiểm tra lại danh sách trước khi dùng)
            - 173.245.48.0/20
            - 103.21.244.0/22
            - 103.22.200.0/22
            - 103.31.4.0/22
            - 141.101.64.0/18
            - 108.162.192.0/18
            - 190.93.240.0/20
            - 188.114.96.0/20
            - 197.234.240.0/22
            - 198.41.128.0/17
            - 162.158.0.0/15
            - 104.16.0.0/13
            - 104.24.0.0/14
            - 172.64.0.0/13
            - 131.0.72.0/22
        proxyProtocol:
          trustedIPs: *cf
    service:
      spec:
        externalTrafficPolicy: Local     # giữ IP nguồn thật (là IP của Cloudflare)
```

Trên firewall của node (ufw, nftables, hoặc security group của nhà cung cấp cloud), **chỉ mở 443 cho các dải IP trên**. Như vậy không ai đi vòng qua Cloudflare để gọi thẳng vào origin được.

### A.4. Deploy

Làm theo [kubernetes.md](kubernetes.md) với overlay `deploy/k8s/overlays/k3s`. Kiểm tra:

```bash
curl -sI https://api.example.com/up                  # 200, header "server: cloudflare", có "cf-ray"
curl -s  https://api.example.com/api/v1/internal/surges -o /dev/null -w '%{http_code}\n'   # 403 (WAF)
```

---

## B. Cloudflare Tunnel (không mở cổng)

```mermaid
flowchart LR
  U[Apps] -->|HTTPS/WSS| CF[Cloudflare edge]
  CF <-->|"tunnel (QUIC/HTTP2, outbound 7844)"| C1[cloudflared pod 1]
  CF <--> C2[cloudflared pod 2]
  C1 & C2 --> API[svc/api:80]
  C1 & C2 --> LOC[svc/location:80]
  C1 & C2 --> RV[svc/reverb:8080]
```

### B.1. Tạo tunnel

**Zero Trust dashboard → Networks → Tunnels → Create a tunnel → Cloudflared**, đặt tên `ride-hailing-k3s`. Ở bước cài đặt, **chỉ copy token** (chuỗi dài sau `--token`); không chạy lệnh cài trên máy.

```bash
kubectl create namespace ride-hailing
kubectl -n ride-hailing create secret generic cloudflared-token --from-literal=token='<TUNNEL_TOKEN>'
```

### B.2. Public hostnames (định tuyến)

Trong tunnel vừa tạo, tab **Public Hostname**, thêm theo đúng **thứ tự** sau (Cloudflare khớp từ trên xuống):

| # | Subdomain / domain | Path | Service |
|---|---|---|---|
| 1 | `api.example.com` | `^/api/v1/internal` | `http_status:404` |
| 2 | `api.example.com` | `^/ws/driver$` | `http://location.ride-hailing.svc.cluster.local:80` |
| 3 | `api.example.com` | *(trống)* | `http://api.ride-hailing.svc.cluster.local:80` |
| 4 | `ws.example.com` | *(trống)* | `http://reverb.ride-hailing.svc.cluster.local:8080` |

Cloudflare **tự tạo bản ghi DNS** `CNAME api → <tunnel-id>.cfargotunnel.com` (proxied) cho mỗi hostname. Nếu đã có bản ghi A trùng tên thì xoá bản ghi đó trước.

Hoặc tự quản lý định tuyến bằng file (locally-managed tunnel). Khi đó sửa `cloudflared.yaml` để mount ConfigMap này và chạy `cloudflared tunnel --config /etc/cloudflared/config.yaml run`:

```yaml
# config.yaml cho cloudflared (chế độ locally-managed, dùng credentials file thay vì token)
tunnel: <TUNNEL_ID>
credentials-file: /etc/cloudflared/creds/credentials.json
ingress:
  - hostname: api.example.com
    path: ^/api/v1/internal
    service: http_status:404
  - hostname: api.example.com
    path: ^/ws/driver$
    service: http://location.ride-hailing.svc.cluster.local:80
  - hostname: api.example.com
    service: http://api.ride-hailing.svc.cluster.local:80
  - hostname: ws.example.com
    service: http://reverb.ride-hailing.svc.cluster.local:8080
  - service: http_status:404
```

### B.3. Deploy

```bash
cp deploy/k8s/overlays/k3s/secrets.env.example deploy/k8s/overlays/k3s/secrets.env   # điền như ở kubernetes.md §4
kubectl apply -k deploy/k8s/overlays/cloudflare-tunnel
kubectl -n ride-hailing rollout status deploy/cloudflared
kubectl -n ride-hailing logs deploy/cloudflared | grep -i "registered tunnel connection"
```

Overlay này lấy toàn bộ overlay `k3s` nhưng **xoá IngressRoute và Middleware của Traefik**, rồi thêm `cloudflared` × 2 (hai connector; Cloudflare tự cân bằng tải và failover). NetworkPolicy:

- `allow-public-ingress` (trong base) cho pod `cloudflared` gọi vào `api`, `location`, `reverb`.
- `allow-cloudflared-egress` cho cloudflared kết nối ra Cloudflare qua cổng 7844 (TCP/UDP, QUIC) và 443.

Trên node có thể **đóng mọi cổng inbound** (trừ SSH, mà SSH cũng có thể đi qua Cloudflare Access). Muốn tắt hẳn Traefik của k3s thì cài k3s với `--disable traefik`.

### B.4. Kiểm tra

```bash
curl -s https://api.example.com/up -o /dev/null -w '%{http_code}\n'                       # 200
curl -s https://api.example.com/api/v1/internal/surges -o /dev/null -w '%{http_code}\n'   # 404 (theo rule #1)
# WebSocket GPS (cần websocat):
websocat "wss://api.example.com/ws/driver?token=$(kubectl -n ride-hailing exec deploy/api -- /app/app token:issue driver 1 | tail -1)"
{"seq":1,"lat":21.0285,"lng":105.8542,"heading":0,"speed_kmh":0,"ts":1733650000000}
# → {"seq":1,"result":"ok","status":"offline"}
```

---

## Ứng dụng client sau Cloudflare

| Cấu hình | Giá trị |
|---|---|
| REST base URL | `https://api.example.com/api/v1` |
| GPS socket | `wss://api.example.com/ws/driver?token=<jwt>` |
| Pusher / Echo | `wsHost: ws.example.com`, `wssPort: 443`, `forceTLS: true`, `authEndpoint: https://api.example.com/broadcasting/auth` |

`REVERB_HOST`/`REVERB_PORT` trong ConfigMap vẫn là địa chỉ **nội bộ** (`reverb:8080`) mà app dùng để publish. Client không dùng các giá trị này.

## Xử lý sự cố

| Triệu chứng | Nguyên nhân thường gặp | Cách xử lý |
|---|---|---|
| **521** Web server is down | Origin không nhận kết nối (Traefik chưa lên, firewall chặn IP Cloudflare) | `kubectl -n kube-system get pods -l app.kubernetes.io/name=traefik`; kiểm tra firewall |
| **522** Connection timed out | Firewall hoặc security group chặn 443 từ Cloudflare | Mở 443 cho dải IP Cloudflare |
| **525/526** SSL handshake / invalid cert | Chế độ Full (strict) nhưng origin dùng cert tự ký hoặc sai tên | Dùng Origin Certificate đúng hostname (bước A.2) |
| **524** A timeout occurred | Origin không trả lời trong 100 s | Có request chạy quá lâu: xem log `api` |
| **502/530** (Tunnel) | cloudflared không tới được Service | Sai tên Service hoặc namespace trong Public Hostname; NetworkPolicy chặn; `kubectl logs deploy/cloudflared` |
| WebSocket đóng với mã 1006 sau khoảng 100 s | Không có traffic trên socket | App phải gửi dữ liệu hoặc ping trong vòng 100 s |
| App mobile nhận 403 với trang HTML | Bot Fight Mode / challenge đang bật | Tắt cho hostname API (mục 4) |
| Mọi tài xế cùng nhà mạng bị 429 | Rate limit theo IP trên đường GPS | Bỏ rule đó; throttle đã có trong app |
