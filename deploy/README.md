# CompuPlatform 部署说明（Docker Compose）

一个容器同时提供 JSON API、SSE 与 React 静态页，浏览器访问 `http://localhost:8080`。
数据保存在命名卷 `compu-data`（容器内 `/data/platform.db`），进程以非 root 用户（uid/gid `10001`）运行。

## 前置条件

- Docker 24+
- Docker Compose v2（`docker compose version` 可正常输出）

## 快速开始

```bash
cd deploy
cp .env.example .env
# 编辑 .env：首次注册管理员前设置 ADMIN_INVITE_CODE
docker compose up --build -d
```

打开 <http://localhost:8080>。

验证：

```bash
docker compose ps
curl -s localhost:8080/api/healthz
# 预期：{"status":"ok"}
```

## 常用命令

以下命令都在 `deploy/` 目录执行：

| 操作 | 命令 |
|---|---|
| 启动/重建 | `docker compose up --build -d` |
| 查看状态 | `docker compose ps` |
| 查看日志 | `docker compose logs -f app` |
| 重启应用 | `docker compose restart app` |
| 停止（保留数据） | `docker compose down` |
| 停止并删除数据 | `docker compose down -v` |

> `docker compose down -v` 会删除 `compu-data` 卷，所有用户、任务与会话都会丢失。

也可以从仓库根目录执行：

```bash
docker compose -f deploy/docker-compose.yml up --build -d
docker compose -f deploy/docker-compose.yml down
```

## 环境变量

Compose 会自动读取 `deploy/.env` 做变量插值；Shell 中已导出的同名变量优先于 `.env`。
仓库根目录的 `.env.example` 是给本地 `go run` 用的，Compose **不会**读取它。

| 变量 | 默认值 | 说明 |
|---|---|---|
| `BIND_ADDR` | `127.0.0.1` | 宿主机监听地址；改为 `0.0.0.0` 才允许局域网访问 |
| `HOST_PORT` | `8080` | 宿主机端口；容器内端口固定为 8080 |
| `PORT` | `8080` | 容器内固定值，仅供 `docker run --env-file` 使用；不要修改 |
| `DB_PATH` | `/data/platform.db` | 容器内固定值，必须在 `/data` 卷内；Compose 已硬编码 |
| `GPU_NODES` | `node-a:4,node-b:2` | 节点配置，格式 `name:gpu_count`，逗号分隔 |
| `ADMIN_INVITE_CODE` | 空 | 管理员邀请码；为空时注册用户一律为 `USER` |
| `COOKIE_SECURE` | `false` | 通过 HTTPS 访问时设为 `true` |
| `SESSION_TTL` | `168h` | 会话绝对有效期（Go duration） |
| `BCRYPT_COST` | `12` | bcrypt 成本，测试可用 `4` |
| `PUBLIC_ORIGIN` | 空 | 反向代理/跨源部署时填完整 Origin；同源访问留空 |
| `TRUSTED_PROXIES` | 空 | 可信代理网段（逗号分隔 CIDR）；只有来自这些地址的请求才读取 `X-Forwarded-For` |
| `LOG_FORMAT` | `json` | 日志格式：`json` 或 `text` |
| `METRICS_ADDR` | 空 | Prometheus 指标监听地址；空 = 关闭。容器内可设 `:9090` |
| `SMTP_HOST` | 空 | 空 = 关闭邮件；`log` = 写入服务端日志；其他 = SMTP 主机 |
| `SMTP_PORT` | `587` | SMTP 端口；587 通常 STARTTLS，465 通常隐式 TLS |
| `SMTP_TLS` | `auto` | `auto` / `starttls` / `implicit` / `none`；`auto` 时 465 用 implicit，其他端口用 starttls |
| `SMTP_USERNAME` | 空 | SMTP 用户名；留空则不认证 |
| `SMTP_PASSWORD` | 空 | SMTP 密码；Gmail/企业邮箱通常用应用专用密码 |
| `SMTP_FROM` | 空 | 发件人地址；真实 SMTP 必填，空则跳过并记日志 |

首次注册管理员：在 `.env` 设置 `ADMIN_INVITE_CODE`，启动后注册时填写该邀请码；注册完成后可留空并重启。

## 邮件通知

默认 `SMTP_HOST` 为空，不发送邮件。演示时可设置：

```dotenv
SMTP_HOST=log
```

`log` 模式把邮件内容写入服务端日志，便于演示而无需真实 SMTP。

