# 对战协议 v1

对外服务运行在 TLS 1.2 或 1.3 之上。只在回环地址和显式启用的可信私网调试中使用明文 TCP。每条消息为一行无 BOM 的 UTF-8 JSON，以 LF 终止，兼容 CRLF。客户端应对读取缓冲区做分行处理，一次读取可能包含半行、数行，或一个汉字的一部分。字段名使用小写。首帧在连接后 5 秒内发出。

## 进入房间

下面的四种首帧任选一种。房间码是六位数字字符串。角色为 `Xia` 或 `Kai`，球场为 0 或 1，房间人数为 2 或 4。创建的房间可以凭码加入。自动匹配按先后顺序进入同人数且无掉线等待者的公开房间，场地以房主为准。

```jsonl
{"op":"create","v":1,"size":2,"hero":"Xia","court":0}
{"op":"join","v":1,"room":"123456","hero":"Kai"}
{"op":"match","v":1,"size":4,"hero":"Kai","court":1}
{"op":"resume","v":1,"room":"123456","token":"<上次 welcome 返回的凭据>"}
```

每次进入或重连成功，当前客户端先收到自己的 `welcome`，然后全房收到最新的 `room`。重连凭据只发给座位本人，在该座位生命周期内有效，不能写入日志或分享给他人。下例展示房主创建后和客人进入后的消息顺序。

```jsonl
{"op":"welcome","room":"123456","seat":0,"size":2,"court":0,"token":"<32 个字符的凭据>"}
{"op":"room","room":"123456","size":2,"court":0,"ready":false,"online":[true,false],"heroes":["Xia",""]}
{"op":"room","room":"123456","size":2,"court":0,"ready":true,"online":[true,true],"heroes":["Xia","Kai"]}
```

| 房主视角的物理座位 | 单打 | 双打 |
| --- | --- | --- |
| 0 | 近端房主 | 近端房主 |
| 1 | 远端对手 | 远端对手 |
| 2 | 无 | 房主队友 |
| 3 | 无 | 远端队友 |

每个客户端用 `seat ^ localSeat` 计算显示位置。远端玩家的镜头绕 Y 轴旋转 180 度，世界向量取 `(-x, y, -z)`。摇杆方向、球拍朝向和接触点若已在击球者局部坐标中，则保持原值。

## 比赛

只有 `ready=true` 才转发比赛帧，尚未满员和等待重连时丢弃在途帧。序号是同一 TCP 连接上发送方向的正整数，首个值至少为 1，此后只能增加。新连接可以重新从 1 开始。在 `room` 事件后清理远端的旧序号和插值缓存。持续在线的本端发送计数器仍应递增。

下例只说明信封，`data` 是 Unity 定义的对象。服务端将客户端直接提供的座位、房间、身份字段丢弃，从当前已认证连接重新确定来源。客人 `input` 只到达房主，房主 `state` 到达其余所有客人，不回传发送端。

```jsonl
{"op":"input","seq":1,"data":{"dx":0.8,"tap":true}}
{"op":"input","seat":1,"seq":1,"data":{"dx":0.8,"tap":true}}
{"op":"state","seq":1,"data":{"shots":4,"b":{"x":0.2,"y":1.3,"z":-3.1}}}
{"op":"state","seat":0,"seq":1,"data":{"shots":4,"b":{"x":0.2,"y":1.3,"z":-3.1}}}
```

单行最长 16 KiB，`input.data` 最长 2 KiB，`state.data` 最长 12 KiB。单连接每秒 150 帧，突发上限 120 帧。每个收件人最多排队 32 帧，写超时 2 秒。默认最多 128 个房间、512 个连接。

## 心跳和断线

每 3 秒发送 `{"op":"ping"}`，服务端回 `{"op":"pong"}`。12 秒没有收到任何完整帧的连接会断开，网络异常也会触发保座。其他玩家收到 `room` 事件，`ready=false`，掉线者的 `online` 变为 false，原 `heroes` 保留。房主应暂停比赛，并在全员重连后重新发完整快照。

掉线 20 秒内可用 `resume` 回原座位。新连接生效时旧连接若仍存活，将收到 `{"op":"closed","code":"replaced"}`。主动离开应发送 `{"op":"leave"}`。未开局时非房主主动退出或保座到期，只释放该座位。房主退出或开局后任一座位退出会关闭整房。删除房间后无法再凭旧令牌恢复。

## 失败和关闭

`error` 或 `closed` 是当前 TCP 连接的终止消息，收到后应处理队列并关连接，不能在同一条连接上重复握手。网络异常时也可能直接收到 EOF。

| 类型 | code | 含义 |
| --- | --- | --- |
| error | bad_frame | 帧格式、UTF-8、长度、数据类型或操作名错误 |
| error | version | 协议版本不兼容 |
| error | bad_size、bad_court、bad_hero、bad_room | 首帧参数错误 |
| error | not_found、full | 房间不存在或座位已满 |
| error | bad_token | 重连凭据无效或已过期 |
| error | forbidden、bad_seq | 非法发送方向、重复握手或帧序不递增 |
| error | rate_limit、busy | 发包过快、容量耗尽或消费消息太慢 |
| error | timeout | 握手或读超时 |
| closed | left、timeout | 玩家退出，或保座到期导致关房 |
| closed | replaced、shutdown | 旧连接被替换，或服务停止 |
