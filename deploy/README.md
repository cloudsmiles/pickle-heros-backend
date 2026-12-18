# Linux 联机服务运维

单机内存服务，依赖 systemd 250+ 和 OpenSSL。示例面向 Linux amd64。确认目标地址的 TCP 443 空闲，并仅为游戏入口放通该端口。现有 HTTPS 站点如要使用同一地址的 443，应先安排独立 IP 或调整游戏服务和客户端固定端口。

## 编译和验证

在仓库根目录使用受支持、已更新的 Go 工具链。运行服务的主机无需 Go 环境。

```sh
go test -count=1 ./...
go vet ./...
mkdir -p .local
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o .local/pickle-relay .
sha256sum .local/pickle-relay deploy/pickle-heroes.service
```

仅将二进制和本目录的服务单元通过 SSH 发到部署主机的临时目录，核对摘要。凭据只在主机上创建。下文以管理员在该临时目录执行为例。

## 第一次部署

用实际服务 IP 设置 `MATCH_IP`，它必须与 Unity 固定配置一致。证书目录已存在时，先确认是否有正在使用的密钥。避免在更新时生成新密钥。

```sh
set -eu
: "${MATCH_IP:?Set MATCH_IP to the public game IP}"
install -d -m 0755 /opt/pickle-heroes
install -d -m 0700 /etc/pickle-heroes
install -m 0755 pickle-relay /opt/pickle-heroes/pickle-relay
install -m 0644 pickle-heroes.service /etc/systemd/system/pickle-heroes.service
cd /etc/pickle-heroes
test ! -e relay.key && test ! -e relay.crt || exit 1
umask 077
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out relay.key
```

生成该 IP 的证书。续期时只需执行下面这段，复用原密钥。Unity 校验 IP、有效期与 RSA 公钥的 SHA-256 摘要。更换密钥前必须先让所有客户端信任新公钥，再切换服务器，最后收回旧信任。

```sh
set -eu
: "${MATCH_IP:?Set MATCH_IP to the public game IP}"
cd /etc/pickle-heroes
umask 077
openssl req -x509 -key relay.key -sha256 -days 730 -subj "/CN=$MATCH_IP" \
  -addext "subjectAltName=IP:$MATCH_IP" -addext "basicConstraints=critical,CA:FALSE" \
  -addext "keyUsage=critical,digitalSignature,keyEncipherment" -addext "extendedKeyUsage=serverAuth" -out relay.next
openssl x509 -in relay.next -checkip "$MATCH_IP" -noout -dates
openssl x509 -in relay.next -pubkey -noout | openssl rsa -pubin -RSAPublicKey_out -outform DER | openssl dgst -sha256 -binary | openssl base64
mv relay.next relay.crt
```

将上面的公开摘要同 Unity 工程的 `RelayClient.PublicKeyPin` 对照。不要复制私钥。默认以动态用户运行，只授予绑定低位端口的能力。通过 systemd 的 `LoadCredential` 在启动时读取凭据。

```sh
systemd-analyze verify /etc/systemd/system/pickle-heroes.service
systemctl daemon-reload
systemctl enable --now pickle-heroes
systemctl is-active pickle-heroes
systemctl is-enabled pickle-heroes
journalctl -u pickle-heroes --no-pager -n 10
```

## 验证与更新

从外网用客户端建立私房、填码加入并完成一局。握手成功后发送的第一条消息应是建房、加入、匹配或恢复。尚未获得座位时单独发心跳会被拒绝。端口承载原生游戏协议，不能用网页状态码判断可用性。

```sh
openssl x509 -in /etc/pickle-heroes/relay.crt -checkend 2592000 -noout
systemctl show pickle-heroes -p NRestarts -p MemoryCurrent -p SubState
```

定期检查剩余有效期，提前至少 30 天续签。更新二进制、单元或证书时选择没有对局的维护窗口，重启会清空所有房间。先保留上一个二进制和单元，校验新的摘要再安装。单元变更后执行 `systemctl daemon-reload`，然后 `systemctl restart pickle-heroes` 并重新联调。回退时恢复留存文件并重复这两步。停用使用 `systemctl disable --now pickle-heroes`。

示例上限为总连接 128、每 IP 24、内存 256 MiB。连接上限不代表并发性能承诺，实际容量还取决于公网带宽、快照大小、对局人数与每秒更新次数。
