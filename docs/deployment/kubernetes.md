# Deploy lên Kubernetes / k3s

Manifest nằm ở `deploy/k8s/` và dùng **kustomize** (có sẵn trong `kubectl apply -k`):

```
deploy/k8s/
├── base/                        # chạy trên mọi cluster, không kèm DB
│   ├── namespace.yaml           # ns ride-hailing, Pod Security "restricted"
│   ├── config.yaml              # ConfigMap: biến không bí mật
│   ├── migrate-job.yaml         # Job migrate --force (Argo CD PreSync hook)
│   ├── api.yaml                 # Deployment + Service + HPA + PDB
│   ├── location.yaml            # Deployment + Service + HPA + PDB (socket GPS)
│   ├── worker.yaml              # Deployment + HPA
│   ├── reverb.yaml              # Deployment (1 replica, Recreate) + Service
│   └── network-policies.yaml    # default deny + mở từng luồng
└── overlays/
    ├── k3s/                     # + Postgres/PostGIS, Valkey (StatefulSet), Traefik IngressRoute, Secret
    └── cloudflare-tunnel/       # k3s + cloudflared, không cần Ingress hay cổng public
```

## 1. Kiến trúc trên cluster

```mermaid
flowchart TB
  subgraph Internet
    U[Rider / Driver apps]
  end
  U -->|HTTPS / WSS| CF[Cloudflare edge]

  subgraph cluster["k3s cluster · namespace ride-hailing"]
    direction TB
    T["Traefik (k3s)<br/>hoặc cloudflared ×2"]
    subgraph http["HTTP"]
      API["api ×2–10<br/>serve"]
      LOC["location ×2–12<br/>serve (/ws/driver)"]
    end
    RV["reverb ×1"]
    W["worker ×2–12<br/>queue:work + ticks"]
    MJ["Job migrate"]
    PG[("postgres<br/>StatefulSet + PVC")]
    VK[("valkey<br/>StatefulSet + PVC, AOF")]
  end

  CF --> T
  T -->|"/api/*, /broadcasting/auth"| API
  T -->|/ws/driver| LOC
  T -->|ws.example.com| RV
  API & LOC & W & MJ --> PG
  API & LOC & W --> VK
  W & API & LOC -->|publish| RV
```

| Workload | Replicas | Request / limit | Probe | Ghi chú |
|---|---|---|---|---|
| `api` | HPA 2–10 (CPU 70%) | 200m / 512Mi | `GET /up` | `maxUnavailable: 0`, PDB `minAvailable: 1` |
| `location` | HPA 2–12 (CPU 60%) | 500m / 1Gi | `GET /up` | Scale down chậm (1 pod / 5 phút, ổn định 10 phút) để không cắt socket hàng loạt; `DB_MAX_CONNECTIONS=5` |
| `worker` | HPA 2–12 (CPU 70%) | 250m / 512Mi | — | `terminationGracePeriodSeconds: 60` để job đang chạy kịp xong |
| `reverb` | 1 | 100m / 512Mi | TCP 8080 | `Recreate`: không bao giờ có 2 bản cùng lúc |
| `migrate` | Job | 50m / 256Mi | — | Chạy trước mỗi lần rollout |

Mọi pod: `runAsNonRoot` (UID 65532), `readOnlyRootFilesystem`, drop mọi capability, seccomp `RuntimeDefault`. `/app/storage` là `emptyDir` vì framework cần ghi file tạm.

## 2. Cài k3s

Một node (đủ cho staging hoặc thành phố nhỏ):

```bash
curl -sfL https://get.k3s.io | sh -
sudo k3s kubectl get nodes
mkdir -p ~/.kube && sudo cat /etc/rancher/k3s/k3s.yaml > ~/.kube/config && chmod 600 ~/.kube/config
```

k3s cài sẵn mọi thứ manifest cần:

| Thành phần | Dùng cho |
|---|---|
| **Traefik** | Ingress (`IngressRoute` CRD), hỗ trợ WebSocket sẵn |
| **local-path-provisioner** | PVC cho Postgres và Valkey (lưu trên đĩa node) |
| **metrics-server** | HPA theo CPU |
| **kube-router network policy** | `NetworkPolicy` được thực thi thật |
| **CoreDNS** | Label `k8s-app: kube-dns`, policy `allow-dns` dựa vào label này |

Nhiều node (HA): 3 server node với `--cluster-init` (etcd nhúng), cộng các agent:

```bash
# server 1
curl -sfL https://get.k3s.io | K3S_TOKEN=<secret> sh -s - server --cluster-init
# server 2, 3
curl -sfL https://get.k3s.io | K3S_TOKEN=<secret> sh -s - server --server https://<server1>:6443
# agent
curl -sfL https://get.k3s.io | K3S_TOKEN=<secret> K3S_URL=https://<server1>:6443 sh -
```

