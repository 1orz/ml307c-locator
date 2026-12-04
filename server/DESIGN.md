# ML307C-GC 定位平台 · 实现方案

> 说明：这是项目初期的设计文档，保留作背景参考；文中 `custom/...` 路径相对于 SDK 根目录（即本仓库根目录 = `<SDK>/custom`），部分内容已被后续实现取代。

> 设备端固件（`custom/custom_main`）已完成且**不改协议**；本文档设计其配套的**云端后端 + 新前端**。
> 现有 `custom/web` 是浏览器直连 broker 的测试原型，将被**整体重写**。

## 0. 已拍板的关键决策

| 决策 | 结论 |
|---|---|
| MQTT broker | **mosquitto → EMQX 5.x**（按设备鉴权/ACL/共享订阅）；本地开发 compose 仍可留 mosquitto |
| 时序数据库 | **单实例 `timescale/timescaledb-ha` docker 镜像**（一个容器内置 PG16 + PostGIS + TimescaleDB），docker-compose 起，不用阿里云 RDS |
| 多租户 | **第一天就做**：所有表带 `tenant_id` + Postgres RLS |
| 后端形态 | **单 Go 二进制，`--mode` 分发**：`api` / `ingest` / `realtime` / `worker` |
| 前端 | **Vite 6 + React 19 + TS + MUI v6/v7（Material 3）+ @mui/x + MapLibre GL v4 + 天地图底图**；高德 SDK 仅导航页懒加载 |
| 坐标 | DB 只存 **WGS-84**；在 API 边界按 `?to=gcj02|bd09` 转换给国内底图 |

---

## 1. 设备协议（事实基础，后端必须对齐）

> 来自固件 `loc_mqtt.c` / `loc_id.c`，**不可更改**。SN = MQTT clientId，也在 topic 路径里。

Topic（base = `dev/ml307c_gc`，每设备 `<SN>`）：

| topic | 方向 | 说明 |
|---|---|---|
| `dev/ml307c_gc/<SN>/location` | 上行 | 周期 + 位移触发的定位点 |
| `dev/ml307c_gc/<SN>/status` | 上行 retain/LWT | `{"online":true\|false}` |
| `dev/ml307c_gc/<SN>/telemetry` | 上行 | 电量、CSQ/RSRP/RSSI/SNR、运营商、IP/APN、小区、SIM、IMEI/IMSI/ICCID |
| `dev/ml307c_gc/<SN>/locinfo` | 上行 | 基站兜底定位（含 `cells[]`） |
| `dev/ml307c_gc/<SN>/cmd` | 下行 | 命令 |
| `dev/ml307c_gc/<SN>/cmd/ack` | 上行 | 命令回执 |
| `dev/ml307c_gc/<SN>/config` | 下行 retain | 期望配置 |
| `dev/ml307c_gc/<SN>/config/reported` | 上行 retain | 已生效配置 |

报文（设备实际输出）：

```jsonc
// location —— SN 不在 payload 里(在 topic 里)；fix:"none" 是漂移点，必须丢弃
{"ts":1719300000,"fix":"3d","lat":39.908722,"lon":116.397499,
 "alt":52.3,"spd":0.0,"cog":0.0,"sat":11,"hdop":0.8,"ag":true}
// ts: uint32 UTC 秒(2106 前安全)  spd: km/h  cog: 航向角°
// config/reported (retain)
{"ts":1719300000,"loc":30,"status":300,"move":true,"agnss":1}
// cmd 下行(已支持): set_interval / set_status_interval / set_move_trigger
//                  get_config / reboot / {"cmd":"at","at":"...","tmo":..}
// config 用单调 ts 防回放：仅 ts 更大才生效
```

> ⚠️ 离线时设备**直接丢点**（无 flash 缓存），轨迹有空洞是正常的。
> ⚠️ 命令无 correlation id，ack 暂按 `SN+cmd名+时间临近` 匹配；建议下一版固件回显 `"id"` 字段做精确关联。
> ⚠️ 设备当前全体共用 一个共享账号（编译期常量）。换 EMQX 后建议：用户名=SN + 开通时下发的密码（运行期凭证）。这需要固件配合一处小改动。

---

## 2. 系统架构

