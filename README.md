# locator

基于中移物联网 **ML307C-GC** 模组（OpenCPU）的蜂窝 GPS 定位器：硬件（KiCad PCB）+ 设备固件 + 云端平台（Go 后端 + React 前端）。

| 目录 | 内容 |
|---|---|
| [`hardware/`](hardware/) | 定位器主板 PCB（KiCad 10，4 层 38×60 mm，含 Gerber/BOM/坐标）。见 [`hardware/README.md`](hardware/README.md) |
| [`custom_main/`](custom_main/) | 设备固件（OpenCPU 应用层，C）。使用说明见 [`custom_main/README.md`](custom_main/README.md) |
| [`server/`](server/) | 后端 `locsrv`（Go，PostgreSQL/TimescaleDB + Redis + MQTT）。见 [`server/README.md`](server/README.md)、[`server/DESIGN.md`](server/DESIGN.md) |
| [`web/`](web/) | 前端（Vite + React + MUI + MapLibre）。见 [`web/README.md`](web/README.md) |
| [`tools/`](tools/) | 调试脚本 `loc_cmd.sh`（MQTT 下发命令/监听）、`gen_ca_header.py`（CA 证书转 C 头文件） |
| [`OTA.md`](OTA.md) | 固件 OTA 打包与发布流程 |
| [`SConscript`](SConscript) | 固件模块构建脚本（由 SDK 的 scons 调用） |

## 固件功能

- **GNSS 定位上报**：内置 GNSS（GPS/BDS/QZSS/GLONASS + AGNSS），`fix>=2`（2D/3D）才上报；位移触发 + 心跳，省流量。
- **MQTTS 上行**（TLS 单向校验，发布到自建 broker）：
  - `dev/<id>/location`  定位（`fix` 为 `none`/`2d`/`3d`）
  - `dev/<id>/telemetry` 硬件遥测（含固件版本 `fw`/`build`）
  - `dev/<id>/status`    在线状态（presence，retained，LWT）
  - `dev/<id>/locinfo`   基站/WiFi 辅助定位原始数据（retained，供服务器三方解析）
- **远程配置**（desired/reported，retained）：
  - 下发 `dev/<id>/config`（整包 JSON，带单调 `ts` 防回放）→ 设备应用后回报 `dev/<id>/config/reported`
  - 离线下发也能在上线时补收（retained）；详见 `custom_main/README.md` §6、§12
- **远程动作命令**（下行 `dev/<id>/cmd`，回执 `.../cmd/ack`）：`cellinfo` / `wifiscan` / `gpsdiag` / `at` / `reboot` / `ota` 等
- **硬件状态上报**：电量、信号（CSQ/RSRP/RSSI/SNR）、运营商/制式/注册态、IP/APN、小区、SIM、IMEI/IMSI/ICCID/MSISDN。
- **网络状态灯**：GPIO4 直驱 PIN16，省电多状态闪烁（故障/未联网/信号弱/搜星/已定位）。
- **NTP 校时**：多公共服务器互备，UTC，每 1h 强制同步。
- **OTA**：`cm_ota` 自下载升级（`cm_httpclient` 分块下载，进度经 `cmd/ack` 上报），版本号 `APP_FW_VERSION`（语义版本）+ `APP_FW_BUILD`（构建时间.git 哈希）随 telemetry 上报。
- **一机一密（可选）**：MQTT 凭据由 `SN|IMEI` + HMAC 推导，与服务端 `/api/mqtt/auth` 对接。

> APN：统一走模组默认 / 核心网签约默认 APN（含私网卡）。
> 上报策略：在线直发，离线/发送失败即丢弃（无 flash 缓存，避免磨损）。

## 固件模块（`custom_main/`）

