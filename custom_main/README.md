# ML307C-GC 定位上报固件 — 使用说明书

基于中移 ML307C-GC OpenCPU SDK 的车载/资产**定位上报**应用。
通过 **MQTTS** 上报定位/状态/遥测，支持 **下行命令**远程配置与诊断，提供 **GNSS + AGNSS + 基站 + WiFi** 多源定位。

> 文档约定：下文 `<SN>` 指模组序列号；`<broker-host>` / `<mqtt-user>` / `<mqtt-pass>` 指你自建 MQTT broker 的地址与账号（MQTTS，默认端口 `8883`），示例域名用 `mqtt.example.com`。
> 所有命令给两种写法：① 调试脚本 `tools/loc_cmd.sh`（推荐）② 原生 `mosquitto_pub/sub`。

---

## 目录
1. [快速上手（5 分钟）](#1-快速上手5-分钟)
2. [准备工作](#2-准备工作)
3. [设备身份与 MQTT topic](#3-设备身份与-mqtt-topic)
4. [实时监听消息](#4-实时监听消息)
5. [上行消息详解](#5-上行消息详解)
6. [下行命令详解](#6-下行命令详解)
7. [定位功能详解](#7-定位功能详解)
8. [调试脚本 loc_cmd.sh 完整用法](#8-调试脚本-loc_cmdsh-完整用法)
9. [典型使用场景](#9-典型使用场景)
10. [故障排查](#10-故障排查)
11. [服务器侧对接（基站/WiFi 解析、三源融合）](#11-服务器侧对接)
12. [配置与持久化](#12-配置与持久化)
13. [编译与烧录](#13-编译与烧录)
14. [模块与设计要点](#14-模块与设计要点)
15. [命令速查 & FAQ](#15-命令速查--faq)

---

## 1. 快速上手（5 分钟）

```bash
# ① 安装 mqtt 客户端（macOS）
brew install mosquitto            # Ubuntu: sudo apt install mosquitto-clients

# ② 告诉脚本你的 broker 地址/账号/CA 证书（单向 TLS 用，CA 默认 ~/ca.crt）
export LOC_MQTT_HOST=mqtt.example.com      # = <broker-host>
export LOC_MQTT_PORT=8883
export LOC_MQTT_USER='<mqtt-user>'
export LOC_MQTT_PASS='<mqtt-pass>'
export LOC_MQTT_CAFILE=~/ca.crt

# ③ 指定你的设备 SN（开机日志/任意上行消息里能看到）
export LOC_SN='<SN>'

# ④ 终端A：一直开着，看设备所有消息
bash tools/loc_cmd.sh watch

# ⑤ 终端B：发命令试试
bash tools/loc_cmd.sh reported     # 看设备回报的当前配置（验证设备在线）
bash tools/loc_cmd.sh gpsdiag      # 看 GPS 各星座卫星情况
bash tools/loc_cmd.sh cellinfo     # 上报基站信息
```

> 路径均相对本仓库根目录（即 SDK 的 `custom/` 目录）。

看到 `cmd/ack` 有回执 = 设备在线、命令通道正常。看不到任何回执 = 设备离线（见 [故障排查](#10-故障排查)）。

---

## 2. 准备工作

### 2.1 工具
- `mosquitto-clients`（提供 `mosquitto_pub` / `mosquitto_sub`）
  - macOS：`brew install mosquitto`
  - Ubuntu：`sudo apt install mosquitto-clients`

### 2.2 连接参数（固件侧与脚本侧须一致）
| 项 | 固件（本地文件，不入库） | 脚本 `tools/loc_cmd.sh`（环境变量） |
|---|---|---|
| Host | `loc_secrets.h`：`LOC_MQTT_HOST`（如 `mqtt.example.com`） | `LOC_MQTT_HOST` |
| Port | `loc_secrets.h`：`LOC_MQTT_PORT`（默认 `8883`，MQTTS / 单向 TLS） | `LOC_MQTT_PORT`（默认 `8883`） |
| 用户名/密码 | `loc_secrets.h`：`LOC_MQTT_USERNAME` / `LOC_MQTT_PASSWORD`（共享账号，`LOC_USE_DERIVED_CRED=0`） | `LOC_MQTT_USER` / `LOC_MQTT_PASS` |
| CA 证书 | `loc_ca_cert.h`（由 `tools/gen_ca_header.py` 从 CA 证书生成） | `LOC_MQTT_CAFILE`（默认 `~/ca.crt`） |
| ClientID | = 模组 SN | — |

> **改服务器/账号**：
> 1. 固件：`cp custom_main/inc/loc_secrets.example.h custom_main/inc/loc_secrets.h`，填写 `LOC_MQTT_HOST/PORT/USERNAME/PASSWORD`。若服务端已接入一机一密鉴权（`/api/mqtt/auth`），可设 `LOC_USE_DERIVED_CRED=1`：此时 username=`<SN>|<IMEI>`、password 由 `LOC_DEVICE_SECRET`（须与服务端 `DEVICE_SECRET` 一致）经 HMAC 推导（见 `loc_cred.h`），共享账号不再使用；broker 未接入时设为 1 会导致设备鉴权失败掉线。
> 2. CA 证书：`python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h`（换证书后重跑即可；模板见 `loc_ca_cert.example.h`）。
> 3. 脚本：设置上表右列的环境变量（也可直接改 `tools/loc_cmd.sh` 顶部的默认值）。
>
> `loc_secrets.h`、`loc_ca_cert.h` 已列入 `.gitignore`，缺少时编译会直接报错并提示；切勿把真实账号/私钥提交到仓库。

### 2.3 怎么知道设备 SN
任选其一：
- 调试串口日志：`[ID] dev=<SN>` 或 `[DIAG] sn=<SN>`
- 订阅 `dev/ml307c_gc/#`，任意消息 topic 中间那段即 SN
- 设备上线后 `status`/`telemetry` 都在 `dev/ml307c_gc/<SN>/...` 下

---

## 3. 设备身份与 MQTT topic

簇前缀 `dev/ml307c_gc`，`<SN>` 为模组序列号（`cm_sys_get_sn`，非法字符已替换为 `_`）。

| Topic | 方向 | retain | 内容 | 频率 |
|---|---|---|---|---|
| `…/<SN>/status` | 上行 | ✅ | presence：`{"online":true/false}` | 上线/掉线时 |
| `…/<SN>/telemetry` | 上行 | ❌ | 完整硬件遥测 | 每 `status_interval`（默认 60s） |
| `…/<SN>/location` | 上行 | ❌ | GNSS 定位 | 每 `loc_interval`/位移触发 |
| `…/<SN>/locinfo` | 上行 | ✅ | 辅助定位原始数据（cell/wifi） | 手动触发 |
| `…/<SN>/config` | 下行 | ✅ | 期望配置 desired（整包 JSON，带单调 `ts`） | 服务器改配置时 |
| `…/<SN>/config/reported` | 上行 | ✅ | 实际生效配置 reported | 上线 / desired 生效后 |
| `…/<SN>/cmd` | 下行 | — | 动作命令（cellinfo/wifiscan/gpsdiag/at/reboot/ota） | — |
| `…/<SN>/cmd/ack` | 上行 | ❌ | 命令回执 | 每条命令后 |

> `status`、`locinfo`、`config`、`config/reported` 都是 **retained（保留消息）**：新订阅者一连上就能立刻收到“最后一次”值（配置因此**离线下发也能在上线时补收**）。

---

## 4. 实时监听消息

```bash
# 脚本（推荐）：持续订阅该设备全部 topic（连接参数取自 LOC_MQTT_* 环境变量，见 §2.2）
LOC_SN=<SN> bash tools/loc_cmd.sh watch

# 原生：全部设备全部消息
mosquitto_sub -h <broker-host> -p 8883 -u <mqtt-user> -P <mqtt-pass> --cafile ~/ca.crt \
  -t 'dev/ml307c_gc/#' -v

# 只看某一类（+ 通配 SN）
... -t 'dev/ml307c_gc/+/location'
... -t 'dev/ml307c_gc/+/telemetry'
... -t 'dev/ml307c_gc/<SN>/cmd/ack'
```
`-v` 让 mosquitto_sub 同时打印 topic 和 payload。

---

## 5. 上行消息详解

### 5.1 location（定位）
```json
{"ts":1782293975,"fix":"3d","lat":39.904200,"lon":116.407400,
 "alt":35.0,"spd":0.0,"cog":0.0,"sat":9,"hdop":1.2,"ag":true}
```
| 字段 | 类型 | 含义 |
|---|---|---|
| `ts` | int | UTC 秒（NTP 校时后） |
| `fix` | string | 定位模式：`none`=无定位 / `2d`=2D / `3d`=3D（NMEA GSA）。**仅 `2d`/`3d` 为有效定位**（内部 `fix>=2`） |
| `lat`/`lon` | float | 纬/经度（度，6 位小数）。真实精度由 GPS 决定 ~米级；底层 float ~0.5–1.5m |
| `alt` | float | 海拔（米） |
| `spd` | float | 速度 **km/h** |
| `cog` | float | 航向（度，真北参照） |
| `sat` | int | 参与定位卫星数 |
| `hdop` | float | 水平精度因子（越小越好；定位后才有意义） |
| `ag` | bool | AGNSS 星历当前是否有效（`true`=用了星历加速）。**与是否定位无关** |

**上报节奏**（位移触发开=默认）：
- 移动（位移 ≥15m）且距上次 ≥ `loc_interval` → 上报
- 静止 → 按心跳 ≥ `max(loc_interval, 300s)` 才发一次（省流量）
- 关闭位移触发 → 固定每 `loc_interval` 上报

> **仅有效定位才上报**：`LOC_REPORT_ONLY_FIXED=1`，`fix` 为 `none`（无定位）时直接不发 —— 没定上位期间 `location` topic 不会有新消息（看 `status`/`telemetry` 判断设备是否在线）。
> 离线（MQTT 断开）期间定位点**直接丢弃**，不缓存（避免磨损 flash）。

### 5.2 telemetry（硬件遥测）
```json
{"ts":1782282644,"fw":"1.0.0","build":"20260625120000.a1b2c3d","uptime":28862,"vbat":3925,
 "csq":31,"rsrp":-75,"rssi":-51,"snr":32,"oper":"CHINA MOBILE","rat":7,"reg":1,"cid":12345678,"tac":12345,
 "ip":"10.12.34.56","apn":"CMIOT","sim":true,"time_ok":true,
 "imei":"86xxxxxxxxxxxxx","iccid":"8986xxxxxxxxxxxxxxxx","imsi":"46008xxxxxxxxxx","msisdn":"+86..."}
```
| 字段 | 含义 |
|---|---|
| `fw` | 固件语义版本（`APP_FW_VERSION`，OTA 决策/差分匹配以此为准） |
| `build` | 构建时间戳.git 短哈希（`APP_FW_BUILD`，仅排障追溯，不参与版本比较） |
| `uptime` | 本次运行秒数（**单调时钟**，不受 NTP 跳变影响；约 248 天回绕） |
| `vbat` | 电池电压 mV |
| `csq` | 信号质量 0–31（99=无效） |
| `rsrp`/`rssi` | **整数 dBm**（如 -75）。头文件 `10*(x-140)` 是 0.1dBm 表示，此处取整数 dBm |
| `snr` | 信噪比 dB |
| `oper`/`rat`/`reg` | 运营商 / 接入制式 / 注册态（1 或 5=已注册） |
| `cid`/`tac` | 驻留小区 ID / 跟踪区码 |
| `ip`/`apn` | 本机 IP / 生效 APN |
| `sim` | SIM 是否就绪（连续 2 次失败才报 false，去抖） |
| `time_ok` | NTP 是否已校时成功 |
| `imei`/`iccid`/`imsi`/`msisdn` | 设备/卡标识 |

> `oper/csq/sim/ip/apn/msisdn` 等易抖字段采用“校验+保留上次正确值”，瞬时坏读不会发出垃圾。

### 5.3 status（presence，retained）
```json
{"online":true}     // 上线（每次连接成功，retained）
{"online":false}    // 掉线（设备异常断开时由 broker 遗嘱 LWT 发布）
```

### 5.4 locinfo（辅助定位，retained）
**基站：**
```json
{"src":"cell","ts":1782293006,"gfix":"3d","gsat":8,"glat":39.90,"glon":116.41,
 "n":1,"cells":[{"pri":true,"mcc":"460","mnc":"00","tac":12345,"cid":12345678,
                "pci":362,"rsrp":-79,"rssi":-59}]}
```
**WiFi：**
```json
{"src":"wifi","ts":1782292968,"gfix":"none","gsat":0,
 "n":10,"aps":[{"mac":"AABBCCDDEE01","rssi":-58,"ch":3},
               {"mac":"AABBCCDDEE02","rssi":-59,"ch":11}, ...]}
```
| 字段 | 含义 |
|---|---|
| `src` | `"cell"` 或 `"wifi"` |
| `gfix`/`gsat` | **采集时**的并发 GPS 状态（`none`/`2d`/`3d` / 卫星数） |
| `glat`/`glon` | 仅有效定位（`2d`/`3d`）时才带（GPS 当前坐标，用于三源对齐） |
| `n` | 小区数 / AP 数 |
| cell：`pri` | 是否主（驻留）小区（`true`=驻留，`false`=邻区） |
| cell：`mcc/mnc/tac/cid/pci` | 运营商代码 / 跟踪区 / 小区 ID / 物理小区 ID（`mnc` 已补齐 2 位） |
| cell：`rsrp/rssi` | 整数 dBm |
| wifi：`mac/rssi/ch` | AP 的 BSSID（MAC，12 位 hex）/ 信号 dBm / 信道 |

> WiFi 只有 MAC/RSSI/信道，**SDK 不提供 SSID**（定位用 MAC，不需要 SSID）。

### 5.5 cmd/ack（命令回执）
通用 `{"cmd":"<名>","ok":true/false, ...}`；各命令的额外字段见 [下行命令详解](#6-下行命令详解)。

---

## 6. 下行命令详解

> 通用：命令发到 `dev/ml307c_gc/<SN>/cmd`，回执在 `dev/ml307c_gc/<SN>/cmd/ack`。
> 脚本会在发完命令后自动订阅一会儿回执并打印。

### 6.1 配置下发（desired / reported，retained）

配置**不走 `cmd`**，改用「期望态/上报态」模型（走 `config` topic），**离线下发也能在设备上线时补收**。

- **下发**（服务器→设备）：发到 `dev/ml307c_gc/<SN>/config`，**retained + QoS1**，整包 JSON 带单调 `ts`：
  ```json
  {"ts":1782370000,"loc":10,"status":60,"move":true,"agnss":90}
  ```
  | 字段 | 范围 | 含义 |
  |---|---|---|
  | `ts` | >0 单调递增 | 下发序号（用 Unix 秒即可）。**必填**；设备只应用比上次更大的 `ts`（防回放） |
  | `loc` | 1–1800 | 定位上报间隔(s) |
  | `status` | 5–3600 | 遥测上报间隔(s) |
  | `move` | bool | 位移触发开关（true=移动密报/静止省流量） |
  | `agnss` | 0–120 | AGNSS 缓存复用分钟数（0=关闭 AGNSS） |
  - 字段**可选，缺省沿用当前值**（可只改一项）；任一字段越界 → 整包拒绝、配置不变。
- **回报**（设备→服务器）：每次上线、及每次 desired 生效后，发到 `dev/ml307c_gc/<SN>/config/reported`（retained）：
  ```json
  {"ts":1782370000,"loc":10,"status":60,"move":true,"agnss":90}
  ```
- **脚本**：`loc_cmd.sh config '{"loc":5,"move":true}'`（自动注入 `ts`）；`loc_cmd.sh reported`（看回报）；`loc_cmd.sh config-clear`（清除）
- **原生**：
  ```bash
  mosquitto_pub ... -t 'dev/ml307c_gc/<SN>/config' -r -m '{"ts":'$(date +%s)',"loc":5}'
  ```

> 首次开机用内置默认（`loc=10/status=60/move=on/agnss=90`，`applied_ts=0`）；任何 `ts>0` 的 desired 都会覆盖。详见 §12。
> `ts` 只比大小、不依赖设备 RTC 是否准；服务器保证每次改配置时 `ts` 递增即可。

### 6.2 cellinfo — 上报基站信息（同步）
- **用途**：取驻留+邻区小区信息发到 `/locinfo`，供服务器三方解析坐标
- **语法**：`{"cmd":"cellinfo"}`
- **脚本**：`loc_cmd.sh cellinfo`
- **回执**：`{"cmd":"cellinfo","ok":true,"n":1}`（`n`=小区数）
- **数据**：发到 `…/locinfo`（`src:"cell"`，retained），见 [5.4](#54-locinfo辅助定位retained)
- **注意**：`n=1` 常态只有驻留小区；邻区按模组状态才有，属正常

### 6.3 wifiscan — WiFi 扫描（异步，会断网）
- **用途**：扫描周围 WiFi AP 的 MAC/RSSI 发到 `/locinfo`，服务器解析坐标（室内救急）
- **语法**：`{"cmd":"wifiscan"}`
- **脚本**：`loc_cmd.sh wifiscan`（脚本会监听 95s）
- **回执（立即）**：`{"cmd":"wifiscan","ok":true,"started":true}`；正忙 → `{"ok":false,"busy":true}`
- **数据（约 60–90s 后）**：发到 `…/locinfo`（`src:"wifi"`，retained）
- **⚠️ 重要**：WiFi 与蜂窝**共用射频**，扫描必须 `CFUN=5` 关射频 → **设备短暂离线约 60–90s**（你会看到 `status` 先 `online:false` 再 `online:true`），扫完自动恢复网络、重连 MQTT 再发结果。**不能高频/周期跑。**

### 6.4 gpsdiag — GPS 卫星诊断
- **用途**：各星座可见/有信号卫星数 + 信噪比，定位排障一锤定音
- **语法**：`{"cmd":"gpsdiag"}`
- **脚本**：`loc_cmd.sh gpsdiag`
- **回执**：
  ```json
  {"cmd":"gpsdiag","ok":true,"fix":"none","used":0,"hdop":0.0,
   "gps":{"v":8,"t":0,"snr":0},"bds":{"v":12,"t":0,"snr":0},
   "glo":{"v":5,"t":0,"snr":0},"qzss":{"v":2,"t":0,"snr":0}}
  ```
- **字段**：`fix`(`none`/`2d`/`3d`)/`used`/`hdop` 当前定位状态；每星座 `v`=可见数 `t`=有信号数 `snr`=最强信噪比(dBHz)
- **怎么判读**：
  | 现象 | 结论 |
  |---|---|
  | `v>0` 但 `t/snr` 全 0 | **收不到任何信号** → 天线没接好/室内/没朝天 |
  | `t>0`、`snr` 有值（20–40）但 `fix:"none"` | 能收到、还没定上 → 给时间/信号弱，AGNSS 会帮加速 |
  | `v=0`（全 0） | 冷启动还没星历 → 等 AGNSS（看 location 的 `ag`） |

### 6.5 at — 原生 AT 透传（把 MQTT 当远程串口）
- **用途**：远程下发任意 AT 指令、拿回响应，现场排障神器
- **语法**：`{"cmd":"at","at":"<AT指令>","tmo":<秒,可选默认5>}`
- **脚本**：`loc_cmd.sh at 'AT+CSQ'` 或 `loc_cmd.sh at 'AT+CGDCONT?' 5`
- **回执**（发到 `cmd/ack`，响应里 `\r\n` 等已转义）：
  ```json
  {"cmd":"at","ok":true,"rsp":"AT+CSQ\r\r\n+CSQ: 31,99\r\n\r\nOK\r\n"}
  ```
- **注意**：
  - SDK 同步接口**不建议 >5s 的指令**（如 `AT+COPS=?` 全网搜索、`AT+CGDCONT=?`），会超时失败；`tmo` 封顶 30s
  - AT 串长度上限 ~200 字节
  - **安全**：裸 AT 能改 APN/重启/读卡信息。编译期开关 `LOC_CMD_AT_ENABLE`（`loc_mqtt.c`，默认 1），生产可设 0 关闭。务必确保 MQTT 鉴权 + TLS 已开

### 6.6 reboot — 重启设备
- **语法**：`{"cmd":"reboot"}`
- **脚本**：`loc_cmd.sh reboot`
- **回执**：`{"cmd":"reboot","ok":true}`（之后设备重启，约数秒后重新上线）

### 6.7 ota — 远程固件升级（OTA）
- **语法**：`{"cmd":"ota","url":"https://example.com/fw/ml307c/1.0.1/app.bin","ver":"1.0.1"}`
- **回执**：受理后先回 `{"cmd":"ota","stage":"queued"}`，之后 worker 持续在 `cmd/ack` 上报进度：`stage` 依次为 `begin` → `cap`（升级区容量/所需大小）→ `dl`（先带 `total`，再带 `pct`）→ `upgrade` → `rebooting`（`ok:true`，终态）；地址探测不通时回 `"stage":"probe","ok":false`（带 `code`/`rc`/`why`）。
  失败带 `"ok":false,"err":"..."`：命令层 `no url` / `bad url` / `same ver`（与当前版本相同）/ `ota busy`；下载/写入层如 `getsize` / `dl` / `write` / `incomplete` / `erase` / `nomem` 等（详见 `loc_ota.c`）。
- **机制**：基于 `cm_ota`——固件在独立 worker 线程里用 `cm_httpclient` 分块下载升级包（先 Range 探测可达，支持 HTTP / HTTPS 无证书校验，**须为可直接访问、无重定向**的静态地址）→ `cm_ota_firmware_write` 写入 → `cm_ota_upgrade` 重启升级，耗时数分钟。升级成功后以新固件重连，并在 `telemetry` 上报新的 `fw` 版本（平台据此确认升级结果）。
- **注意**：平台侧在「系统升级 → 版本管理」登记版本号 + 完整下载地址，下发时把该地址原样发给设备；`ver` 用于拒绝同版本重刷及记录/展示。出包、托管与推送全流程见仓库根目录 [`OTA.md`](../OTA.md)。
- **排障**：`{"cmd":"urltest","url":"http://.../x.bin"}` 只探测设备能否 HTTP 下载该地址（与 OTA 同一数据通路），不触发升级；回执带 `ok`/`code`(HTTP 码)/`rc`/`why`。

任何不认识的命令回 `{"cmd":"<名>","ok":false}`。

---

## 7. 定位功能详解

### 7.1 优先级链
```
GNSS(首选, fix>=2 即 2D/3D) + AGNSS星历加速 + 参考坐标(加速首次定位)
       └─ 没定上时 ─→ cellinfo(基站) / wifiscan(WiFi) → 服务器解析坐标
```

### 7.2 GNSS
- 多系统：GPS + 北斗 + GLONASS + 准天顶（`loc_diag.c` 的 `cm_gnss_open`）
- NMEA 1Hz；`fix>=2`（2D/3D）才算有效定位（`fix` 实为 NMEA GSA 模式：1=无定位/2=2D/3=3D；cm_gnss.h 的 GPS/DGPS/PPS 注释有误）
- **定不上位 99% 是天线/遮挡**：先 `gpsdiag` 看 `v/t/snr`，再接好有源 GNSS 天线、拿到室外开阔处

### 7.3 AGNSS（星历加速）
- `loc_agnss` 联网下载星历，缩短首次定位时间（TTFF）
- **缓存复用**：按模组 NV 有效期（120min）+ `cm_agnss_state_query` 判断，不重复下载省流量
- 复用窗口 = `agnss_cache_min`（远程可改：config 的 `agnss` 字段，0=关闭）
- location 的 `ag` 字段反映星历当前是否有效

### 7.4 参考坐标（refloc / seed）
- 注入一个粗略初始位置，进一步加速首次定位；**不再编译期硬编码城市坐标**（异地部署/漫游会注错种子）
- 改为**运行时由服务器下发**：尚未定位（`fix<2`）时，设备周期性把基站原始数据发到 `/locinfo`（冷启动最多 `LOC_SEED_BOOT_TRIES` 次，间隔约 `LOC_SEED_BOOT_S` 秒，见 `loc_mqtt.c`），服务器 LBS 解析出 WGS-84 坐标后下发 `{"cmd":"seed","lat":..,"lon":..}`，固件调 `loc_agnss_inject_refloc()` 注入；回执 `{"cmd":"seed","ok":true,"applied":true/false}`
- 已有真实定位时不注入（不覆盖真实位置）；定位到位后停止请求种子
- **ML307C 仅支持 mode=2**（定位成功后自动更新为真实位置）
- **不写模组 NV、断电不保留**；靠每次开机后重新请求/下发注入

### 7.5 基站/WiFi 辅助
- 都只上报**原始数据**到 `/locinfo`，坐标解析在**服务器侧**（见 [第 11 节](#11-服务器侧对接)）
- 基站：非破坏性、随时可用；WiFi：会断网，仅按需

---

## 8. 调试脚本 loc_cmd.sh 完整用法

脚本位置：`tools/loc_cmd.sh`。连接参数用环境变量 `LOC_MQTT_HOST` / `LOC_MQTT_PORT` / `LOC_MQTT_USER` / `LOC_MQTT_PASS` / `LOC_MQTT_CAFILE` 指定（未设置时取脚本顶部默认值，见 §2.2）；`LOC_SN` 指定设备。

| 子命令 | 作用 | 监听时长 |
|---|---|---|
| `watch` | 持续订阅该设备全部 topic | 持续（Ctrl-C 退出） |
| `ack` | 只订阅 `cmd/ack` | 持续 |
| `config '<json>'` | 下发配置(desired，retained，自动注入 ts) | 6s |
| `reported` | 看设备回报的实际生效配置 | 6s |
| `config-clear` | 清除 retained desired | — |
| `cellinfo` | 基站信息 → /locinfo | 6s |
| `wifiscan` | WiFi 扫描(断网~90s) → /locinfo | 95s |
| `gpsdiag` | GPS 诊断 | 6s |
| `at '<AT>' [tmo]` | AT 透传 | tmo+6s |
| `reboot` | 重启 | 6s |
| `raw '<json>'` | 发任意原始 JSON | 6s |

```bash
export LOC_MQTT_HOST='<broker-host>' LOC_MQTT_USER='<mqtt-user>' LOC_MQTT_PASS='<mqtt-pass>'
export LOC_MQTT_CAFILE=~/ca.crt
export LOC_SN='<SN>'

bash tools/loc_cmd.sh watch
bash tools/loc_cmd.sh reported
bash tools/loc_cmd.sh config '{"loc":30}'
bash tools/loc_cmd.sh config '{"move":true}'
bash tools/loc_cmd.sh config '{"agnss":90}'
bash tools/loc_cmd.sh cellinfo
bash tools/loc_cmd.sh wifiscan
bash tools/loc_cmd.sh gpsdiag
bash tools/loc_cmd.sh at 'AT+CSQ'
bash tools/loc_cmd.sh at 'AT+CGDCONT?' 5
```

> 发命令后脚本会自动订阅 `cmd/ack` + `locinfo` 若干秒并打印回执。结果是异步的，长时间观察请另开 `watch`。

---

## 9. 典型使用场景

### 场景 A：调试 GPS 定不上位
```bash
LOC_SN=<SN> bash tools/loc_cmd.sh gpsdiag
```
- 看各星座 `v/t/snr`：`v>0 t=0` → 天线/遮挡；`t>0 fix=0` → 等定位/信号弱
- 同时看 location 的 `ag`：`ag:true` 说明星历已就绪（软件没问题，问题在信号）
- 接好有源 GNSS 天线、拿到室外，再 `gpsdiag` 对比

### 场景 B：省流量（电池/资费敏感）
```bash
bash tools/loc_cmd.sh config '{"loc":60,"status":300,"move":true}'  # 定位60s/状态5min/开位移触发
```

### 场景 C：高频跟踪（调试期）
```bash
bash tools/loc_cmd.sh config '{"move":false,"loc":5}'   # 关位移触发=固定间隔, 5s 一条
```

### 场景 D：室内/无 GPS，用基站+WiFi 兜底
```bash
bash tools/loc_cmd.sh cellinfo        # 先来基站(不断网)
bash tools/loc_cmd.sh wifiscan        # 再来WiFi(断网~90s)
# 服务器拿 /locinfo 的 cell/wifi 去三方库解析坐标
```

### 场景 E：现场远程排障（不用接串口）
```bash
bash tools/loc_cmd.sh at 'AT+CSQ'         # 信号
bash tools/loc_cmd.sh at 'AT+COPS?'       # 当前运营商/制式
bash tools/loc_cmd.sh at 'AT+CGREG?'      # 注册态
bash tools/loc_cmd.sh at 'AT+CGDCONT?' 5  # PDP/APN
```

---

## 10. 故障排查

| 现象 | 可能原因 | 排查 |
|---|---|---|
| watch 只见 `online:true`/旧 retained，无 ack/telemetry | 设备**当前离线**（online 是过期 retained 值） | 看 60s 内有无 `telemetry`；`reported` 收不到即离线 |
| `cellinfo`/`wifiscan`/`gpsdiag` 回 `ok:false` 或无响应 | 跑的是**旧固件** | 看 `telemetry` 的 `fw` 字段确认版本；过旧则重新编译烧录 |
| 长时间收不到 `location`（只有 telemetry） | 没定上位（`fix:none` 时**不上报** location） | `gpsdiag` 看 `v/t/snr`；接好有源天线、去室外 |
| 发了 config 不生效 | `ts` 不比上次大 → 被当回放忽略 | 用更大的 `ts`（脚本自动取 Unix 秒）；看 `config/reported` 的 `ts` 确认是否已应用 |
| telemetry 偶发 `sim:false`/`ip` 乱码 | 网络/SIM 瞬时抖动 | 已用“校验+保留上次值”过滤；若烧的旧版无此修复则升级 |
| `wifiscan` 后设备短暂离线 | **正常**：CFUN=5 关射频扫描 | 约 60–90s 自动恢复 |
| 频繁重启（telemetry `uptime` 反复变小） | 崩溃/看门狗/掉电 | 接串口看重启前最后 `[APP]/[NET]/...` 日志；`custom_main.c` 顶部 `EN_*` 可二分定位 |
| `at` 命令超时失败 | 用了 >5s 的 AT（如 `AT+COPS=?`） | SDK 同步接口限制，避免长指令；或调大 `tmo`（≤30） |

---

## 11. 服务器侧对接

设备只上报**原始数据**，坐标解析在服务器。

### 11.1 基站解析（OpenCelliD / unwiredlabs 等）
`/locinfo`（`src:"cell"`）里每个 cell 提供：`mcc`(=460) / `mnc`(已补 2 位) / `tac`(=LAC) / `cid` / 信号。
以 unwiredlabs 为例（伪 curl）：
```bash
curl -s https://us1.unwiredlabs.com/v2/process.php -d '{
  "token":"<YOUR_TOKEN>",
  "radio":"lte",
  "mcc":460,"mnc":0,
  "cells":[{"lac":12345,"cid":12345678,"signal":-79}],
  "address":1
}'
```

### 11.2 WiFi 解析（高德硬件定位 / Google Geolocation）
`/locinfo`（`src:"wifi"`）里 `aps[].mac` 即 BSSID。以 Google Geolocation 为例：
```bash
curl -s "https://www.googleapis.com/geolocation/v1/geolocate?key=<KEY>" -d '{
  "wifiAccessPoints":[
    {"macAddress":"AA:BB:CC:DD:EE:01","signalStrength":-58,"channel":3},
    {"macAddress":"AA:BB:CC:DD:EE:02","signalStrength":-59,"channel":11}
  ]
}'
```
> 注意把 `mac`（`AABBCCDDEEFF`）转成带冒号格式 `AA:BB:CC:DD:EE:FF`。

### 11.3 三源融合（cell / wifi / gps）
`/locinfo` 每条都带并发 GPS 快照 `gfix/gsat`（有定位还有 `glat/glon`）。服务器可按 `ts` 对齐三源、择优：
1. `gfix` 为 `2d`/`3d` → 直接信 GPS（`glat/glon`）
2. 否则 WiFi（AP 多、信号强时较准）
3. 再否则基站（最粗，但总有）

---

## 12. 配置与持久化

`loc_cfg`（flash/LittleFS 持久化，带 magic+version+checksum）：

| 项 | 默认 | 范围 | config 字段 |
|---|---|---|---|
| `loc_interval_s` | 10 | 1–1800 | `loc` |
| `status_interval_s` | 60 | 5–3600 | `status` |
| `move_trigger` | 1(on) | true/false | `move` |
| `agnss_cache_min` | 90 | 0–120 | `agnss` |
| `applied_ts` | 0 | — | （内部，记录已应用的 desired `ts`，防回放） |

- 配置经 `config`（desired，retained）下发，设备应用后回报 `config/reported`；详见 [§6.1](#61-配置下发desired--reportedretained)。
- 防回放：设备只应用 `ts` **大于** `applied_ts` 的 desired；首次开机 `applied_ts=0`，写一次默认。
- 改动**立即持久化**，重启沿用。
- 结构体加字段会变 version → **旧 flash 配置失效、回落默认**（如本次升级 v2→v3 加了 `applied_ts`，旧设备升级后配置会重置一次，需重新下发）。

---

## 13. 编译与烧录

- **SDK 不在本仓库内**：中移 ML307C OpenCPU SDK（含 Windows 版工具链）需另行向中移物联网/模组供应商获取；把本仓库放到 SDK 根目录下的 `custom/` 目录
- **本地部署配置**（已列入 `.gitignore`，缺少时编译直接报错）：
  ```bash
  cp custom_main/inc/loc_secrets.example.h custom_main/inc/loc_secrets.h   # 填 broker 地址/账号/一机一密
  python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h
  ```
- **编译**：Windows 交叉编译（scons + 厂商 toolchain），在 SDK 根目录执行 `scons app_ver=X.Y.Z`（如 `scons app_ver=1.0.1`；不传则固件版本为 `0.0.0-dev`，即 telemetry 的 `fw`）。OTA 只认更高版本，出 OTA 包前务必指定 `app_ver`
- 新增源文件需加入本仓库根目录 `SConscript`（即 SDK 的 `custom/SConscript`）的 `ram_source_files` 列表
- 烧录后验证：调试串口应见 `[APP] start ...`、`[ID] dev=<SN>`；订阅 MQTT 应见 `status/telemetry/location`
- **排查重启**：`custom_main.c` 顶部 `EN_*` 开关可逐模块禁用，二分定位崩溃点

> SDK 工具链仅支持 Windows，macOS/Linux 上无法直接编译；编辑器里 `cm_*.h` 找不到等报错是 IDE 头文件路径误报（SDK 头文件不在本仓库），不影响真实交叉编译。

---

## 14. 模块与设计要点

| 模块 | 职责 |
|---|---|
| `custom_main` | 启动编排（`EN_*` 开关） |
| `loc_dbg` | 双路调试日志（互斥串行化） |
| `loc_id` | SN → 设备 ID/topic（运行时构建，SN 安全化） |
| `loc_at` | **AT 串行化锁** + `loc_at_exec()` AT 执行 |
| `loc_cfg` | 运行配置 + flash 持久化 |
| `loc_net` | 网络维护 + 断网重连 + **维护模式**（WiFi 关射频让位） |
| `loc_ntp` | NTP 校时（UTC，多服务器互备） |
| `loc_diag` | GNSS 打开 + NMEA + 周期诊断 + **GSV 解析**（gpsdiag） |
| `loc_agnss` | AGNSS 下载 + 缓存复用 + 参考坐标注入 |
| `loc_mqtt` | MQTTS + 重连退避 + **配置(desired/reported)** + 动作命令 + AT 透传 |
| `loc_status` | 周期遥测（坏读“保留上次正确值”过滤；含固件版本 `fw`/`build`） |
| `loc_locaux` | 基站信息 + WiFi 扫描 worker |
| `loc_led` | 网络状态灯（GPIO4/PIN16 直驱，省电多状态闪烁） |

**关键设计**：
- **AT 通道串行化**：`cm_modem_*`/`cm_virt_at`/`cm_sim_*`/`cm_gnss_*` 共用底层 AT 管道、SDK 不保证线程安全 → 全部经 `loc_at` 锁，根治并发坏读
- **WiFi 扫描断网**：`CFUN=5` 关射频，`loc_net` 进维护模式让位，扫完恢复并等 MQTT 重连再发
- **离线不缓存**：定位点离线即丢（不写 flash，避免磨损）
- **网络灯 GPIO 直驱**：PIN16 在 OpenCPU 下复用为 GPIO4（无 NETLIGHT 自动功能，AT+MLED 无效），由 `loc_led` 自驱，省电闪烁
- **配置 desired/reported**：retained + 单调 `ts` 防回放；离线下发可在上线补收
- **APN 默认**：不按 ICCID 手动设，统一走模组/核心网签约默认（含私网卡）
- **uptime 单调时钟**；`ts` 用 UTC（NTP 后）
- **MQTT 重连**：上线边沿统一重订阅+重发上线（覆盖 SDK 自动重连）；失败指数退避（封顶 60s）
- **fix>=2 才算定位**：`fix` 实为 NMEA GSA 模式（1=无/2=2D/3=3D），cm_gnss.h 的 GPS/DGPS/PPS 注释有误（实测 fix=1 时 sat=0、坐标乱跳）

---

## 15. 命令速查 & FAQ

**命令速查**
```
# 配置（走 /config，retained，带单调 ts；缺省字段沿用当前值）
config  {"ts":<unix>,"loc":<1-1800>,"status":<5-3600>,"move":<bool>,"agnss":<0-120>}
        → 设备回报 /config/reported
# 动作命令（走 /cmd，回执 /cmd/ack）
cellinfo                     基站信息 → /locinfo
wifiscan                     WiFi扫描(断网) → /locinfo
gpsdiag                      GPS诊断
at {"at":"...","tmo":5}      AT透传
reboot                       重启
ota {"url":"https://.../app.bin","ver":"1.0.1"}  远程固件升级(cm_ota,进度回 /cmd/ack,数分钟)
urltest {"url":"http://.../x.bin"}               探测设备能否下载该地址(不升级)
seed {"lat":..,"lon":..}                         注入 AGNSS 参考坐标(通常由服务器自动下发)
```

**FAQ**

- **Q：发了 wifiscan 啥都没收到？**
  A：结果异步、约 60–90s 后到 `/locinfo`（扫描要断网恢复）。用 `watch` 持续看，或脚本会监听 95s。先确认设备在线（`reported` 或 `gpsdiag` 有回执）。

- **Q：收不到 location？**
  A：没定上位时 `fix` 为 `none`，**不上报** location（`LOC_REPORT_ONLY_FIXED=1`）；这是天线/遮挡问题。先 `gpsdiag` 看 `v/t/snr`，设备是否在线看 `telemetry`。

- **Q：WiFi 能不能给 SSID？**
  A：不能，SDK 的 wifiscan 只返回 BSSID(MAC)/RSSI/信道；定位用 MAC，不需要 SSID。

- **Q：`mnc` 为什么是 "00" 不是 "08"？**
  A：设备漫游驻留在中国移动公网小区（MNC 00），SIM 归属是 MNC 08，两者不同属正常。已补齐 2 位。

- **Q：参考坐标断电会丢吗？**
  A：模组 NV 不保留；每次开机未定位时设备会重新请求、服务器重新下发 `seed` 注入（见 §7.4）；定位成功后自动更新为真实位置。

- **Q：AT 透传安全吗？**
  A：走 MQTTS（TLS+鉴权）。裸 AT 较敏感，生产可把 `LOC_CMD_AT_ENABLE` 设 0 关闭。