真实 SMTP 需配置 `SMTP_HOST`、`SMTP_PORT`、`SMTP_TLS`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`。
`SMTP_TLS=auto` 会按端口选择：465 用隐式 TLS，其他端口要求 STARTTLS。
用户在顶栏“账户”里设置自己的邮箱并开启邮件通知；邮件只发给任务创建者本人。
管理员可通过“管理”按钮只读查看所有人的邮箱。
发送失败只记日志，不影响任务与 API 响应；修改 `.env` 后需 `docker compose up -d --force-recreate app`。

## 日志与指标

- 默认输出 JSON 结构化日志；本地想看可读文本时设 `LOG_FORMAT=text`。
- 每个响应带 `X-Request-ID`；访问日志包含 `request_id/method/route/status/latency_ms/user_id/client_ip`，4xx/5xx 还带 `error_code`。
- 指标默认关闭。需要在容器内开启时：

```dotenv
METRICS_ADDR=:9090
```

```bash
docker compose up -d --force-recreate app
docker compose exec app wget -qO- http://127.0.0.1:9090/metrics | head
```

同 compose 网络的 Prometheus 可直接抓取 `app:9090`。若要从宿主机抓取，在 compose override 中只把端口发布到环回：`127.0.0.1:9090:9090`，不要把指标端口暴露到公网。

指标包括：HTTP 请求数/耗时/并发、提交/完成/取消/失败任务数、队列深度、运行任务数、GPU 已用/总量、调度耗时、邮件入队/发送/丢弃、SSE 连接数。

## 数据持久化与备份

- 数据库：`/data/platform.db`，WAL 模式会同时生成 `platform.db-wal` / `platform.db-shm`。
- `docker compose down` 保留命名卷；`down -v` 删除。
- 备份（先停应用，避免复制到写入中的 WAL）：

```bash
docker compose stop app
docker compose cp app:/data/platform.db ./platform.db.backup
docker compose start app
```

- 恢复（把备份写回卷并修正属主）：

```bash
docker run --rm -u 0 --entrypoint sh \
  -v compu-platform_compu-data:/data \
  -v "$PWD":/backup \
  compu-platform:local \
  -c 'cp /backup/platform.db /data/platform.db && chown 10001:10001 /data/platform.db && chmod 0600 /data/platform.db'
```

卷名可用 `docker volume ls | grep compu-platform` 确认。

## 手动构建与运行（不使用 Compose）

```bash
docker build -f deploy/Dockerfile -t compu-platform:local .
docker run --rm -p 127.0.0.1:8080:8080 \
  --env-file deploy/.env \
  -v compu-data:/data \
  compu-platform:local
```

`deploy/.env.example` 已包含容器内正确的 `PORT` 与 `DB_PATH`，可直接作为 `--env-file` 模板。
`HEALTHCHECK` 定义在 Compose 中；单独 `docker run` 时请自行检查 `/api/healthz`。

## 非 root 与卷权限

- 运行时用户为 `app`（uid/gid `10001`），`/data` 权限为 `0700`。
- 命名卷首次创建时，Docker 会从镜像复制 `/data` 的属主；正常启动即可写入。
- 如果使用旧的 root 卷，修正属主：

```bash
docker run --rm -u 0 --entrypoint chown \
  -v compu-platform_compu-data:/data \
  compu-platform:local -R 10001:10001 /data
docker run --rm -u 0 --entrypoint chmod \
  -v compu-platform_compu-data:/data \
  compu-platform:local 0700 /data
```

- 不推荐用宿主目录 bind mount 跑 SQLite/WAL；如必须使用，先执行 `sudo chown -R 10001:10001 ./data`。

## 安全说明

- 镜像中不含任何 `.env` 文件：Dockerfile 只复制源码与构建产物，`.dockerignore` 排除 `.env` / `.env.local` / `.env.*`。
- 默认只监听 `127.0.0.1`，不直接暴露到局域网。
- Compose 启用 `no-new-privileges`，进程非 root。
- 生产环境应置于 HTTPS 反向代理后，并设置 `COOKIE_SECURE=true` 与 `PUBLIC_ORIGIN`。

## 排障

| 现象 | 处理 |
|---|---|
| 端口被占用 | 修改 `.env` 的 `HOST_PORT`，重新 `up -d` |
| `docker compose` 报 unknown command | 安装 Compose v2 插件；Homebrew 可把 `docker-compose` 链接到 `~/.docker/cli-plugins/` |
| healthcheck 一直 unhealthy | `docker compose logs app`；检查 `/data` 权限与数据库错误 |
| 首页 404 或空白 | 前端构建失败或 `web/dist` 未进入镜像；`docker compose build --no-cache app` 后重试 |
| 重启后数据丢失 | 确认使用命名卷而非 `down -v`；不要覆盖 `DB_PATH` |
| Apple Silicon 构建 | 本机默认构建 arm64；跨架构部署用 `docker buildx build --platform linux/amd64 ...` |

## 验收脚本

```bash
cd deploy
./smoke-test.sh
```

脚本使用独立 Compose 项目 `compu-platform-smoke` 和宿主机端口 `18080`，不会动你正在运行的 `compu-platform` 栈；
退出时自动 `down -v` 清理。需要保留容器时设置 `KEEP=1`。

## 与任务卡的差异

- T8 任务卡把 compose 命令写在仓库根目录；由于文件所有权只允许 `deploy/**` 与 `.dockerignore`，
  compose 文件放在 `deploy/`，执行时需 `cd deploy`（或使用 `-f deploy/docker-compose.yml`）。
- 任务卡提到 `docs/deploy.md`，但 `docs/` 不在本任务所有权内；部署文档统一放在本文件，
  由后续 T9b 在根 README 中链接。