| 文件 | 职责 |
|---|---|
| `custom_main.c` | 启动编排 |
| `loc_net.c` | SIM/注册/激活/重连维护 |
| `loc_mqtt.c` | MQTTS 连接、定位上报、配置 desired/reported、动作命令、LWT |
| `loc_cfg.c` | 运行配置 + flash 持久化（magic+version+checksum，含 `applied_ts`） |
| `loc_status.c` | 硬件遥测采集上报（含 `fw`/`build`） |
| `loc_agnss.c` | AGNSS 星历下载/缓存，加速首次定位 |
| `loc_locaux.c` | 基站/WiFi 辅助定位采集（`locinfo`） |
| `loc_ntp.c` | NTP 校时 |
| `loc_led.c` | 网络状态灯（GPIO4/PIN16 直驱，省电闪烁） |
| `loc_diag.c` | 串口诊断 + GNSS/NMEA + 灯状态（定位/信号弱） |
| `loc_id.c` | 设备 SN 与各 topic 构建 |
| `loc_at.c` | AT/modem/GNSS 串行化锁 |
| `loc_cred.c` | 一机一密 MQTT 凭据推导 |
| `loc_ota.c` | 固件 OTA（cm_ota + cm_httpclient） |
| `loc_pm.c` | 电源管理 / 休眠 |
| `loc_dbg.c` | 双路调试日志 |

## 构建固件

本仓库**只包含应用层代码，不包含 OpenCPU SDK**。SDK（含 Windows 版 arm-none-eabi 工具链）请向中移物联网 / 模组供应商获取，并遵守其许可条款。

1. 把本仓库放到 SDK 根目录下的 `custom/` 目录（即本 README 位于 `<SDK>/custom/README.md`）。SDK 自带的 `custom/` 示例工程请先改名移走（例如 `custom.sdk_sample`）。
2. 生成本地部署配置（这两个文件已列入 `.gitignore`，只存在于本地，切勿提交）：
   ```bash
   # MQTT 服务器地址、账号、一机一密开关/私钥
   cp custom_main/inc/loc_secrets.example.h custom_main/inc/loc_secrets.h
   # broker 的 CA 证书（单向 TLS 校验服务器）
   python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h
   ```
   缺少任一文件时编译会直接报错并提示怎么做。
3. 在 SDK 根目录执行 `scons`（仅 Windows）。指定固件版本：`scons app_ver=1.0.1`（不传则为 `0.0.0-dev`）。

## 运行平台（后端 + 前端）

```bash
cd server
cp .env.example .env          # 改 JWT_SECRET / SUPERADMIN_PASSWORD
docker compose up --build     # 加 --profile demo 可启动模拟设备
```

生产部署见 [`server/DEPLOY.md`](server/DEPLOY.md)。所有密钥只放在本地 `.env` / `.env.prod`（已列入 `.gitignore`）。

前端的高德地图 key 在构建时通过 `VITE_AMAP_KEY` 注入（本地开发放在 `web/.env.local`，见 [`web/README.md`](web/README.md)）。

运行时依赖的服务各有其许可证：TimescaleDB（用到 Timescale License 下的压缩/保留/连续聚合功能）、EMQX、Redis、PostGIS 等，部署前请自行确认。

## 许可证

Copyright (c) 2026 1orz。本仓库按目录使用两种许可证：

| 范围 | 许可证 | SPDX |
|---|---|---|
| 硬件设计 [`hardware/`](hardware/)（原理图、PCB、封装/符号库、Gerber、BOM 等） | [CERN Open Hardware Licence v2 – 强互惠](hardware/LICENSE) | `CERN-OHL-S-2.0` |
| 其余全部（固件、后端、前端、工具、文档） | [Mozilla Public License 2.0](LICENSE) | `MPL-2.0` |

- **硬件（CERN-OHL-S-2.0）**：修改本设计或基于它生产、销售产品（PCB / 整机）时，必须以同一许可证公开完整的设计源文件（KiCad 工程），并保留源码地址 `https://github.com/1orz/ml307c-locator`。ML307C 模组等外购器件属于许可证中的「可获得元器件」（Available Component），不要求公开其内部设计。
- **软件（MPL-2.0）**：修改了本仓库的文件并对外分发时，需要以 MPL-2.0 公开这些文件的修改；与之组合的其他代码（包括闭源代码）不受影响。
- **中移物联网 OpenCPU SDK 不在本仓库内，也不受本许可证约束**，其使用须遵守中移物联网的许可条款。固件编译时与 SDK 链接。
- 第三方依赖（Go 模块、npm 包）各自遵循其许可证。

本项目与中移物联网无关联；ML307C 为其产品型号，仅用于说明适配的硬件。
