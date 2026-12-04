# 部署流程（本机构建 → 推送 → 服务器拉取）

在本机构建镜像并推送到镜像仓库 `<registry>`，服务器只负责拉取并启动（**不在服务器上构建**）。生产编排文件为 `server/docker-compose.prod.yml`，所有部署相关的值放在服务器上的 `.env.prod`（不进仓库）。

## 0. 关键事实 / 约定

| 项 | 值 |
|---|---|
| 服务器 SSH | `<ssh-host>`（`~/.ssh/config` 里的别名，或 `<user>@<server>`） |
| 线上部署目录 | `<deploy-dir>`（例如 `/opt/locator`），内含 `docker-compose.prod.yml`、`.env.prod`、`Caddyfile`、`fw/` |
| compose 文件 | `docker-compose.prod.yml` + `--env-file .env.prod` |
| compose 项目名 | `ml307c-tracker`（compose 文件里 `name:` 指定，网络名因此为 `ml307c-tracker_internal`） |
| Web 访问 | `http://<server>:8088`（compose 默认映射 `8088:80`；宿主 80/443 空闲时可改映射，或在前面加一层 HTTPS 反代） |
| **推送**仓库 | `<registry>`，例如 `docker.io/<your-dockerhub-user>` 或自建私有仓库 |
| **拉取**仓库 | `.env.prod` 里的 `REGISTRY=`，通常与推送仓库相同；服务器若只能经镜像代理拉取，则填代理后的等价路径 |
| 基础镜像 mirror（可选） | `.env.prod` 里的 `MIRROR=`，db/redis 镜像从 `${MIRROR}/timescale/timescaledb-ha`、`${MIRROR}/library/redis` 拉取，不设则为 `docker.io` |
| 后端镜像 | `<registry>/locsrv`（一个二进制，`--mode api/ingest/realtime` 区分） |
| 前端镜像 | `<registry>/locsrv-web`（Caddy 静态托管 + 反代 api/ws + `/_AMapService` 注入高德安全密钥 + `/fw` 固件包托管） |
| 镜像架构 | 与服务器一致（常见为 **linux/amd64**）；在 arm64 机器（如 Apple Silicon Mac）上构建时加 `--platform linux/amd64` |
| MQTT broker | **外部已有的 broker**，与本栈通过 external docker 网络 `mqtt-broker_default` 互通（本栈不自带 broker） |

> 代码目录（相对仓库根）：后端 `server/`，前端 `web/`。

## 1. 一次性准备

### 1.1 本机构建环境（podman 或 docker）

下文命令以 **podman** 为例，换成 `docker` 同样适用（docker 需带 buildx 才支持 `--platform`）。

```bash
# a) macOS 上 podman 跑在 Linux VM 里，开机/重启后需要先启动一次
#    （未启动时所有 podman 命令报 rc=125 / connection refused）
podman machine start

# b) 登录镜像仓库（一次即可，凭证缓存在 ~/.config/containers/auth.json）
#    Docker Hub 建议用访问令牌（Access Token）作为密码，而不是账号密码
podman login docker.io -u <your-dockerhub-user>
```

校验：
```bash
podman login --get-login docker.io          # 应输出 <your-dockerhub-user>
podman pull -q docker.io/library/alpine:3.22 # 应成功（确认仓库可达）
```

### 1.2 服务器部署目录

服务器需安装 Docker 与 compose 插件（`docker compose`）。`docker-compose.prod.yml` 会把 `./Caddyfile` 和 `./fw` 挂进 web 容器，**首次 `up` 之前这两项必须已存在**（否则 docker 会把 `Caddyfile` 建成一个空目录，web 起不来）。

```bash
ssh <ssh-host> 'mkdir -p <deploy-dir>/fw'
scp server/docker-compose.prod.yml web/Caddyfile <ssh-host>:<deploy-dir>/
# 然后在服务器上创建 <deploy-dir>/.env.prod（变量清单见 §6），并 chmod 600 .env.prod
```

> `fw/` 用来放 OTA 固件包，放入后即可通过 `http://<server>:8088/fw/<file>` 下载（支持 HTTP Range），详见仓库根的 `OTA.md`。

### 1.3 外部 MQTT broker 网络

compose 里 `api`、`ingest` 加入了 external 网络 `mqtt-broker_default`，用它直接访问同机 broker 容器。该网络必须在 `up` 之前存在：

- 若 broker 用名为 `mqtt-broker` 的 compose 项目部署，它的默认网络就叫 `mqtt-broker_default`，无需额外操作。
- 否则手动创建并把 broker 容器接进去：
  ```bash
  docker network create mqtt-broker_default
  docker network connect mqtt-broker_default <broker-container>
  ```