```
设备(1万+)                              Go 单二进制(4 模式, 各 N 副本)
┌──────────┐  MQTTS:8883 QoS1 TLS   ┌──────────────────────────────────────────────┐
│ ML307C-GC│◄────────────────────► │ ingest: autopaho 共享订阅                       │
│ clientId │  上行: location/status │   $share/ingest/dev/ml307c_gc/+/<leaf>         │
│  = SN    │      telemetry/locinfo │   → 非阻塞回调 → 带缓冲 channel                  │
└────┬─────┘      cmd/ack/cfg/rep   │   → 解析 worker: SN→tenant/device              │
     │                              │     丢 fix:none, 去重 (device_id,ts)            │
     │  下行: cmd / config(retain)  │   → 批量写 (pgx.Batch, 1000条/250ms)           │
     │◄─────────────┐              │   → 内联围栏/防盗判定                            │
     ▼              │              │   → Redis GEOADD+HSET, PUBLISH live.<t>.<d>     │
┌─────────┐         │              └─────────┬──────────────────┬───────────────────┘
│  EMQX   │─────────┘ api 发 cmd/config 写            ▲ 查询      ▼ 广播
│ 按SN鉴权│◄──────────────────────────  ┌───────────────────┐  ┌──────────────────┐
│ /ACL    │                             │ PostgreSQL        │  │ Redis 7          │
│ (PG后端)│                             │ +PostGIS+Timescale│  │ 缓存+pub/sub     │
└─────────┘                             └───────┬───────────┘  └────┬─────────────┘
                                  reads/queries │          PSUBSCRIBE live.<t>.*
   浏览器 ──HTTPS──► ┌────────────────────────┐ │        ┌──────────▼───────────┐
   (React/   ◄─JSON─ │ api: REST(chi)         │◄┘        │ realtime: WS hub     │
    MapLibre/        │ devices/track/nearest/ │          │  按设备/分组/视口订阅 │◄═WSS═ 浏览器
    MUI-M3)          │ config/cmd/geofence    │          │  + 租户鉴权          │
                     └────────────────────────┘          └──────────────────────┘
   worker: River 任务(围栏批算 / 告警投递 / 数据保留 / 离线·排班·久静巡检)
```

**下行链路**：浏览器 → `api`（校验租户拥有该 SN）→ QoS1 发 `dev/.../cmd`（不 retain）或 `dev/.../config`（retain，服务器盖单调 `ts`）→ 设备 `ts>applied_ts` 才应用 → 回 `config/reported` / `cmd/ack` → `ingest` 消费、清 drift、关命令。

---

## 3. 数据模型（核心 DDL）

> 仅 `locations` / `telemetry` 用 Timescale hypertable（年级几十亿行）；其余控制面表用普通 PostGIS。

