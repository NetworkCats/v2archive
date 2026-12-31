# Cloudflare 生产源站

Ansible 通过 SSH 密钥部署到 Debian。Nginx 和应用各自运行在 Docker 容器内，共用宿主机的 host 网络。公网只开放受防火墙保护的 HTTPS 回源端口。应用仅监听 `127.0.0.1:8080`，仅信任来自 `127.0.0.1/32` 的 `X-Real-IP`。宿主机及共享其网络的进程必须可信。

部署前，必须在控制机的 `deploy/production/.env` 配置 `SOLANA_PRIVATE_KEY`。应用使用已登录的账户按需读取网页。请按[配置 V2EX 账户](../README.md#配置-v2ex-账户)准备已绑定账户的专用空钱包。

## 先配置防火墙和 Cloudflare

- 在宿主机的 IPv4 和 IPv6 INPUT 链限制 TCP 443，仅放行 Cloudflare 回源网段。自行维护 [Cloudflare 地址列表](https://www.cloudflare.com/ips/)。若不用 IPv6 回源，则阻止 IPv6 公网访问 443。保留已建立连接的回包和 IPv6 正常运行所需的 ICMPv6。确认防火墙规则覆盖所有公网接口和地址。
- 不要为 443 或 8080 添加其他 Docker 发布端口、DNAT 或可绕过限制的代理。此配置没有 Docker 端口映射。host 网络与宿主机共用网络命名空间，入站请求走 INPUT。详见 [Docker 防火墙说明](https://docs.docker.com/engine/network/packet-filtering-firewalls/)。
- 启用 Cloudflare 代理，配置 Full (strict)，在边缘强制 HTTPS。保留 [CF-Connecting-IP](https://developers.cloudflare.com/fundamentals/reference/http-headers/#cf-connecting-ip)，关闭 Pseudo IPv4 的 Overwrite Headers，避免同域 Worker 修改访客地址。只缓存带版本号的静态资源，HTML 和接口响应遵循源站的 `private, no-store`。
- Nginx 在该虚拟主机上信任所有**已通过防火墙**的连接。仅靠头部格式校验无法识别伪造的合法 IP。网段限制也无法区分 Cloudflare 客户，可增加[专属客户端证书的回源认证](https://developers.cloudflare.com/ssl/origin-configuration/authenticated-origin-pull/)来限制到自己的站点。不要在其他可直连的虚拟主机上复用此信任配置。

## 首次部署

在控制机安装 `ansible-core`（使用 2.22 测试）和 tar。仅使用内置模块。目标机需运行 Debian 和 systemd，具备 Python 3、SSH 公钥登录及 root 权限或 sudo。首次连接请通过可信渠道核实 SSH 主机指纹并加入 known_hosts。SSH 私钥始终留在控制机，有口令的密钥可先使用 ssh-add 加载。

1. 按上文配置源站防火墙和 Cloudflare。
2. 确认端口 443 和 127.0.0.1:8080 未被其他服务占用。脚本不会停止无关服务。首次运行时请确保 `/opt/v2archive` 尚不存在，脚本会创建并独占该目录。仅在使用源码构建且构建文件发生变化时，脚本会替换其中的 `cmd` 和 `internal` 目录。
3. 在控制机从仓库根目录执行以下命令。

```sh
cd deploy/production
umask 077
cp -n ansible/inventory.example.yml ansible/inventory.yml
cp -n ../../.env.example .env
mkdir -p ssl
```

4. 在 `ansible/inventory.yml` 中填写可通过 SSH 直连的源站地址、端口、用户和 SSH 私钥路径。`origin_domain` 填写小写站点域名，不含协议、端口或路径。将对应域名的源站证书链和私钥分别保存为 `ssl/origin.pem` 和 `ssl/origin.key`。证书私钥需支持无人值守启动。
5. 在本目录的 `.env` 中填写 `SOLANA_PRIVATE_KEY`，按需配置 [Turnstile 两项密钥](../README.md#通用生产)和[应用镜像](#选择应用镜像)。启用 Cloudflare 代理不会自动开启 Turnstile。`PORT`、`DEV_PORT` 和 `TRUSTED_PROXY` 在此部署中不生效。上述本地文件均已加入 Git 忽略规则，Ansible 会将 `.env` 和源站证书、证书私钥复制到目标机。
6. 运行以下命令。若 sudo 需要密码，在部署命令中追加 `-K`。

```sh
chmod 600 .env ansible/inventory.yml ssl/origin.key
ansible -i ansible/inventory.yml production -m ping
ansible-playbook -i ansible/inventory.yml ansible/deploy.yml
```

脚本在未安装 Docker 时使用 [Docker 官方 Debian 仓库](https://docs.docker.com/engine/install/debian/) 安装 Engine、Buildx 和 Compose。已有 Docker 需支持 `docker compose config --images v2archive` 和 `docker compose up --wait --wait-timeout`。脚本上传配置和证书，检查证书有效期和域名，准备应用镜像，再通过 `nginx -t` 检查配置和密钥配对。应用数据库使用独立 Docker 卷。

应用容器通过 HTTP 检查首页。服务启动后，Ansible 还会通过本机 HTTPS 访问 Nginx，确认首页返回 200。该请求跳过证书信任链校验，无法验证 Cloudflare 回源或 V2EX 登录。部署后请通过正式域名完成[启动验收](../README.md#启动验收)。

## 选择应用镜像

在控制机的 `deploy/production/.env` 中配置 `V2ARCHIVE_IMAGE`。

- 留空时，Ansible 上传当前工作树的构建文件，在服务器构建保留名称为 `v2archive-origin:local` 的镜像。
- 发布到 Docker Hub 后，填写完整镜像名，例如 `V2ARCHIVE_IMAGE=yourname/v2archive:1.2.0`。也可以用 `yourname/v2archive@sha256:…` 固定摘要。私有仓库需要先在服务器上以运行 Docker 的用户登录，例如 `sudo docker login`。不要把令牌写入仓库。
- 使用已发布镜像时，脚本跳过源码上传和构建，每次部署先拉取指定镜像。拉取失败会停止部署。更换版本或回滚时，修改标签或摘要并重跑 playbook。两种模式共用同一数据卷。

## 发布与检查

- 更新代码、配置或替换证书后重新运行同一条 playbook 命令。证书或虚拟主机变化会重建 Nginx 容器，可能短暂中断连接。
- 在服务器上用 root 进入 `/opt/v2archive/deploy/production`，运行 `docker compose ps`、`docker compose logs --tail=100` 查看状态。更新 Nginx 基础镜像可先运行 `docker compose pull nginx`，再执行 playbook。不要使用 `down -v`，以免删除数据库卷。
- 从外部网络分别对源站 IPv4 和 IPv6 使用正确的域名和 SNI 进行直连测试。即使自带合法格式的 `CF-Connecting-IP` 也应在建立 TLS 前被防火墙阻止。经 Cloudflare 访问应正常。若直连成功，立即关闭公网入口并检查防火墙。
- 本目录的 `./test-nginx.sh` 可在控制机使用 Docker 和 OpenSSL 测试头部处理。它不检查实际防火墙或公网回程。

## 排查回源失败

在源站部署目录运行 `docker compose logs --since 24h --no-log-prefix v2archive` 查看应用日志。按 `topic_id` 和 `page` 定位帖子页，列表请求没有 `topic_id`。排查时先看 `parse_field`，再看对应的诊断字段。

- `V2EX fetch failed` 中的 `status` 是应用返回的 HTTP 状态码。`V2EX refresh incomplete` 带有 `cache_fallback=true`，表示刷新未通过完整性校验，应用进入缓存回退流程。
- `reply.parent missing` 中的 `reply_row` 是按 HTML 顺序从 1 开始计数的位置，`floor` 是实际楼层。`reply_id`、`depth`、`has_parent_attr` 和 `join_count` 可用来核对父回复标记。
- `page bounds` 中的 `total`、`pages` 是帖子总回复数和总页数。`rows`、`first_floor`、`last_floor` 是本页读到的回复数和楼层范围，`inferred_page_size` 是根据回复数据推算的每页容量。

日志含帖子和回复 ID，对外分享前请脱敏。
