# ML307C 定位平台 · 前端

Vite 8 + React 19 + TypeScript + **MUI v9（Material 3 主题）** + **MapLibre GL v5**（底图天地图，可选）。
经 Go 后端的 REST + WebSocket 通信（**不再直连 MQTT broker**）。后端见 [`../server`](../server)。

## 功能

- 登录 / JWT（access + 轮换 refresh，自动刷新）
- 实时地图（WebSocket 实时点 + 在线状态 + 找最近设备 + 高德导航深链）
- 轨迹回放（设备 + 时间范围 + 时间轴播放/拖动）
- 设备管理（DataGrid CRUD、下发配置、重启、布防/撤防）
- 用户管理（超管管全部、租户管理员管本租户；角色 superadmin/admin/operator/viewer）
- 租户管理（仅超管）

## 开发

```bash
pnpm install
pnpm dev        # http://localhost:5173 （已代理 /api、/ws 到后端 :8080）
pnpm build      # tsc -b && eslint . --max-warnings 0 && vite build  —— 零 warning 才过
pnpm lint
```

整套一键启动（含后端/DB/EMQX/Caddy）见 `../server/README.md`。

## 代码质量

ESLint 用 `typescript-eslint` 的 **strict-type-checked + stylistic-type-checked**，
TS 开启 `strict` + `noUncheckedIndexedAccess`。`pnpm build` 在任何 warning 下都会失败。

## 坐标系

设备上报 **WGS-84**，后端只存 WGS-84，API 支持 `?cs=gcj02|bd09` 边界转换。
构建时配置（放在 `web/.env.local`，该文件不入库）：

```bash
VITE_AMAP_KEY=<高德 JS API key>              # 高德底图/搜索；在高德控制台给 key 配域名白名单
VITE_AMAP_SECURITY_CODE=<高德安全密钥>        # 仅开发模式使用；生产由 Caddy 注入 $AMAP_JSCODE，不进前端
VITE_TIANDITU_KEY=<天地图 tk>                 # 可选
```

默认底图：无 key 时用 MapLibre demo tiles；设 `VITE_TIANDITU_KEY` 后用天地图
（CGCS2000 ≈ WGS-84，无 GCJ-02 偏移，直接画）。高德仅用于导航深链。