Với nhiều node, `local-path` gắn PVC vào **một** node cố định. Postgres nên dùng managed DB hoặc CloudNativePG, Valkey nên dùng managed hoặc Valkey operator (xem [mục 8](#8-dùng-database-managed-thay-vì-statefulset)).

**Tuning node cho socket GPS** (mỗi node chạy pod `location`):

```bash
cat <<'EOF' | sudo tee /etc/sysctl.d/90-ride-hailing.conf
net.core.somaxconn = 65535
net.ipv4.ip_local_port_range = 1024 65535
fs.file-max = 2097152
EOF
sudo sysctl --system
```

Giới hạn file mở của container trong k3s (containerd) mặc định là 1048576, đủ dùng.

## 3. Build và push image

```bash
docker build -t ghcr.io/<org>/ride-hailing-go:v1.0.0 .
docker push ghcr.io/<org>/ride-hailing-go:v1.0.0
```

Hoặc để CI push `ghcr.io/<org>/<repo>:<git-sha>` (cosign ký) trên mỗi commit vào `main`.

Nếu registry private:

```bash
kubectl create namespace ride-hailing
kubectl -n ride-hailing create secret docker-registry ghcr \
  --docker-server=ghcr.io --docker-username=<user> --docker-password=<PAT read:packages>
# rồi thêm imagePullSecrets: [{name: ghcr}] bằng một patch trong overlay
```

## 4. Cấu hình

**a. Image:** sửa `deploy/k8s/base/kustomization.yaml`, hoặc đặt khi deploy:

```bash
cd deploy/k8s/overlays/k3s
kustomize edit set image ride-hailing=ghcr.io/<org>/ride-hailing-go:v1.0.0
```

**b. Tên miền:** thay `api.example.com`, `ws.example.com` trong `overlays/k3s/ingressroute.yaml`, và `APP_URL` trong patch ConfigMap của `overlays/k3s/kustomization.yaml`.

**c. Bí mật:**

```bash
cd deploy/k8s/overlays/k3s
cp secrets.env.example secrets.env       # file này đã nằm trong .gitignore
PW=$(openssl rand -hex 24)
cat > secrets.env <<EOF
APP_KEY=base64:$(openssl rand -base64 32)
JWT_SECRET=$(openssl rand -base64 48)
INTERNAL_TOKEN=$(openssl rand -hex 32)
REVERB_APP_SECRET=$(openssl rand -hex 32)
POSTGRES_PASSWORD=$PW
DATABASE_URL=postgres://postgres:$PW@postgres:5432/ride_hailing?sslmode=disable&search_path=public,extensions
REDIS_URL=redis://valkey:6379
EOF
```

`secretGenerator` biến file này thành Secret `ride-hailing-secrets`. Muốn quản lý bằng GitOps thì mã hoá file bằng SOPS + age (Flux và Argo CD đều hỗ trợ) hoặc dùng External Secrets Operator. **Không commit file chưa mã hoá.**

**d. Thông số khác** (offer timeout, cước…): sửa `base/config.yaml` hoặc thêm patch trong overlay.

## 5. Deploy lần đầu

```bash
# 1) xem trước những gì sẽ được tạo
kubectl kustomize deploy/k8s/overlays/k3s | less

# 2) áp dụng toàn bộ; chờ Postgres và Valkey sẵn sàng
kubectl apply -k deploy/k8s/overlays/k3s
kubectl -n ride-hailing rollout status statefulset/postgres --timeout=3m
kubectl -n ride-hailing rollout status statefulset/valkey --timeout=2m

# 3) migration (Job chạy lại được: Laravel giữ lock khi migrate)
kubectl -n ride-hailing wait --for=condition=complete job/migrate --timeout=5m
kubectl -n ride-hailing logs job/migrate

# 4) các workload
kubectl -n ride-hailing rollout status deploy/api deploy/location deploy/worker deploy/reverb
kubectl -n ride-hailing get pods,svc,hpa
```

Lần apply đầu tiên tạo mọi thứ cùng lúc. Pod `api`/`worker` có thể restart vài lần cho tới khi Postgres sẵn sàng và migration chạy xong; đây là hành vi bình thường. Nếu migration Job thất bại vì Postgres chưa lên, Job tự retry (`backoffLimit: 3`).

**Kiểm tra nhanh:**

```bash
kubectl -n ride-hailing port-forward svc/api 8000:80 &
curl -s localhost:8000/up
kubectl -n ride-hailing exec deploy/api -- /app/app token:issue rider 1
kubectl -n ride-hailing exec deploy/api -- /app/app db:seed --force     # chỉ ở staging
make demo URL=http://127.0.0.1:8000                                      # cần port-forward cả location
```

## 6. Nâng cấp (release mới)

```bash
cd deploy/k8s/overlays/k3s
kustomize edit set image ride-hailing=ghcr.io/<org>/ride-hailing-go:v1.1.0

# Job là immutable: xoá Job cũ rồi apply để migration chạy với image mới
kubectl -n ride-hailing delete job migrate --ignore-not-found
kubectl apply -k .
kubectl -n ride-hailing wait --for=condition=complete job/migrate --timeout=5m
kubectl -n ride-hailing rollout status deploy/api deploy/location deploy/worker
```

Với **Argo CD**, annotation `argocd.argoproj.io/hook: PreSync` trên Job làm việc này tự động: migrate chạy xong mới tới các Deployment.

**Quy tắc migration:** chỉ tiến (forward-only) và **tương thích ngược với bản đang chạy**. Thêm cột nullable hoặc có default, thêm bảng, thêm index (`CREATE INDEX CONCURRENTLY` trong migration `NoTransaction`) là an toàn. Đổi tên hoặc xoá cột phải tách thành 2 release (expand → contract).

**Trong lúc rolling update:**

- `api`: `maxUnavailable: 0`, readiness probe, `SERVER_SHUTDOWN_TIMEOUT=25` < grace 30 s, nên không mất request.
- `location`: socket của pod cũ bị đóng và app tài xế kết nối lại sang pod mới (backoff có jitter). Mất tối đa một nhịp vị trí.
- `worker`: SIGTERM thì worker ngừng nhận job và chờ job đang chạy (grace 60 s). Job bị cắt ngang được queue giao lại; recovery sweep xử lý phần còn lại.
- `reverb`: `Recreate`, client mất realtime vài giây rồi kết nối lại; trong lúc đó dùng fallback poll.

## 7. Rollback

```bash
kubectl -n ride-hailing rollout undo deploy/api deploy/location deploy/worker deploy/reverb
```

Migration **không** rollback (forward-only). Vì migration luôn tương thích ngược nên image cũ vẫn chạy được trên schema mới.

## 8. Dùng database managed thay vì StatefulSet

Dùng `base/` trực tiếp, hoặc tạo overlay mới không có `postgres.yaml` / `valkey.yaml`:

```yaml
# deploy/k8s/overlays/production/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: ride-hailing
resources: [../../base]
secretGenerator:
  - name: ride-hailing-secrets
    envs: [secrets.env]
    options: { disableNameSuffixHash: true }
```

```env
DATABASE_URL=postgres://app:...@db.internal:5432/ride_hailing?sslmode=require&search_path=public,extensions
REDIS_URL=rediss://:password@valkey.internal:6379
```

- Postgres: cần quyền `CREATE SCHEMA` và `CREATE EXTENSION postgis` (RDS, Cloud SQL, Azure, Neon, Supabase đều có PostGIS). Nếu nhà cung cấp chỉ cho cài extension vào `public` thì migration vẫn chạy (`IF NOT EXISTS`) và `search_path` vẫn tìm thấy.
- Valkey/Redis: ElastiCache, Memorystore, Upstash (cần hỗ trợ Lua và `GEOSEARCH`, tức Redis ≥ 6.2). Nếu là **cluster mode**: đặt `REDIS_DB=0`, `REDIS_CACHE_DB=0`. Key đã có hash tag `{city}` nên Lua hợp lệ.
- NetworkPolicy `allow-app-egress` mở cổng 5432/6379 tới mọi đích, nên DB ngoài cluster vẫn kết nối được.

## 9. Scale

| Muốn | Làm |
|---|---|
| Nhiều tài xế hơn | Tăng `maxReplicas` của `location`. Mỗi pod khoảng 10k msg/s; theo dõi CPU của Valkey (một shard Valkey chịu khoảng 100k Lua/s) |
| Ghép cặp nhanh hơn khi cao điểm | Tăng `worker` (đã đo: 1 → 4 worker thì p95 từ 3,9 s xuống 2,1 s) và `DB_MAX_CONNECTIONS` tương ứng |
| Thêm thành phố | Thêm một overlay với `RIDE_CITY=hcm`, namespace riêng; dùng chung Postgres và Valkey (key và trip đã tách theo city) |
| Scale `location` theo số socket | Prometheus + prometheus-adapter, HPA metric `Pods` |

## 10. Quan sát

```bash
kubectl -n ride-hailing logs -l app.kubernetes.io/name=worker --tail=100 -f       # log JSON
kubectl -n ride-hailing exec deploy/worker -- /app/app report:dispatch --since=1h   # SLI ghép cặp
kubectl -n ride-hailing exec deploy/worker -- /app/app queue:failed                 # job thất bại
kubectl -n ride-hailing exec deploy/worker -- /app/app chaos:verify                 # kiểm tra bất biến
kubectl -n ride-hailing exec statefulset/valkey -- valkey-cli llen 'queues:{default}'
```

Bật tracing: đặt `OTEL_SDK_DISABLED=false`, `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector.observability:4317` trong ConfigMap, và mở egress tới collector trong NetworkPolicy.

## 11. Gỡ cài đặt

```bash
kubectl delete -k deploy/k8s/overlays/k3s
kubectl -n ride-hailing delete pvc --all      # XOÁ DỮ LIỆU Postgres/Valkey: chỉ làm khi chắc chắn
```
