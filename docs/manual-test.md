# 手工验收清单

前端无自动化测试（TASKS §4.1），以本清单替代。各任务追加自己的小节，T9b 汇总整理。

## T3 · 前端骨架与登录注册

### 前置条件

- 后端 T1 已合并（未合并时先执行第 1、2、3、13、14 项；登录/注册接口返回 404）。
- 后端（在仓库根目录）：

  ```bash
  PORT=8080 DB_PATH=data/dev-t3.db COOKIE_SECURE=false \
  PUBLIC_ORIGIN=http://localhost:5173 ADMIN_INVITE_CODE=dev-invite \
  go run ./cmd/server
  ```

- 前端：

  ```bash
  cd web && pnpm install
  VITE_API_PORT=8080 VITE_DEV_PORT=5173 pnpm dev
  ```

- 浏览器打开 `http://localhost:5173`（不要用 `127.0.0.1`，否则 Origin 与
  `PUBLIC_ORIGIN` 不一致，写请求会 403）。

### 清单

1. `pnpm install && pnpm build` 通过，零 TS 错误；`web/dist/index.html` 与
   `web/dist/assets/*` 存在。
2. 后端未启动时打开页面：停留在登录页，启动探测失败有网络错误 Toast，无未捕获异常。
3. 未登录打开任意路径：显示登录/注册切换卡片，不出现应用壳。
4. 注册表单前端校验：
   - 用户名 `ab`（过短）、`a-b`（非法字符）、33 字符 → 内联错误，且不发出请求；
   - 密码 7 字节 / 73 字节 → 内联错误；中文多字节密码超过 72 字节同样被拒；
   - 邮箱填 `not-an-email` → 内联错误；留空可通过。
5. 注册成功：自动登录并进入应用壳，顶栏显示用户名与“普通用户”徽章，主区显示仪表盘占位。
6. 刷新页面：仍保持登录（`GET /api/auth/me` 生效）。
7. 重复用户名注册 → 后端 `USERNAME_TAKEN` 的 message 显示在用户名输入框下方。
8. 错误邀请码 → `INVALID_INVITE_CODE` 的 message 显示在邀请码输入框下方；
   正确邀请码（`dev-invite`）→ 顶栏徽章为“管理员”。
9. 错误密码登录 → 密码框下方显示统一提示“用户名或密码错误”，不会触发“会话过期”Toast，
   也不会循环登出。
10. 登出 → 回到登录页；刷新后仍为未登录。
11. 会话失效：登录后在数据库删除该 session（或清掉 `cp_session` cookie）再触发任意业务请求，
    前端收到 401 后回到登录页并提示“登录已过期，请重新登录”。
12. 连续快速提交（双击/连按 Enter）只产生一次请求；请求期间按钮 loading、输入框禁用。
13. 键盘操作：Tab 可达所有控件，Enter 可提交，焦点环可见；错误 Toast 由屏幕阅读器播报。
14. 窄屏 375px 与深色模式：布局不横向滚动，文字对比度可读。
15. 生产形态：`pnpm build` 后在仓库根目录启动 Go 服务，打开 `http://localhost:8080`，
    静态资源加载正常，登录/注册/登出可用（同源，无需 `PUBLIC_ORIGIN`）。
