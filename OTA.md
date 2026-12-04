# 自建 OTA 升级（cm_ota 自下载方案）

> 完全自建、不依赖任何云平台（OneNET 等）：自己出包 → 自己的服务器托管+推送 → 设备自己下载升级。

本文中的尖括号均为占位符，按你的部署替换：`<SDK>` = ML307C OpenCPU SDK 根目录（本仓库位于 `<SDK>/custom/`）、`<server>` = 部署 locsrv 的服务器地址、`<ssh-host>` = 该服务器的 SSH 主机、`<deploy-dir>` = 服务器上 `docker-compose.prod.yml` 所在目录、`<device-uuid>` = 平台里的设备 ID、`<SN>` = 模组 SN。

## 0. 结论（为什么是这套）

设备固件的 OTA **用 `cm_ota`，不用 `cm_fota`**：

- `cm_fota`（最小系统方案）的下载是**模组黑盒**，在我们的测试设备上一直报 `855 = CM_FOTA_CMIOT_ERROR_DOWNLOAD`（下载失败）。排查确认**不是端口/安全组/流量卡**的问题（`urltest` 对 80 和 8088 两个端口都拿到 HTTP 206），而是 cm_fota 那套最小系统下载器本身的问题。
- `cm_httpclient`（模组 HTTP 栈）实测可用（206）。而 **`cm_ota` 的下载就是 APP 自己用 `cm_httpclient` 做的** → 直接绕开有问题的黑盒。
- 附带好处：`cm_ota` 全程 APP 可控 → 能把下载进度/各阶段/错误**实时上报 MQTT**。

`cm_fota` vs `cm_ota` 速查：

| | cm_fota（最小系统） | **cm_ota（本项目采用）** |
|---|---|---|
| 谁下载 | 模组黑盒 | APP 自己（`cm_httpclient`） |
| 可见性 | 无（只有成败回调） | 每块可见、能报进度% |
| 重启次数 | ~4 次 | 少（1~2 次） |
| 包 | `adiff -m`（mini） | `adiff -p`（差分）/ `FBFMake`（APP整包/全量） |
| 代码 | 2 个调用 | 下载循环+写入+升级（`loc_ota.c`） |

## 1. 端到端流程

```
出包(Windows SDK / Linux)  →  服务器 /fw 托管  →  API 推 {"cmd":"ota",url,ver}  →  设备 loc_ota worker
                                                                                      ├─ 探测可达(Range 0-9)
                                                                                      ├─ cm_ota_init + erase
                                                                                      ├─ cm_httpclient 分块下载(8KB)
                                                                                      ├─ cm_ota_firmware_write 每块写入
                                                                                      └─ cm_ota_upgrade → 重启进新版
```

## 2. 固件侧（custom_main）

- **`loc_ota.c` / `loc_ota.h`**：
  - `loc_ota_start()`：开机起一个 worker 线程（`custom_main.c` 里 `EN_OTA`）。
  - `loc_ota_request(url)`：`ota` 命令触发，非阻塞。
  - worker：`ota_do_upgrade()` = 探测 → `cm_ota_init/erase` → 分块 `http_range()` 下载 → `cm_ota_firmware_write` → 校验 `cm_ota_get_written_size()` == 文件长度 → `cm_ota_upgrade`。
  - `loc_ota_http_probe()`：Range 0-9 探测 URL 可达性（也供 `urltest` 命令用）。
- **`ota` 命令**：下行 `dev/ml307c_gc/<SN>/cmd` 收 `{"cmd":"ota","url":"http://.../system_patch.bin","ver":"0.0.6"}`。
  - URL 必须是 `http://` 或 `https://`，长度 ≤ 256 字符；建议用设备可直连、无重定向的地址。
  - 固件挡同版本（`ver` == 当前 `APP_FW_VERSION` → 回执 `err:"same ver"`）；已有升级在跑 → `err:"ota busy"`。
- **进度上报**（发到 `dev/ml307c_gc/<SN>/cmd/ack`）：`{"cmd":"ota","stage":"queued"}` → `begin` → `cap`(`cap`/`need`) → `dl,total` → `dl,pct` → `upgrade` → `rebooting,ok:true`。
  - **约定**：无 `ok` 字段 = 进度；`ok:true` = 成功；`ok:false`(+`err`/`why`) = 失败。
  - 失败时的 `err`：`no url` / `bad url` / `same ver` / `ota busy`（受理前）；`stage:"probe"`+`code`/`rc`/`why`（探测不通）；`ota_init` / `erase` / `http_create` / `getsize` / `nomem` / `dl` / `write`(+`at` 偏移) / `incomplete`(+`w`/`t`) / `upgrade <rc>`（worker 内）。
