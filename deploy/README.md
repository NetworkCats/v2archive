# 通用 Docker 部署

以下命令在仓库根目录执行，使用 Docker Compose 插件（`docker compose`）。开发和通用生产共用根目录的 `.env`，开发模式由所选 Compose 文件决定。两者使用不同的项目名、端口和 SQLite 数据卷，可同时运行。不要用同一个 `-p` 或 `COMPOSE_PROJECT_NAME` 覆盖项目名。

| 用途 | 配置 | 默认地址 | 数据卷 |
| --- | --- | --- | --- |
| 开发 | compose.dev.yaml | http://127.0.0.1:8081 | v2archive-dev_cache |
| 通用生产 | compose.prod.yaml | http://127.0.0.1:8080 | v2archive-prod_cache |
| Cloudflare 专用源站 | [独立部署说明](production/README.md) | https://你的域名 | v2archive-origin_cache |

三个入口通过 `extends` 引用 [container.yaml](container.yaml)，共用数据挂载、容器权限、停机宽限期和健康检查。该文件无需单独运行。Cloudflare 源站固定占用宿主机的 `127.0.0.1:8080`，与通用生产同机运行时需修改通用生产的 `PORT`。

## 配置 V2EX 账户

开发和生产环境都只通过已登录的 V2EX 账户抓取帖子和回复。**启动前必须配置 `SOLANA_PRIVATE_KEY`**。

通用部署在仓库根目录准备配置文件，再填写私钥。Cloudflare 源站使用独立的 [deploy/production/.env](production/README.md#首次部署)。直接运行 Go 程序时请设置同名环境变量，程序不会自动读取 `.env`。

```sh
cp -n .env.example .env
chmod 600 .env
```

请确认账户能访问「水深火热」，并使用已绑定该账户的专用空钱包。支持 Base58 私钥或单行 JSON 字节数组（32 字节种子或 64 字节密钥对）。私钥只用于在应用所在主机签署登录消息。妥善保护 `.env`、容器环境和数据卷。登录 Cookie 保存在数据库旁的 `<DB_PATH>.cookies` 文件，权限为 `0600`。重启时复用有效会话，过期后会尝试登出并重新登录。

缺少私钥或私钥格式无效时，应用会拒绝启动。应用启动后在后台尝试登录，登录失败时仍可查看有效缓存。下次需要访问 V2EX 时会重试登录。

## 按页读取和缓存

`V2EX_CONCURRENCY` 控制每个实例读取 V2EX 帖子和列表的并发数，默认 4，范围 1 至 16。相同页面的并发读取共享一次请求。登录、登出和会话重建在实例内独占会话。遇到 HTTP 429 时，实例内的 V2EX 请求共享冷却时间，优先遵守 `Retry-After`。排队和回源共用 40 秒的超时时间。

SQLite 缓存正文和已访问的回复页。帖子按页缓存，时长取决于发帖时间，详见 [`topicTTL`](../internal/archive/save.go)。帖子刷新失败时优先显示已有内容。列表每页最多缓存 10 分钟，过期后回源失败不会返回旧列表。HTML 和接口响应不进入共享缓存，带版本号的静态资源可缓存一年。

帖子页按访客视图展示，保留点击数、赞同票数和回复感谢数，隐藏主题收藏人数、主题感谢人数和登录后的操作栏。楼中楼默认开启，优先使用原生回复关系，旧帖由服务器推断。可在阅读设置中关闭楼中楼。

## 开发

```sh
docker compose -f compose.dev.yaml up -d --build
```

开发配置使用 Turnstile 测试密钥，关闭访客操作限速，仍需登录 V2EX 并遵守上游冷却时间。只在本地使用。端口由 `DEV_PORT` 控制。

## 通用生产

通用生产和 Cloudflare 源站都需要同时填写 `TURNSTILE_SITE_KEY` 和 `TURNSTILE_SECRET_KEY` 才会启用 Turnstile。只填一项会导致启动失败。两项留空时验证关闭，访客限速仍生效。公开部署建议启用验证，私有实例请在反代层限制访问。

启用后，搜索和需要回源的帖子或列表会检查验证状态。验证状态按 IP 保留，最长 30 分钟。有效缓存可以直接读取，因此需要限制读者范围时仍应单独配置访问认证。

`PORT` 控制宿主机的回环端口，默认 8080。先检查配置，再构建并启动。

```sh
docker compose -f compose.prod.yaml config -q
docker compose -f compose.prod.yaml up -d --build
docker compose -f compose.prod.yaml ps
```

生产配置固定关闭开发模式。`config -q` 只检查 Compose 配置，不校验钱包格式。省略 `-q` 会输出包含私钥的完整配置。

### 宿主机 Nginx 反代

1. 将 [nginx.conf](nginx.conf) 放入 Nginx 的 `http` 上下文，修改域名、上游端口并配置 HTTPS。示例假设访客直连 Nginx。它覆盖外部传入的 IP 头，不依赖 Cloudflare。
2. 仅信任应用实际看到的反代地址。Linux 上宿主机反代通过发布端口连接容器时，通常是下方命令输出的网桥网关。核实后在 `.env` 设置 `TRUSTED_PROXY=网关地址/32`，IPv6 使用 `/128`。网络重建后请复核。若留空，经过同一代理的访客会共享限额和 Turnstile 验证状态。不要信任整个网桥或公网。
3. 再次执行生产启动命令应用配置，运行 `nginx -t` 检查通过后再重载 Nginx。用两个不同的公网 IP 验证限额和验证状态相互独立。

```sh
docker inspect --format '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' \
  "$(docker compose -f compose.prod.yaml ps -q v2archive)"
```

## 启动验收

1. 用对应的 Compose 文件运行 `ps`，等待应用显示 `healthy`。健康检查只访问首页，无法确认 V2EX 登录是否成功。
2. 用浏览器打开 `/go/flamewar`，按提示完成验证，确认能读取未缓存的列表和帖子。如果只看到首页或旧缓存，检查应用日志中是否出现 `V2EX sign-in failed`，并核实钱包绑定、账户权限和到 `edge.v2ex.com` 的 HTTPS 连接。

## 维护

首次启动时，应用会自动创建 SQLite 数据库。更新代码或配置后，重新执行启动命令即可。

将启动命令的 `up -d --build` 替换成 `logs -f` 查看日志，或替换成 `down` 停止并保留卷。`down -v` 会删除数据卷中的缓存和登录 Cookie。