- 也可以把 `docker-compose.prod.yml` 末尾 `networks.mqtt.name` 改成你自己 broker 所在的网络名。
- broker 不在本机 docker 里（例如独立主机或云 MQTT 服务）：去掉 `api`/`ingest` 的 `mqtt` 网络和 `networks.mqtt` 定义，`MQTT_URL` 直接写 broker 的外部地址即可。

后端连接 broker：`MQTT_URL=ssl://<broker-host>:8883`（`<broker-host>` 为 broker 在该网络上的容器名/别名；明文则用 `tcp://<broker-host>:1883`）。broker 用自签证书时二选一：`MQTT_TLS_INSECURE=true`（跳过校验，仅限内网），或 `MQTT_CA_FILE=<容器内 CA 路径>`（compose 模板没有挂载 CA 文件，需要自己给 api/ingest 加一个只读卷）。

**一机一密（可选）**：broker 使用 mosquitto-go-auth 的 http 后端时，把它指向 api 的 `/api/mqtt/auth`、`/api/mqtt/superuser`、`/api/mqtt/acl`（api 也在 `mqtt` 网络上，可用 `http://api:8080`；若该网络上有同名服务，改用容器名 `ml307c-tracker-api-1`）。设备用户名为 `SN|IMEI`，密码由 `DEVICE_SECRET` 派生，ACL 把每台设备限制在 `dev/ml307c_gc/<SN>/#`；`MQTT_USER`/`MQTT_PASS`（ingest 的服务账号）是超级用户。

## 2. 改前自检（本机）

```bash
# 后端
cd server && go build ./... && go vet ./... && gofmt -l internal   # gofmt 应无输出
# 前端（pnpm build 已包含 tsc -b 与 eslint --max-warnings 0）
cd web && pnpm install && pnpm build
```

## 3. 构建 + 推送镜像（本机）

只改了哪端就构哪端。先 `build`（`--platform linux/amd64` 交叉编译；后端 Dockerfile 的 Go 阶段用 `$BUILDPLATFORM` 原生编译再交叉，无需 QEMU），再 `push`。

> **建议从 HEAD 构建，避免把未提交的 WIP 打进生产镜像**：`build` 打包的是工作区，若有别的未提交改动会一起进镜像。用 `git archive HEAD` 导出干净副本再构：
> ```bash
> rm -rf /tmp/locsrv-deploy && mkdir -p /tmp/locsrv-deploy
> git -C <repo-root> archive HEAD | tar -x -C /tmp/locsrv-deploy
> ```
> 然后在 `/tmp/locsrv-deploy/{server,web}` 里构建。若确认工作区就是要发布的状态，也可直接在 `server/`、`web/` 就地构建。

```bash
REG=<registry>   # 例如 docker.io/<your-dockerhub-user>
TAG=latest       # 也可用版本号（如 1.0.0），须与服务器 .env.prod 里的 TAG 一致

# 后端 locsrv（改了 Go 代码 / 迁移时）
cd /tmp/locsrv-deploy/server   # 或就地 server/
podman build --platform linux/amd64 -t $REG/locsrv:$TAG .
podman push $REG/locsrv:$TAG
# 可选核对架构：
podman image inspect $REG/locsrv:$TAG --format '{{.Architecture}} {{.Os}}'   # amd64 linux

# 前端 locsrv-web（改了 web 代码 / Caddyfile 时）
cd /tmp/locsrv-deploy/web      # 或就地 web/
pnpm install && pnpm build     # Dockerfile.web 直接拷贝本机构好的 dist/
podman build --platform linux/amd64 -f Dockerfile.web -t $REG/locsrv-web:$TAG .
podman push $REG/locsrv-web:$TAG
```

> 前端也可以用 `web/Dockerfile`（在容器内完成 pnpm 构建，本机无需 Node），但它的 node 阶段没有用 `$BUILDPLATFORM`，跨架构构建时会走 QEMU 模拟，明显更慢。
>
> 后端版本号在 `server/internal/version/version.go`，发布前按需递增；线上可用 `GET /api/version` 核对（见 §5）。

### 3.1 无法推送/拉取仓库时（直接传镜像）

本机推不上仓库、或服务器拉不到时，可以把镜像直接传到服务器加载，然后跳过 §4 的 `pull`：

```bash
podman save $REG/locsrv:$TAG | gzip | ssh <ssh-host> 'gunzip | docker load'
# 服务器上镜像名须与 compose 期望的 ${REGISTRY}/locsrv:${TAG} 一致，不一致就先 docker tag 一下
ssh <ssh-host> 'cd <deploy-dir> && \
  docker compose -f docker-compose.prod.yml --env-file .env.prod up -d --no-deps api ingest realtime'
```

## 4. 线上拉取 + 重启（服务器）

`pull` 从 `REGISTRY` 拉取；只重启改动到的服务即可。