- **`urltest` 诊断命令**：`{"cmd":"urltest","url":"..."}` → 回执 `{ok,code(HTTP),rc(httpclient),why}`。判设备能否 HTTP 下到某 URL，和 OTA 解耦。

## 3. 服务器侧（server）

- **`internal/api/firmware.go`**（以下路径均带 `/api` 前缀，经 web 容器的 Caddy 反代到 api 服务）：
  - 固件版本库：`POST /api/firmware/releases {version,model,url,md5,note}`（仅超管；`version`/`model`/`url` 必填，`url` 须为完整 `http(s)://` 地址；版本号重复 → 409）。`GET /api/firmware/releases` 列出，`DELETE /api/firmware/releases/{id}` 删除。
  - 单台推送：`POST /api/devices/{id}/ota {version}` → 202 `{"ok":true}`。
  - 批量/灰度：`POST /api/firmware/ota {version, device_ids[] | group_id, percent, allow_downgrade}` → 200 `{"results":[{id,ok,error}]}`（`percent` 取前 ⌈n·percent/100⌉ 台；`allow_downgrade:true` 用于回滚）。
  - 保护：降级/同版本保护（`versionCmp`，对比设备 telemetry 上报的 `fw`）；**型号隔离**——设备和固件都必须标注型号且一致（如 `ML307C-GC`），否则拒推，防止跨型号刷砖。设备型号用 `POST /api/devices/{id}/model {"model":"ML307C-GC"}` 设置（前端"固件"页也可设）。
  - `md5` 只登记备查，设备端不校验；完整性由固件比对"已写入字节数 == 文件长度"兜底。
- **`internal/ingest/ingest.go` `onCmdAck`**：**收到无 `ok` 的 ack 当进度**（`UpdateCommandProgress`，不解析命令状态），只有 `ok:true/false` 才 resolve。
  - ⚠️ 修复过的坑：以前进度 ack（如 `{"stage":"begin"}`，无 ok）被当 `ok=false` → 命令被 `ResolveCommandAck` 标 **failed** → 前端闪现"升级失败"，等 telemetry 报了新版本又变"已是最新"。现已修。
- **`internal/api/commands.go`**：命令白名单含 `urltest`（Operator）和 `at`（Superadmin，`tmo` 1~5 秒）。
- **`/fw` 固件托管**：web 镜像的 Caddy（`web/Caddyfile`）里有隔离的 `handle_path /fw/* { root * /srv/fw; file_server }`（`file_server` 默认支持 HTTP Range/断点续传，无鉴权）。`server/docker-compose.prod.yml` 把部署目录下的 `./fw` 只读挂到 `/srv/fw`，并把 `./Caddyfile` 挂进容器（需与 `web/Caddyfile` 保持一致）。
  - 即：把包放到服务器 `<deploy-dir>/fw/`，设备就能从 `http://<server>:8088/fw/<文件名>` 下载（端口取决于 compose 里 web 的端口映射，默认 `8088:80`）。
  - 可选：若主机上已有别的反向代理占用 80/443（或你想用域名 + HTTPS，如 `https://example.com/fw/...`），在那个代理上加同样的 `handle_path /fw/*` 规则指向同一目录即可，要求同样是支持 Range、不重定向。

## 4. 打包（两种，产物都叫 `system_patch.bin`）

打包工具在 **SDK 里**（`<SDK>/tools/fota_tool/`，不在本仓库），官方说明见同目录的 `升级包制作方法及模组FOTA升级说明.txt`。

先从烧录 zip（`<SDK>/out/image/ML307C_APP.zip`）里解出 `system.img` + `user_app.bin`。

### A. 差分包（Windows `adiff.exe -p` / Linux `adiff_lnx -p`）
- 需要**旧+新两个 zip**；**旧基线必须字节等于设备当前跑的固件**（规则见 §5 和文末踩坑）。
- 命令（在 `<SDK>/tools/fota_tool/` 下，Windows 把 `adiff_lnx` 换成 `adiff.exe`）：
  ```
  adiff_lnx -p system_old.img system_new.img system_patch.bin \
            -a1 user_app user_app_old.bin user_app_new.bin -l fsall -s 20000
  ```
  - `-s 20000`（16 进制，即 128KB 分片）按官方建议不要改。
  - 设备文件系统剩余空间需 ≥ 包大小 + `max_backup_size`（adiff 日志里打印，16 进制）+ 12KB；固件 `cap` 阶段会上报 `cap`/`need` 便于核对。
