# 固件待办（Batch 11）

> 本机无嵌入式工具链，无法编译/烧录验证。**已写入代码**的两项请在 SDK 工程内编译确认后再烧录；**待实现**的四项给出落地方案，需在硬件上迭代。

## ✅ 已实现（随固件编译，未经真机验证）

### 1. MQTT 一机一密（推导凭据）
- 新增 `inc/loc_cred.h` + `src/loc_cred.c`：自带 SHA-256 / HMAC-SHA256 / Base64URL（无外部依赖）。
- `password = Base64URL(HMAC-SHA256(LOC_DEVICE_SECRET, "v1|"+SN+"|"+IMEI))[:32]`，`username = "SN|IMEI"`，与云端 `internal/auth/DeviceMQTTPassword` 字节级一致。
- `loc_mqtt.c` 连接选项按 `LOC_USE_DERIVED_CRED`(默认 0，在 loc_secrets.h 中开启) 使用推导凭据；`SConscript` 已登记 `loc_cred.c`。
- **上线前必须**：把 `LOC_DEVICE_SECRET` 改成与服务端 `DEVICE_SECRET` 相同的私钥；服务端配置 `DEVICE_SECRET`，broker 启用 mosquitto-go-auth HTTP 后端指向 `/api/mqtt/auth`、`/api/mqtt/superuser`、`/api/mqtt/acl`（见 server 的 mqttauth.go），并设 `MQTT_AUTH_TOKEN` 经 `X-Auth-Token` 头校验。ACL 已限制设备(clientid=SN)只能收发 `dev/ml307c_gc/<SN>/#`。

### 2. 下行命令 FIFO（修复同 tick 丢命令）
- `loc_mqtt.c` 把单槽 `s_cmd_buf` 覆盖式缓冲改为深度 4 的环形队列（`s_cmd_ring`/`s_cmd_head`/`s_cmd_count`），`loc_cmd_process` 每 tick 出队一条，队列满时才丢最旧并保留新命令。原 bug（同 1s tick 内第二条命令被静默覆盖丢弃）消除。

## ⏳ 待实现（给出方案，需硬件迭代）

### 3. 闪灯寻回 `find` 命令
- `loc_cmd_process` 增加 `else if (strcmp(cmd,"find")==0)` 分支：解析可选 `sec`（默认 30），调用新增的 `loc_led_find(uint32_t sec)` 并 `cmd_ack("find",1,NULL)`。
- `loc_led.c` 增加"强制寻回模式"：一个覆盖标志 + 到期时间，LED 状态机在该模式下走高频闪烁（如 5Hz），到期自动恢复正常优先级（fault>nonet>weak>search>fixed）。需与现有 LED 任务/定时器协调。
- ~~无蜂鸣器，仅能闪灯（硬件所限）~~ **更正(2026-07-13 硬件交叉审查)**:板上有 NS4150B 功放+喇叭焊盘,pin74(PWM0)→R33→功放、pin25(GPIO5)=PA_EN 使能——find 寻回可以发声:cm_pwm 输出 2-4kHz + GPIO5 拉高即可。

### 4. 复位原因 / 启动计数上报
- 开机在 `loc_cfg` flash 结构加 `uint32_t boot_count`，启动自增并持久化。
- 读复位原因：查 ML307C SDK 的 `cm_sys` 复位原因 API（如 `cm_sys_get_reset_reason` 或等价），映射为字符串。
- 在 `loc_status.c` 遥测 JSON 追加 `"reset":"<reason>","boot":<n>` 两字段；服务端 telemetry 已是 JSONB，落库无需迁移，前端设备监控可加两行展示。

### 5. 低功耗 PSM / eDRX
- 与"持久 MQTT 常连(keepalive 120s)+1s GNSS tick"设计相冲突，需先决定功耗档位策略（如静止判定后进入省电、有位移唤醒）。
- 落地：通过 `loc_at` 下发 `AT+CPSMS=1,...`（PSM）/`AT+CEDRXS=...`（eDRX）协商；GNSS 在间隔期下电；MQTT 改短连或长 keepalive。属较大改造，建议单独排期并在真机测功耗。