```bash
ssh <ssh-host> 'cd <deploy-dir> && \
  docker compose -f docker-compose.prod.yml --env-file .env.prod pull api ingest realtime web && \
  docker compose -f docker-compose.prod.yml --env-file .env.prod up -d api ingest realtime web'
```

首次部署直接 `up -d`（不带服务名），db/redis 会一起拉起；api/ingest/realtime 会等 db 健康检查通过后再启动。

按需精简服务名，例如：
- 只改前端：`pull web` / `up -d web`
- 只改后端：`pull api ingest realtime` / `up -d api ingest realtime`

**数据库迁移**：api 启动时自动执行（`AUTO_MIGRATE` 默认 `true`，goose 内嵌迁移在 `server/internal/store/migrations/`）。新增迁移文件 → 重新构建 locsrv → 重启 api 即自动应用。也可以设 `AUTO_MIGRATE=false`，改为手动执行 `docker compose -f docker-compose.prod.yml --env-file .env.prod run --rm api --mode migrate`。确认：
```bash
ssh <ssh-host> "cd <deploy-dir> && docker compose -f docker-compose.prod.yml --env-file .env.prod logs api --tail 30 | grep -i goose"
```

## 5. 验证 / 健康检查

```bash
curl -s -o /dev/null -w "web=%{http_code}\n" http://<server>:8088/              # 期望 200
curl -s -o /dev/null -w "api=%{http_code}\n" http://<server>:8088/api/auth/me   # 期望 401（鉴权正常=路由在）
curl -s http://<server>:8088/api/version                                        # {"version":"x.y.z"}，核对后端版本
ssh <ssh-host> "cd <deploy-dir> && docker compose -f docker-compose.prod.yml --env-file .env.prod ps"
```

- `db` 在 compose 里有健康检查（`pg_isready`），`ps` 里应显示 `healthy`。
- `api`、`realtime` 在容器内 `:8080` 提供 `/healthz`（不经 Caddy 对外暴露），可在服务器上检查：
  ```bash
  docker compose -f docker-compose.prod.yml --env-file .env.prod exec api \
    sh -c 'wget -qO /dev/null http://127.0.0.1:8080/healthz && echo ok'
  ```
- `ingest` 没有 HTTP 端口，看日志确认已连上 broker：`docker compose ... logs ingest --tail 50`。

## 6. 配置 / 密钥（服务器 `.env.prod`，chmod 600）

`.env.prod` 同时用于 compose 变量插值（`--env-file`）和后端容器环境变量（api/ingest/realtime 的 `env_file: .env.prod`）。可以从 `server/.env.example` 复制后修改，**示例里的默认密码/密钥都必须替换**。改了配置后需 `up -d` 重新创建对应服务。

compose 插值用：
- `REGISTRY`（如 `docker.io/<your-dockerhub-user>`）、`TAG`
- `MIRROR`（可选，基础镜像仓库前缀，默认 `docker.io`）
- `DB_PASSWORD`（db 初始化密码，须与 `DATABASE_URL` 里的密码一致）
- `AMAP_JSCODE`（高德 JS API 安全密钥，由 Caddy 在反代时注入，不进前端产物）

后端用（括号内为默认值或说明）：
- 存储：`DATABASE_URL`（形如 `postgres://locator:<db-password>@db:5432/locator?sslmode=disable`）、`REDIS_URL`（`redis://redis:6379/0`）、`AUTO_MIGRATE`（`true`）
- 鉴权：`JWT_SECRET`（**必填**，api/realtime 缺失时拒绝启动）、`SUPERADMIN_EMAIL` / `SUPERADMIN_PASSWORD`（api 首次启动时创建超管）、`ACCESS_TTL`、`REFRESH_TTL`、`LOGIN_MAX_FAILS`、`LOGIN_LOCK_WINDOW`
- `API_KEY`（脚本/自动化专用固定密钥：请求带 `X-API-Key: <key>` 头即获超管权限，绕过登录与 token 过期；须 ≥32 字符，留空禁用。审计日志中 actor 为空）
- MQTT：`MQTT_URL`（见 §1.3）、`MQTT_USER` / `MQTT_PASS`（ingest 服务账号）、`MQTT_CLIENT_ID`、`MQTT_TLS_INSECURE`、`MQTT_CA_FILE`、`TOPIC_BASE`（`dev/ml307c_gc`，须与固件 `LOC_TOPIC_BASE` 一致）
- 一机一密：`DEVICE_SECRET`（派生设备密码的共享私钥，须与固件 `LOC_DEVICE_SECRET` 一致）、`MQTT_AUTH_TOKEN`（broker 调 `/api/mqtt/*` 时须带的 `X-Auth-Token`，留空不校验）
- Web：`CORS_ORIGINS`（逗号分隔，生产环境填实际访问地址）、`APP_BASE_URL`（邮件中重置密码/邀请链接的前缀）
- 高德 Web 服务：`AMAP_WS_KEY` / `AMAP_WS_PRIVATE_KEY`（基站/WiFi 定位 + 轨迹纠偏 + 地点搜索，服务端签名；留空则禁用 LBS 兜底）
- 邮件（可选，`SMTP_HOST` 留空即禁用）：`SMTP_HOST`、`SMTP_PORT`（`587`）、`SMTP_USER`、`SMTP_PASS`、`SMTP_FROM`
- Web Push（可选）：`VAPID_PUBLIC_KEY`、`VAPID_PRIVATE_KEY`、`VAPID_SUBJECT`
- 设备监测：`LOW_BATTERY_PCT`（`20`）、`OFFLINE_AFTER`（`15m`）、`COMMAND_TIMEOUT`（`2m`）
- `HTTP_ADDR`（`:8080`，Caddyfile 反代写死了 8080，不要改）