- macOS 上没有原生版本，可在 linux/amd64 容器里跑 `adiff_lnx`（podman/docker 均可），例如：
  ```bash
  # 工作目录里放好 adiff_lnx 与 system_old.img/system_new.img/user_app_old.bin/user_app_new.bin
  podman run --rm --platform linux/amd64 -v "$PWD":/work -w /work alpine:3.22 \
    ./adiff_lnx -p system_old.img system_new.img system_patch.bin \
      -a1 user_app user_app_old.bin user_app_new.bin -l fsall -s 20000
  ```
  （macOS 的 podman 默认只把 `/Users` 挂进虚拟机，工作目录放在家目录下，别放 `/tmp`。）
- 优点：小（只改 app 时几 KB）。缺点：挑旧版、易因 build 时间戳错位失败。

### B. 全量包 / APP整包（**只能 Windows**，`FBFMake`）
- **只需新 `user_app.bin`，不挑旧版**（要求 system.img 不变，即只改了 app）。
- 命令（在 `<SDK>/tools/fota_tool/` 下，新 user_app.bin 放进 `a/`）：
  ```
  FBFMake_CF_V1.6-150.exe -o system_patch.bin -f config_app -a a -b a
  ```
  确认 `config_app` 的 `1_Image_Flash_Entry_Address`（本 SDK 版本里为 `0x002D7000`）与 user_app 起始地址一致（以烧录工具里看到的分区地址为准）。
- 设备文件系统剩余空间需 > app 整包大小 + 12KB。
- 在 macOS/Linux 上开发时，可用 Windows 虚拟机或另一台 Windows 机器跑这一步（例如通过 SSH 远程执行，配合共享目录或拷贝 `user_app.bin` / 取回 `system_patch.bin`）。

## 5. 版本 / 基线规则

- **目标版本必须 > 设备当前版本**（固件挡同版、服务端挡降级）。版本在 SDK 根目录编译时指定：`scons app_ver=X.Y.Z`（注入 `APP_FW_VERSION`）。不指定时为 `0.0.0-dev`，**发 OTA 的构建务必显式带 `app_ver=`**。（若你在 SDK 的 `EnvironConfig.VersionConfig` 里自行加了 `APP_FW_SEMVER`，它优先于命令行；原版 SDK 没有该项。）
- **差分**：`user_app.bin` 里编了 `APP_FW_BUILD`（时间戳.git 短哈希），**重编不字节等价** → 差分旧基线必须就是烧进设备的那一次产物（先编→刷→别再重编→拿同一个 zip 做差分）。
- **全量**：不依赖旧版，长期批量更省心（不用配对旧包、不会因基线错位失败）。

## 6. 部署要点

- 服务端/前端的构建与部署详见 `server/DEPLOY.md`；生产 compose 模板 `server/docker-compose.prod.yml` 用 `REGISTRY` / `TAG`（及可选 `MIRROR`）环境变量选镜像。
- 服务器多为 x86：在 Apple Silicon 等 arm64 机器上构建要加 `--platform linux/amd64`。
- 从 HEAD 构建（`git archive HEAD`）避免把未提交的 WIP 打进镜像。
- 无法直接 push 到镜像仓库时，可 `save → scp → load`：在服务器上 `docker load` 后，把镜像 `docker tag` 成 compose 期望的名字（`${REGISTRY}/locsrv:${TAG}`、`${REGISTRY}/locsrv-web:${TAG}`），再 `docker compose up -d --no-deps <svc>`（不 pull，用本地加载的镜像）。

## 7. 排查时间线（留档）

1. 现象：推 OTA，设备 `cm_fota` 回 `err 855`（3 秒失败、不重启）。
2. 逐步排除网络：`8883` 通、`8088`/`80` 不通？→ 安全组确认全开 → 加 `urltest` 命令实测 **80 和 8088 都 206** → **网络没问题**。
3. 定位：`cm_httpclient` 能下、`cm_fota` 不能 → 是 cm_fota 黑盒下载的问题。
4. 决策：**换 `cm_ota`**（自下载走 cm_httpclient）。
5. 首次成功：`0.0.4 → 0.0.5` **差分包（6152 字节）**，在 Linux 容器里用 `adiff_lnx -p` 出包，设备下载→应用→重启到 0.0.5。
6. 修回执 bug：进度 ack（无 `ok`）被误判失败 → 改 `onCmdAck` 用 `*bool` 区分"无 ok=进度 / ok=终态"。
7. 修 `queued` 回执：固件把 `queued` 从 `ok:true` 改成纯进度(不带 ok)，否则会被服务端当终态提前 resolve、后续进度更新不上。
8. 前端实时进度：列表接口返回 `ota_progress`，`Firmware.tsx` 渲染"下载%/应用中/重启中"，升级中刷新从 15s 提到 2.5s。
9. Windows 上 SCons 编译 + FBFMake 全量打包可脚本化；实测 **0.0.1 → 0.0.9 共 8 次升级(差分+全量)全部成功**。