### 6. FOTA 下载进度细分（✅ 已完成：改用 cm_ota + cm_httpclient，见 OTA.md / loc_ota.c）
- 现 `ota` 命令用 `cm_fota`（URL→自动下载+多次重启，过程无进度回传，"升级中"为云端派生态）。
- 要真实进度需改用底层 `cm_ota`：`cm_http` 分块下载 + `cm_ota_firmware_write` 写入 + 每 N% 通过 `cmd/ack`（或新 topic）上报 `{"ota":"downloading","pct":NN}`；服务端解析后更新升级状态。属较大固件改造。

### 7. 定位状态及时性（推荐做，修"断电重启后仍显示 3D 卫星"）
- **根因**：`LOC_REPORT_ONLY_FIXED=1` 时无 fix 不上报定位报文，status 报文又不含 GNSS 状态，故云端 `last_fix_type` 一直停在上次的 "3d"；重启/冷启动/室内无定位期间云端毫无"当前无定位"信号。**与 120s keepalive 无关**。
- **平台侧已缓解(已上线)**：信息卡按 `last_fix_ts` 算定位年龄，在线但定位>3 分钟未更新时显示"3D 卫星 (N 分钟前)"，不再把过期定位当现状。
- **固件侧根治(推荐)**：在 `loc_status.c` 的 status JSON 里加一个 `"gfix":"none|2d|3d"` 字段——定位任务每 tick 把 `info.fix`(已有 `loc_fix_mode_str`)存到一个全局(如 `s_last_gnss_fix`)，status 任务读它输出。这样即使无定位，status 周期(默认约 60s)也会告诉云端"当前无 fix"。后端 `onStatus` 消费 `gfix`：为 none 时把 `last_fix_type` 记为 'none'（或单独 `current_fix` 列），前端即可显示"无定位/搜星中"。比平台侧年龄推断更及时准确。
- 另建议：开机连上后立即发一条 status（含 gfix=none），让云端第一时间知道在重新搜星。

> SOS（软件侧上报）按用户要求**不做**。加速度计确实无；~~SOS 物理键需新硬件~~ **更正**:板上已有用户键 SW2=KEY1(pin76=GPIO0,R30 100k 上拉,按下=低),固件可读/可中断。

## 🔴 硬件交叉审查新增待办(2026-07-13,均可 OTA 补)

### 8. 低电压保护(UVLO)——优先级最高
硬件无 UVLO(DW01A 2.4V 才断),模组 3.4V 以下行为未定义,**必须固件兜底**:周期读电压(可 cm_adc_vbat_read 或 cm_adc_read(CM_ADC_1) 读 pin96 分压——注意枚举 CM_ADC_1=2;分压系数 (1M+300k)/300k≈4.333,4.2V→0.969V),≤3.5V 告警上报并停 GNSS/降上报频率,≤3.4V 进最深睡眠且停止发射。不能用 cm_pm_poweroff(见下条)。

### 9. P3"关机"语义修正
pin7 被 R7 4.7k 常态下拉=手册定义的"自动开机、不考虑关机"电路——cm_pm_poweroff() 后模组会被立即重新拉起(等效重启)或无法再开机。**把 sleep mode=3 降级为 P2 深睡或直接拒绝并回 ack 错误**;loc_pm.h 注释"仅电源键可再开机"删除(本板无电源键);PWRKEY 唤醒回调(pin7 恒低)建议关闭 PM_POWERKEY_WAKE_EN 防误触发。

### 10. KEY1 用户键接入
pin76=GPIO0 注册输入中断(下降沿=按下):短按=立即定位上报,长按 3s=进/出深睡(顶替 PWRKEY 预留位),兼做 find 寻回确认。