```sql
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS timescaledb;
CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS citext;

-- ── 控制面（低写入量，普通 PostGIS）──
CREATE TABLE tenants (
  id     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid   UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  name   TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active');

CREATE TABLE users (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid          UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  tenant_id     BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  email         CITEXT NOT NULL,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL CHECK (role IN ('admin','operator','viewer')),
  UNIQUE (tenant_id, email));

CREATE TABLE device_groups (
  id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name      TEXT NOT NULL,
  UNIQUE (tenant_id, name));

CREATE TABLE devices (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid          UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  tenant_id     BIGINT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  group_id      BIGINT REFERENCES device_groups(id) ON DELETE SET NULL,
  sn            TEXT NOT NULL UNIQUE,        -- MQTT clientId / topic key, 不可变
  password_hash TEXT,                        -- 按设备 EMQX 凭证
  imei          TEXT,
  name          TEXT,
  scenario      TEXT CHECK (scenario IN ('asset','elderly','child','other')),
  status        TEXT NOT NULL DEFAULT 'provisioned',
  online        BOOLEAN NOT NULL DEFAULT false,
  last_seen_at  TIMESTAMPTZ,
  armed         BOOLEAN NOT NULL DEFAULT false,   -- 防盗布防
  -- 反范式最后定位：实时地图/KNN 只读这里，不碰 hypertable
  last_fix_ts   TIMESTAMPTZ,
  last_fix_geom geometry(Point,4326),
  last_fix_type TEXT,
  last_battery  SMALLINT,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now());
CREATE INDEX ON devices(tenant_id);
CREATE INDEX ON devices USING GIST(last_fix_geom);
CREATE INDEX ON devices(tenant_id) WHERE online;

-- ── 定位点（Timescale hypertable, WGS-84）──
CREATE TYPE fix_kind AS ENUM ('2d','3d');     -- 'none' 永不入库
CREATE TABLE locations (
  device_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  ts        TIMESTAMPTZ NOT NULL,             -- to_timestamp(payload.ts)
  fix       fix_kind NOT NULL,
  geom      geography(Point,4326) NOT NULL,   -- geography → 距离/KNN 用米
  alt REAL, spd REAL, cog REAL, sat SMALLINT, hdop REAL, ag BOOLEAN,
  PRIMARY KEY (device_id, ts));               -- 去重: ON CONFLICT DO NOTHING
SELECT create_hypertable('locations','ts', chunk_time_interval => INTERVAL '1 day');
CREATE INDEX ON locations (tenant_id, ts DESC);
CREATE INDEX ON locations USING GIST (geom);
ALTER TABLE locations SET (timescaledb.compress,
  timescaledb.compress_segmentby='device_id',
  timescaledb.compress_orderby='ts DESC');
SELECT add_compression_policy('locations', INTERVAL '7 days');
SELECT add_retention_policy('locations', INTERVAL '180 days');

-- 回放降采样（连续聚合）
CREATE MATERIALIZED VIEW locations_1m WITH (timescaledb.continuous) AS
SELECT device_id, tenant_id, time_bucket('1 minute', ts) AS bucket,
       last(geom,ts) AS geom, last(spd,ts) AS spd, last(cog,ts) AS cog
FROM locations
GROUP BY device_id, tenant_id, time_bucket('1 minute', ts)
WITH NO DATA;
SELECT add_continuous_aggregate_policy('locations_1m',
  start_offset => INTERVAL '3 hours', end_offset => INTERVAL '1 minute',
  schedule_interval => INTERVAL '5 minutes');

-- ── 遥测 hypertable（结构同理；压缩 14d, 保留 365d）──
CREATE TABLE telemetry (
  device_id BIGINT NOT NULL, tenant_id BIGINT NOT NULL, ts TIMESTAMPTZ NOT NULL,
  battery SMALLINT, csq SMALLINT, rsrp SMALLINT, rssi SMALLINT, snr SMALLINT,
  operator TEXT, net TEXT, ip TEXT, apn TEXT, cell JSONB, sim JSONB,
  PRIMARY KEY (device_id, ts));
SELECT create_hypertable('telemetry','ts', chunk_time_interval => INTERVAL '1 day');

-- ── 配置：desired / reported 镜像（单调 ts 防回放）──
CREATE TABLE device_config_desired (
  device_id  BIGINT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  ts BIGINT NOT NULL, loc INT, status INT, move BOOL, agnss INT,
  updated_at TIMESTAMPTZ DEFAULT now());
CREATE TABLE device_config_reported (LIKE device_config_desired INCLUDING ALL);

CREATE TABLE commands (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  device_id  BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  cmd        TEXT NOT NULL, payload JSONB NOT NULL,
  status     TEXT NOT NULL DEFAULT 'sent',      -- sent|acked|timeout|failed
  sent_at    TIMESTAMPTZ DEFAULT now(), acked_at TIMESTAMPTZ, ack_payload JSONB);
CREATE INDEX ON commands(device_id) WHERE status = 'sent';

-- ── 地理围栏 + 去抖状态机 + 告警 ──
CREATE TABLE geofences (
  id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name TEXT NOT NULL, kind TEXT CHECK (kind IN ('polygon','circle')),
  geom geometry(Polygon,4326), center geometry(Point,4326), radius_m REAL,
  trigger TEXT DEFAULT 'both',                  -- enter|exit|both
  dwell_s INT, hysteresis_m REAL DEFAULT 30,
  expected TEXT DEFAULT 'any',                  -- 'inside' = 安全区语义
  schedule JSONB, enabled BOOLEAN DEFAULT true);
CREATE INDEX ON geofences USING GIST(geom);
CREATE INDEX ON geofences USING GIST(center);

CREATE TABLE geofence_state (                   -- 每 (设备,围栏) 去抖机
  geofence_id BIGINT, device_id BIGINT, inside BOOLEAN NOT NULL,
  since TIMESTAMPTZ NOT NULL, candidate BOOLEAN, candidate_since TIMESTAMPTZ,
  PRIMARY KEY (geofence_id, device_id));

CREATE TABLE alerts (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT NOT NULL, device_id BIGINT NOT NULL,
  type TEXT NOT NULL, severity TEXT DEFAULT 'info',
  geofence_id BIGINT, geom geometry(Point,4326), ts TIMESTAMPTZ DEFAULT now(),
  context JSONB, state TEXT DEFAULT 'open', dedup_key TEXT NOT NULL,
  acked_at TIMESTAMPTZ);
CREATE INDEX ON alerts(tenant_id, ts DESC);
CREATE INDEX ON alerts(device_id, type, ts DESC);   -- 冷却查询
```