## 8. 前端实时进度（升级状态列）

- 服务端 `DeviceUpgradeList`（`store/firmware.go`，接口 `GET /api/firmware/devices`）返回 **`ota_progress`**：该设备最新一条 ota 命令的 `ack_payload`（含 stage/pct）。
- 前端 `web/src/pages/Firmware.tsx`：
  - `otaProgressText()`：`{"stage":"dl","pct":41}`→"下载 41%"，`upgrade`→"应用中"，`rebooting`→"重启中"，`cap`→"检查空间"，`begin/queued`→"准备中"。
  - 升级状态列显示 `升级中 → 0.0.9 · 下载 41%`。
  - **有设备在升级时 `refetchInterval` 从 15s 提到 2.5s**（`isUpgradingRow` 判定），其余时候 15s，不浪费请求。
- 注意：全量包下载很快(~10s)，"下载 %"一闪而过；真正耗时的是"应用中/重启中"(~80s，写整包到 flash + 多次重启)。差分包几乎无下载时间。

## 9. 实操命令速查（一键流程）

前提：
- Windows 上装好 SDK 编译环境（能在 `<SDK>` 根目录跑 `scons`）。
- 已准备本地配置（不入库）：`custom_main/inc/loc_secrets.h`（从 `loc_secrets.example.h` 复制后填 `LOC_MQTT_HOST/PORT/USERNAME/PASSWORD`，或启用 `LOC_USE_DERIVED_CRED` + `LOC_DEVICE_SECRET`）与 `custom_main/inc/loc_ca_cert.h`（`python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h` 生成）。
- 服务器已按 `server/DEPLOY.md` 部署好，且服务端设置了 `API_KEY`（≥32 字符）。

**① 编固件（Windows，SDK 根目录，SCons）**
```bat
cd <SDK>
scons app_ver=0.0.X
:: 若 scons 不在 PATH：python -m SCons app_ver=0.0.X
:: 产物：out\image\ML307C_APP.zip —— 立刻归档一份，作为以后做差分的基线：
copy out\image\ML307C_APP.zip out\image\ML307C_APP-0.0.X.zip
```

**② 出包（二选一）**
```bash
# 以下在 <SDK> 根目录执行
# 全量(APP整包，Windows FBFMake)：把新 user_app.bin 放进 a/，再打包
unzip -o -j out/image/ML307C_APP.zip user_app.bin -d tools/fota_tool/a/   # 纯 Windows 下也可用资源管理器解压后拷入 a\
cd tools/fota_tool && FBFMake_CF_V1.6-150.exe -o system_patch.bin -f config_app -a a -b a
# 差分(adiff -p，需 old+new 两个 zip，见 §4A)
# 记下包的 md5（登记版本时填）：md5sum system_patch.bin（macOS: md5 -q；Windows: certutil -hashfile system_patch.bin MD5）
```

**③ 上传 + 注册 + 推送**
```bash
# 上传到服务器的 fw 目录（web 容器以 /fw/ 对外提供）
scp <SDK>/tools/fota_tool/system_patch.bin <ssh-host>:<deploy-dir>/fw/system_patch_0.0.X.bin

# 鉴权：脚本一律用固定 API key（服务端环境变量 API_KEY，请求头 X-API-Key，超管权限，不过期）；
#       不要在脚本里走 /api/auth/login 拿 token——access token 默认 15 分钟（ACCESS_TTL）就过期，脚本跑一半会 401。
BASE=http://<server>:8088/api
KEY=<your-api-key>

# 可选：先让设备自测能否下到这个 URL（和 OTA 解耦）
curl -fsS -X POST "$BASE/devices/<device-uuid>/commands" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"cmd":"urltest","url":"http://<server>:8088/fw/system_patch_0.0.X.bin"}'

# 注册版本（model 必填且须与设备型号一致）
curl -fsS -X POST "$BASE/firmware/releases" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"version":"0.0.X","model":"ML307C-GC","url":"http://<server>:8088/fw/system_patch_0.0.X.bin","md5":"<md5>","note":"<说明>"}'

# 设备型号未设置时先设一次
curl -fsS -X POST "$BASE/devices/<device-uuid>/model" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"ML307C-GC"}'

# 推送：单台
curl -fsS -X POST "$BASE/devices/<device-uuid>/ota" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"version":"0.0.X"}'
# 推送：批量 / 灰度（device_ids 或 group_id 二选一；percent 灰度比例；allow_downgrade 回滚用）
curl -fsS -X POST "$BASE/firmware/ota" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"version":"0.0.X","group_id":"<group-uuid>","percent":10}'

# 进度：轮询 cmd=ota 的 ack_payload（status: sent → acked/failed）
curl -fsS "$BASE/devices/<device-uuid>/commands?limit=5" -H "X-API-Key: $KEY"

# 远程 AT 诊断（读卡号/信号等，无需烧录；仅超管）
curl -fsS -X POST "$BASE/devices/<device-uuid>/commands" -H "X-API-Key: $KEY" -H 'Content-Type: application/json' \
  -d '{"cmd":"at","at":"AT+MCCID","tmo":5}'
```

