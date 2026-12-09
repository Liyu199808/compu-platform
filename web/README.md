# CompuPlatform Web

Vite + React + TypeScript 前端。当前实现登录/注册、会话保持与应用壳（T3）；仪表盘由 T5 接入。

## 开发

```bash
pnpm install
VITE_API_PORT=8080 pnpm dev     # 默认 http://localhost:5173
```

`vite.config.ts` 把 `/api` 代理到 `VITE_API_PORT`（默认 8080）。端口可用环境变量或
`web/.env.local`（已 gitignore）覆盖：

```bash
VITE_DEV_PORT=5173
VITE_API_PORT=8080
```

## 构建

```bash
pnpm build      # tsc -b && vite build，产物在 web/dist
```

## 测试

```bash
pnpm test       # Vitest：src/lib 下的纯函数
pnpm e2e        # Playwright 主链路；先 pnpm exec playwright install chromium
```

`pnpm e2e` 会先构建前端，再用独立临时库启动 Go 服务（默认端口 18080），跑一条
「注册 → 提交任务 → 自动完成 → 节点弹窗」链路；不进入 CI 门禁。

构建后由 Go 服务在仓库根目录启动时托管 `web/dist`（`internal/api/router.go`），资源路径为
绝对 `/assets/...`，因此不要修改 Vite 的 `base`。

## 联调注意（CSRF / Origin）

浏览器直连 Vite 时发出的 `Origin` 是 `http://localhost:<VITE_DEV_PORT>`，代理只改写 `Host`，
不改 `Origin`。因此后端必须设置：

```bash
PUBLIC_ORIGIN=http://localhost:5173   # 与 VITE_DEV_PORT 完全一致，无尾斜杠
COOKIE_SECURE=false                   # 本地 http 下必须关掉
```

并用 `localhost`（不是 `127.0.0.1`）打开页面，否则 Origin 对不上会得到
`403 INVALID_ORIGIN`。生产环境由同一 Go 服务托管静态文件，Origin 与 Host 同源，无需设置
`PUBLIC_ORIGIN`。

手工验收清单见根目录 `docs/manual-test.md`。
