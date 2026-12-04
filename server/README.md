# ML307C 定位平台 · 后端 (locsrv)

Go 单二进制（`--mode` 分发）+ PostgreSQL/PostGIS/TimescaleDB + EMQX + Redis + Caddy。
完整设计见 [DESIGN.md](./DESIGN.md)。前端在 [`../web`](../web)。

## 一键启动

```bash
cd server
cp .env.example .env          # 改 JWT_SECRET / SUPERADMIN_PASSWORD
docker compose up --build     # 或加 -d 后台运行
# 带模拟设备(看到地图上有点在动):
docker compose --profile demo up --build
```

启动后：
- 前端 / API：<http://localhost>（Caddy :80，SPA + 反代 `/api`、`/ws`）
- EMQX dashboard：<http://localhost:18083>（默认 admin/public，生产请改）
- 超级管理员：`.env` 的 `SUPERADMIN_EMAIL` / `SUPERADMIN_PASSWORD`（首次启动自动创建）

> 用 `--profile demo` 时，`sim` 服务会自动建一个 `Demo` 租户和 8 个 `SIM-xxxx` 设备并持续上报随机轨迹，可立即在实时地图/回放里看到效果。

## 运行模式（同一个二进制）

| mode | 职责 |
|---|---|
| `api` | REST API（默认）。启动时跑 migration + 创建超管 |
| `ingest` | 订阅 EMQX（共享订阅），解析定位/状态/遥测/配置回报，落库 + Redis 广播 |
| `realtime` | WebSocket 网关，订阅 Redis 把实时点扇出给浏览器 |
| `worker` | 后台任务（P0 占位） |
| `sim` | 设备模拟器（演示用） |
| `migrate` | 只跑数据库迁移后退出 |

`docker compose` 把 `api` / `ingest` / `realtime` 跑成独立服务，可分别水平扩展。

## 本地开发（不走 Docker）

```bash
make build      # go build ./...
make vet
make migrate    # 需要 DATABASE_URL 指向本地 PG(含 postgis/timescaledb)
make run        # mode=api
```

前端：`cd ../web && pnpm install && pnpm dev`（Vite :5173，已配置代理到 :8080）。

## 设备接入

设备 MQTTS 连到 EMQX（`8883`），topic / 报文格式见 DESIGN.md §1（不可改）。
后端只要在「设备管理」里用设备真实 SN 建好设备，对应上报就会自动入库、上图。

## 代码质量门禁

- 后端：`go build ./...`、`go vet ./...`、`gofmt` 全过。
- 前端：`pnpm build` = `tsc -b && eslint . --max-warnings 0 && vite build`，
  ESLint 用 `typescript-eslint` 的 **strict-type-checked + stylistic-type-checked**，
  **零 warning 才能构建通过**（硬性要求）。

## 待办（接 DESIGN.md 路线）

- EMQX 按设备鉴权/ACL（需固件用户名=SN + 运行期密码）
- 地理围栏评估 + 告警管道（P1）
- 高德路线代理、家人共享链接（P2）
- Redis 最后位置热缓存、视口聚合、RLS 纵深防御