调试时也可绕过服务端、直接用 MQTT 发命令（不会经过服务端的版本/型号保护，也不会记入命令历史，仅限调试）：
```bash
# 在本仓库根目录（<SDK>/custom）执行
export LOC_MQTT_HOST=mqtt.example.com LOC_MQTT_PORT=8883 \
       LOC_MQTT_USER=<mqtt-user> LOC_MQTT_PASS=<mqtt-pass> LOC_MQTT_CAFILE=/path/to/ca.crt LOC_SN=<SN>
tools/loc_cmd.sh raw '{"cmd":"urltest","url":"http://<server>:8088/fw/system_patch_0.0.X.bin"}'
tools/loc_cmd.sh ack     # 另开终端看 cmd/ack 回执（OTA 进度也在这里）
```

**④ 部署服务端/前端**（详见 `server/DEPLOY.md`）
```bash
rm -rf /tmp/ld && mkdir -p /tmp/ld
git archive HEAD | tar -x -C /tmp/ld                 # 在本仓库根目录执行：从 HEAD 构建，避开未提交 WIP
cd /tmp/ld/server && podman build --platform linux/amd64 -t <registry>/locsrv:<tag> .
cd /tmp/ld/web    && podman build --platform linux/amd64 -t <registry>/locsrv-web:<tag> .
podman push <registry>/locsrv:<tag> && podman push <registry>/locsrv-web:<tag>
ssh <ssh-host> 'cd <deploy-dir> && docker compose -f docker-compose.prod.yml --env-file .env.prod pull api ingest realtime web \
  && docker compose -f docker-compose.prod.yml --env-file .env.prod up -d api ingest realtime web'
# 无法 push 时：podman save → scp → 服务器 docker load → docker tag 成 ${REGISTRY}/locsrv:${TAG} → up -d --no-deps <svc>（见 §6）
```
（`<registry>` 例如 `docker.io/<your-dockerhub-user>`，与服务器 `.env.prod` 里的 `REGISTRY` 对应。）

**踩坑备忘**
- **差分基线规则（2026-07-08 实测）**：设备的 system 分区内容 = **最后一次差分包的 system_new**（FBFMake app 整包不动 system）；app 分区 = 当前运行版本的 user_app.bin。出 0.0.N+1 差分时：`system_old` 取最后一次差分所到版本的 zip（如 0.0.5→…→0.0.10 全量后，基线是 0.0.10 差分写入的 system），`user_app_old` 取当前版本 zip。**每次构建后先 `cp out/image/ML307C_APP.zip out/image/ML307C_APP-<ver>.zip` 归档**，否则基线丢失只能走全量。
- **差分包的 system_old/system_new 不能传同一份文件**：会生成设备拒收的包，`cm_ota_firmware_write` 第一块即失败（回执 `err:"write","at":0`）。即使 system 只差几个时间戳字节，也要用真实的新旧两份。
- 差分包**旧基线必须字节等于设备当前固件**（`APP_FW_BUILD` 时间戳会变，重编不等价）；全量包无此限制。
- 构建机内存小时（如 2G 内存的 podman/docker 虚拟机）**并行编 server+web 可能 OOM**（go-redis 编译被 kill）→ **串行编**。
- web 的 `pnpm build` 含 `eslint --max-warnings 0`，一条 warning 都会让镜像构建失败。
- 登记版本时的 URL 必须是设备能直接访问的完整 `http(s)://` 地址（不是内网/容器内地址）；不确定时先用 `urltest` 验证。
- 设备处于省电休眠（P1/P2）时，`POST /api/devices/{id}/commands` 除 `wake` 外的命令（含 `urltest`/`at`）会被服务端拒绝，先发 `{"cmd":"wake"}` 唤醒。
