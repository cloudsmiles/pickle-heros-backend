# Pickle Heroes 对战服务

Go 标准库实现的内存房间服务。Unity 房主按 120 Hz 运行比赛，客人只上报操作。服务端分配座位，校验协议、发送者权限与帧序，向房主转发操作，并把房主发出的完整快照广播给客人。单双打共用一个协议。

## 启动

需要 Go 1.22 或以上版本。从本目录运行以下命令即可启动本机服务，按 Ctrl+C 停止。

```sh
go run . -listen 127.0.0.1:7777
```

在 Windows 上也可以运行 `./Start.ps1`。上述明文回环端口供本地探针和编辑器联调。游戏正式入口直连固定 TLS 服务，玩家只需选单打或双打，再用自动匹配或六位好友房间码进入。

只在可信私网使用自有探针调试时，可以显式指定 `-lan` 和私网网卡 IP。通配和公网监听都必须配置证书与密钥。

```sh
go run . -lan -listen 192.168.1.20:7777
```

## 公网服务

Linux 服务器使用独立的 [systemd 服务](deploy/pickle-heroes.service)。默认对外监听 TCP 443，原生 TLS 承载协议 v1。不要与 Web 服务共用同一 IP 的 443 监听。部署、证书续签和回退步骤见 [运维说明](deploy/README.md)。

## 验证

```sh
go test -count=1 -cover ./...
go vet ./...
go test -race -count=3 ./...
go test -run=^$ -fuzz=FuzzParse -fuzztime=12s -parallel=2
```

普通测试使用临时回环端口。覆盖房间码、同人数匹配、24 路并发、四人路由、身份冒用、超时保座、原座重连、主动离开、限速和关闭。竞态检测需要受支持的 C 编译器。

在包含相邻 `Mobile/` 工程的 Windows 工作区，还可以运行独立客户端探针。它用 Unity 自带 Mono 编译实际的 `RelayClient.cs`，临时启动 Go 服务，测完自动停服。加 `-Heartbeat` 可额外验证比 12 秒服务端空闲期限更长的无操作连接。该探针不启动 Unity 编辑器。

```powershell
./Test-Client.ps1 -Heartbeat
# 可按实际目录覆盖路径
./Test-Client.ps1 -MonoRoot 'D:/PickleHeroesMobile/Toolchain/Editor/Data/MonoBleedingEdge' -ClientSource '../Mobile/Project/Assets/PickleHeroes/RelayClient.cs'
```

完整联调需要包含最新 `Assets`、`ProjectSettings`、`Packages` 的独立 Unity 测试工程。以下命令会启动一个仅本机可达的临时 Go 进程，调用 Unity 编辑器的 `Pickle.RelaySnapshotChecks.Network`，自动核对两人和四人连接、发球、比赛、得分、结算、恢复、快照检查和触球误差。结果在 `.local/editor-tests.log`，没有游戏打包步骤。

```powershell
./Test-Unity.ps1 -ProjectPath 'D:/PickleHeroesMobile/RelayEditor' -UnityEditor 'D:/PickleHeroesMobile/Toolchain/Editor/Unity.exe'
```

## 边界

- 公网测试服务使用 TLS，客户端校验服务器公钥。房主决定物理、技能和比分，服务端负责房间、权限和消息转发。
- 房间和重连凭据只保存在内存。服务重启会清空房间，房主离开会结束房间，未提供房主迁移、账号、持久战绩和排位。
- 面向小规模体验，未做账号认证、权威判分、反作弊、战绩保存或高可用。房间码可由队友共享，请勿在日志中记录重连凭据。
- `Server` 是独立 Git 仓库。测试产物位于忽略的 `.local/`。接口、错误码和重连顺序见 [协议说明](PROTOCOL.md)。