**要点**：① 永远存 WGS-84（GCJ-02 不可逆、毁距离/围栏运算）。② 实时地图与"最近设备"只读 `devices.last_fix_*`，不查 hypertable。③ 多租户：事务里 `SET LOCAL app.tenant_id = ...` 配合 RLS 做纵深防御。④ 内部主键 `BIGINT`，对外暴露 `uuid`。

---

## 4. 后端工程结构

```
custom/server/
├── DESIGN.md                 # 本文档
├── docker-compose.yml        # timescaledb-ha + emqx + redis + (mosquitto 仅本地)
├── Dockerfile
├── Makefile
├── go.mod
├── cmd/
│   └── locsrv/main.go        # 解析 --mode，分发到对应 runner
├── migrations/               # goose .sql（含 create_hypertable/扩展）
│   └── 0001_init.sql
├── internal/
│   ├── config/               # 环境变量/配置加载
│   ├── store/                # pgx 池 + sqlc 生成代码 + 原生 ST_* 查询
│   │   ├── queries/*.sql     # sqlc 输入
│   │   └── gen/              # sqlc 输出
│   ├── domain/               # device / location / command / geofence / alert 领域服务
│   ├── ingest/               # MQTT 消费、解析、批写、内联围栏判定
│   ├── realtime/             # WS hub + Redis pub/sub 扇出
│   ├── api/                  # chi 路由、handler、中间件(auth/tenant/RLS)
│   ├── auth/                 # JWT + refresh + Argon2id + RBAC
│   ├── broker/               # EMQX publish 封装 + topic 构造
│   ├── geo/                  # WGS84↔GCJ02↔BD09 转换、降采样
│   └── worker/               # River 任务定义
└── pkg/                      # 可复用小工具
```

技术栈：chi v5 · pgx/v5 + sqlc · goose · golang-jwt v5 + Argon2id · coder/websocket · go-redis v9 · River · slog · prometheus client。

---

## 5. API 契约（节选）

```
Auth     POST /auth/login | /auth/refresh | /auth/logout      GET /auth/me
Devices  GET|POST /devices      GET|PATCH|DELETE /devices/{id}
         GET /devices/{id}/config      PUT /devices/{id}/config        # 下发期望(单调ts)
         POST /devices/{id}/commands   GET /devices/{id}/commands      # 下发+ack历史
         POST /devices/{id}/arm | /disarm                             # 防盗布防
Groups   GET|POST|PATCH|DELETE /groups
Location GET /positions                                                # 地图引导(读Redis)
         GET /devices/{id}/track?from&to&downsample=auto|raw|1m|1h&to=wgs84|gcj02|bd09
         GET /devices/nearest?lat&lon&radius_m&limit                   # PostGIS KNN <->
Geofence GET|POST|PATCH|DELETE /geofences
Alerts   GET /alerts?type&device&since&cursor   POST /alerts/{id}/ack
Routing  GET /devices/{id}/route?from_lat&from_lon                     # 高德代理(服务器密钥)
Share    POST /devices/{id}/share → 签名过期 token    GET /share/{token}  # 公开只读
Realtime GET /ws  (WSS 升级；短票据鉴权；op: sub / sub_group / viewport / unsub)
```

返回坐标的接口都支持 `?to=` 边界转换；列表用 keyset 分页；`track?downsample=auto`：≤6h 原始 / ≤7d `_1m` / >7d `_1h`，把每次回放点数压到几千以内。

请求示例：