> `/api/*` 整体经 web 容器（Caddy）对外暴露，`/api/mqtt/*` 也在其中。启用一机一密时建议设置 `MQTT_AUTH_TOKEN`，或在 Caddyfile 里屏蔽外部对 `/api/mqtt/*` 的访问。

**设备固件侧对应配置**（仓库里只有模板，实际值只放本地、不提交）：
- `custom_main/inc/loc_secrets.h`（由 `loc_secrets.example.h` 复制）：`LOC_MQTT_HOST` / `LOC_MQTT_PORT` 指向 broker 的对外地址（如 `mqtt.example.com:8883`）；`LOC_USE_DERIVED_CRED=1` 时启用一机一密，`LOC_DEVICE_SECRET` 必须等于服务端 `DEVICE_SECRET`，否则用共享账号 `LOC_MQTT_USERNAME` / `LOC_MQTT_PASSWORD`。
- broker CA 证书：`python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h`。
- 固件版本：在 SDK 根目录 `scons app_ver=X.Y.Z`。
- 调试下行命令：`tools/loc_cmd.sh`，连接参数用环境变量 `LOC_MQTT_HOST`、`LOC_MQTT_PORT`、`LOC_MQTT_USER`、`LOC_MQTT_PASS`、`LOC_MQTT_CAFILE` 设置，设备 SN 用 `LOC_SN`。

## 7. 常见坑

- **构建架构要与服务器一致**：在 arm64 机器上构建不带 `--platform linux/amd64` 会产出 arm64 镜像，x86 服务器拉下来跑不了。
- **先 `podman machine start`**（macOS）：VM 没起时所有 podman 命令报 `rc=125 / connection refused`（不是网络问题）。
- **仓库权限**：仓库是 private 时，服务器要先 `docker login <registry>`（经镜像代理拉取时，代理也要有拉取权限）；否则 `pull` 报无权限。
- **`MIRROR` 必须按完整路径代理 Docker Hub**：compose 用的是 `${MIRROR}/library/redis`、`${MIRROR}/timescale/timescaledb-ha` 这种带命名空间的路径；也可以不设 `MIRROR`，改用 docker daemon 的 `registry-mirrors` 配置。注意 `MIRROR` 只影响 compose 里的 db/redis，Dockerfile 里的基础镜像（golang/alpine/node/caddy）在本机构建时拉取。
- **不在服务器构建**：服务器只 `pull` + `up -d`。
- **首次 `up` 前**：`Caddyfile`、`fw/` 要已放进部署目录（§1.2），external 网络 `mqtt-broker_default` 要已存在（§1.3，否则报 `network ... declared as external, but could not be found`）。
- 改了 `docker-compose.prod.yml` 本身：`scp server/docker-compose.prod.yml <ssh-host>:<deploy-dir>/` 再 `up -d`。
- 改了 `web/Caddyfile`：它被挂载进 web 容器（覆盖镜像里那份），所以要同步 `scp web/Caddyfile <ssh-host>:<deploy-dir>/`，再 `docker compose ... restart web`（文件内容变化不会触发 `up -d` 重建）。
- compose 给每个服务设了 `mem_limit`，按小内存主机调的；机器更大或数据量上来后按需放宽（尤其 db）。
- 临时给本机调试开放数据库（不要长期暴露公网）：用 socat 容器转发，只绑定到服务器本地回环，再经 SSH 隧道访问：
  ```bash
  docker run -d --name db-temp-proxy --network ml307c-tracker_internal -p 127.0.0.1:15432:5432 \
    docker.io/alpine/socat tcp-listen:5432,fork,reuseaddr tcp-connect:db:5432
  ssh -N -L 15432:127.0.0.1:15432 <ssh-host>   # 本机连 127.0.0.1:15432
  ```
  用完 `docker rm -f db-temp-proxy`。