```jsonc
// PUT /devices/{id}/config  —— 下发上报间隔
{"loc":15,"status":300,"move":true}
// → 服务器盖 ts=max(reported.ts,now)+1，retain 发 dev/.../config

// GET /devices/nearest?lat=39.9087&lon=116.3975&radius_m=2000&limit=10
{"items":[{"id":"...","name":"资产-A12","distance_m":143.2,
           "lat":39.9079,"lon":116.3962,"online":true,"last_fix_ts":169...}]}

// WS 客户端订阅视口
{"op":"viewport","bbox":[116.30,39.85,116.50,39.95]}
// 服务器推
{"ev":"fix","dev":"...","ts":169...,"lat":39.908,"lon":116.397,"cog":87,"spd":12.4}
```

---

## 6. 关键流程

- **(a) 实时跟踪**：浏览器 WS 订阅(设备/分组/视口)→ 每个点 `ingest` `PUBLISH live.<tenant>.<dev>` → `realtime` PSUBSCRIBE 投给匹配客户端 → 前端转 GCJ-02，并按 cog/spd 在两点间航位推算让 marker 平滑滑动。首屏读 `GET /positions`（Redis，亚毫秒）。
- **(b) 历史回放**：`track?downsample=auto` 按跨度选原始/`_1m`/`_1h` → PostGIS `ST_MakeLine(... ORDER BY ts)` + `ST_SimplifyPreserveTopology`，过滤 `fix<>'none'` → 前端 rAF 播放时钟二分+插值沿时间轴滑动；`spd<2km/h` 持续 >3min 标停留点。
- **(c) 找设备/导航**：`nearest` KNN 列最近设备 → 懒加载高德 → 深链高德 App（`dev=1` + 原始 WGS-84 避免二次偏移）或后端代理高德路线 → 目标移动(防盗)时持续跟随，偏移 >150m 提示"目标已移动，重新导航?"。
- **(d) 围栏告警**：摄取事务内定位落库后内联判定（多边形 `ST_Contains` / 圆 `ST_DWithin` + 滞回带 + K 点确认）→ Go Schmitt 状态机对 `geofence_state` 提交转换 → 事务提交后去重冷却 → `alerts` 行 + 事务性 outbox → River 投递(站内/微信模板/阿里云短信)。`hdop>5` 或 `sat<4` 的点不触发转换。
- **(e) 配置/命令下行**：见 §2 下行链路；ingest 消费 reported 后算 desired vs reported 的 drift。

---

## 7. 分阶段路线

**P0 — MVP：能用的实时地图 + 历史回放**
EMQX 切换 + 按设备鉴权；Go `api`+`ingest`；`tenants/users/devices/locations` schema；摄取管道（丢 none、去重、批写、Redis 缓存）；`realtime` WS + Redis pub/sub 实时地图；history track 接口（降采样）；React+MapLibre+天地图+MUI(M3) 车队看板 + 回放页；JWT。
**完成标准**：真机的点 ~2s 内上图；能拖时间轴看昨天轨迹；跨租户读返回 404（集成测试断言）。

**P1 — 设备管理 + 配置/命令 + 围栏告警**
注册/批量开通(CSV/二维码、按设备凭证生成)、分组、配置 desired-vs-reported UI、命令+ack 关联、围栏 CRUD + 内联评估器 + 状态机、告警管道 + outbox + 微信/站内、最近设备 KNN、RBAC、River worker 模式。
**完成标准**：开通设备→下发配置→设备应用并回报(drift 清零)；画安全区→秒级收到进出告警。

**P2 — 找设备/导航 + 防盗防丢 + 扩容**
高德路线代理 + App 深链、家人共享链接、防盗布防/撤防 + 移动自动加密上报(复用 `set_interval`)、篡改(突然离线)关联、排班围栏 + 周期巡检(离线/无定位/久静/上学时段)、遥测图表、低电告警 + 阿里云短信、服务端视口聚合、EMQX 集群化。
**完成标准**：布防设备移动→触发严重告警 + 自动加密跟踪；家人共享链接经高德导航到孩子；现有资源稳跑 1 万设备有余量。

---

## 8. 仍需注意/待办

1. **固件按设备凭证**：今天全体共用 一个共享账号；换 EMQX 后建议改为用户名=SN + 开通时下发密码（运行期凭证）——需固件配合一处小改。mTLS 作为企业版后置。
2. **命令 correlation id**：固件加回显 `"id"` 字段后可精确匹配 ack；在此之前 best-effort。
3. **高德/天地图密钥 + ICP 备案**：需要高德 JS key、高德 Web 服务 key（后端路线代理，带数字签名）、天地图 key；公网域名国内需 ICP 备案，提前办（有周期）。
