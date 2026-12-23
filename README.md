# 01-v0.1 实现 · zwatch v0.1.4

> 日期：2026-12-23 ｜ 状态：已实现并实测通过 ｜ 测试机：192.168.88.21（openEuler 24.03 LTS SP4, x86_64）

## 结论先行

- zwatch v0.1.4 已实现为单文件静态二进制（Go，7.3MB）：给**没上 systemd、用脚本启动的程序**做看门狗，不依赖 Python、不依赖 systemd。
- v0.1.4：新增 `zwatch history [名称]` 查看所有目标的历史宕机/重启记录；历史记录加入「手动停止 / 手动启动 / 手动重启」。
- v0.1.3：界面调整——`zwatch status` 精简为「运行行 + 表格」；直接执行 `zwatch` 看配置/日志/操作 + 每个目标的详情；`zwatch status <名称>` 增加「历史宕机/重启」记录。
- v0.1.2：只写 `port` 也能反查到监听该端口的进程 PID（不必为每个软件去猜 `pattern`）；EMQX 配置已简化为只写 `port: 1883`。
- v0.1.1：`pattern` 匹配支持带空格的多参数片段（如 `java -jar myapp-1.0.jar`）；守护启动时已在运行的进程被自动拉起会正确计入「重启」。
- 每个目标用 pid_file / pattern（命令行关键字）/ port（TCP 监听）判断存活（可组合），挂了执行你原有的 start 脚本拉起；`max_restarts` / `restart_window` 限制重启风暴（超限进入「已暂停」，等人工排查）。
- 在 192.168.88.21 实测通过：后台运行、自动拉起、连续崩溃触发上限、restart 重置、stop 后不自动拉起、start 手动拉起、reload、shutdown（不影响业务）、rpm/deb 安装运行卸载。

## 交付物

| 文件 | 说明 |
|---|---|
| `zwatch-0.1.4-1.x86_64.rpm` | openEuler / RHEL 系安装包 |
| `zwatch_0.1.4_amd64.deb` | Debian / Ubuntu 系安装包 |
| `zwatch` | Linux amd64 静态二进制（交叉编译产物） |
| `*.go`、`go.mod`、`go.sum` | 源码（唯一第三方库 gopkg.in/yaml.v3，编译期依赖） |
| `config.example.yaml` | 示例配置（也可用 `zwatch init` 生成） |
| `emqx-zwatch.yaml` | 实测配置：看护 88.21 的 EMQX 5.8.2（只写 `port: 1883` + start.sh/stop.sh，PID 自动从端口反查） |
| `zwatch.spec` | RPM spec |

## 关键参数

- 编译：`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o zwatch .`
- 默认值：`check_interval 3s`、`restart_delay 3s`、`max_restarts 5`、`restart_window 10m`、`log_max_mb 50`
- 运行目录 `<run_dir>/zwatch.pid`、`<run_dir>/zwatch.sock`；日志目录下有 `zwatch.log`、`events.jsonl`、`<target>.log`
- 默认配置路径 `/etc/zwatch/config.yaml`，所有子命令用 `-c` 可指定

## 测试结果摘要

| 用例 | 结果 |
|---|---|
| `zwatch check`（看门狗未启动） | 输出 `[未运行] demo-http：pid 文件不可用：文件不存在；端口 18080 未在监听`，退出码 1 |
| `pattern` 带空格（`"python3 -c import time"`） | `check` 输出 `[存活] fake-java（pid …）` |
| `zwatch run -d` 后台启动 | 自动执行 start.sh 拉起业务，2 秒后 `运行中`，HTTP 200 |
| `kill -9` 业务进程 | 5 秒内自动拉起新 PID，重启 1，事件 `died → restart → recovered` |
| 连续 kill 达到上限（`max_restarts: 3`） | 状态 `已暂停`，说明「1 分钟内已自动拉起 3 次，达到上限，已暂停；排查后执行 zwatch restart demo-http 可重置」 |
| `zwatch restart demo-http` | 重置失败计数并拉起，HTTP 200 |
| `zwatch stop demo-http` | 执行 stop.sh 后 `已停止`，备注「手动停止」，4 秒后未被拉起 |
| `zwatch start demo-http` | 手动拉起，恢复 `运行中` |
| `zwatch reload` | 「配置已重载（新增 0 个，更新 1 个，移除 0 个）」 |
| `zwatch shutdown` | 看门狗退出，业务进程 HTTP 仍 200（独立会话，不受影响） |
| rpm / deb 安装 → 运行 → 卸载 | 通过，卸载后 `/usr/bin/zwatch` 无残留 |
| 真实接管 EMQX（88.21，`/data/apps/emqx`，非 systemd） | `check` → `[存活] emqx（pid 49115）`；`kill -9` 后 6 秒拉起新进程、9 秒 1883 端口恢复，重启计数 1 |

## 已知限制（v0.1.4）

- `port` 只检查 TCP 端口（LISTEN），不支持 UDP
- 重启计数在内存中，看门狗自身重启后清零
- `reload` 只更新 targets 与检查间隔；log_dir / run_dir / socket 变更需重启看门狗
- 不收集进程退出码（脚本用 nohup 拉起时拿不到），只看「在不在」
- deb 未在真实 Debian/Ubuntu 上安装验证（仅在 openEuler 用 dpkg 验证结构与运行）

---

# zwatch 使用手册

**zwatch** = 给没上 systemd、用脚本（`nohup ... &` / rc.local / 自定义 start.sh）启动的程序用的看门狗。
单文件静态二进制，全中文交互，不依赖 systemd、不依赖 Python。

## 安装

```bash
sudo dnf install -y ./zwatch-0.1.4-1.x86_64.rpm     # openEuler / CentOS / RHEL
sudo apt install -y ./zwatch_0.1.4_amd64.deb         # Debian / Ubuntu
```

## 三步上手

```bash
zwatch init                                        # 1. 生成示例配置 /etc/zwatch/config.yaml
vi /etc/zwatch/config.yaml                         # 2. 按注释填好 targets
zwatch run -c /etc/zwatch/config.yaml -d           # 3. 后台启动看门狗
zwatch status -c /etc/zwatch/config.yaml           # 看状态
```

> 如果希望开机也自动起看门狗：把 `zwatch run -c /etc/zwatch/config.yaml -d` 加进 `/etc/rc.d/rc.local`（或你自己的启动脚本）。

## 配置说明

```yaml
daemon:
  check_interval: 3s        # 默认检查间隔
  log_dir: /var/log/zwatch  # 日志目录（zwatch.log / events.jsonl / <目标>.log）
  run_dir: /run/zwatch      # 运行目录（zwatch.pid / zwatch.sock）
  log_max_mb: 50            # 单个日志上限（MB），超过后轮转为 .1

targets:
  - name: demo
    desc: 示例：脚本启动的程序
    # 存活判断（至少写一项；写几项就同时满足几项）
    pid_file: /tmp/demo/app.pid   # 脚本里 echo $! > app.pid
    # pattern: "demo-server"      # 命令行里包含这个字符串
    port: 18080                   # TCP 端口在 LISTEN
    # 挂了怎么拉起（不写 start 则只监控、不拉起）
    start: /tmp/demo/start.sh
    stop: /tmp/demo/stop.sh       # 可选；不写则按 pid 自动 kill
    workdir: /tmp/demo            # 可选：执行 start/stop 时的工作目录
    # env:                        # 可选：附加环境变量
    #   - FOO=bar
    # 重启策略
    restart_delay: 5s             # 执行启动命令后，等多久再确认/重试
    max_restarts: 5               # 窗口内最多自动拉起几次（-1 不限）
    restart_window: 10m           # 统计窗口
    interval: 3s                  # 该目标的检查间隔
```

> `pattern` 可以写 `ps -eo args` 里看到的任意片段（包括带空格的整段，如 `java -jar myapp-1.0.jar`），匹配的是进程命令行。

## 命令

| 命令 | 说明 |
|---|---|
| `zwatch run -c <配置> [-d]` | 启动看门狗（`-d` 后台脱离终端，默认前台） |
| `zwatch status [-c <配置>] [名称]` | 查看看门狗与目标状态（带中文表格） |
| `zwatch start <名称>` | 手动拉起目标 |
| `zwatch stop <名称>` | 手动停止（执行 stop 命令或 kill），之后不会自动拉起 |
| `zwatch restart <名称>` | 重启并重置失败计数（「已暂停」后用它恢复） |
| `zwatch reload` | 重载配置（targets、检查间隔） |
| `zwatch shutdown` | 退出看门狗（不停止被守护的进程） |
| `zwatch check [-c <配置>]` | 只检查一遍存活状态，不依赖看门狗在运行（全存活退出码 0，否则 1） |
| `zwatch init [-c <配置>]` | 生成示例配置 |
| `zwatch version` | 显示版本 |

## 状态说明

| 状态 | 含义 |
|---|---|
| 运行中 | 存活判断通过 |
| 等待确认 | 刚执行过启动命令，等 `restart_delay` 后再次确认 |
| 已停止 | 不在运行；没有配置 start，或手动停止 |
| 已暂停 | 窗口内自动拉起次数达到 `max_restarts`，暂停自动拉起；排查后 `zwatch restart <名称>` 恢复 |

## 事件日志

`<log_dir>/events.jsonl`，每行一个 JSON，例如：

```json
{"time":"2026-12-23T22:38:32.419+08:00","target":"demo-http","event":"died","detail":"检测到不在运行：pid 文件里的进程 42179 已不在；端口 18080 未在监听"}
{"time":"2026-12-23T22:38:32.429+08:00","target":"demo-http","event":"restart","detail":"执行启动命令：/root/zwatch-test/app/start.sh"}
{"time":"2026-12-23T22:38:34.892+08:00","target":"demo-http","event":"recovered","detail":"已恢复运行（pid 42498）"}
```

事件类型：`daemon_start`、`daemon_stop`、`alive`、`died`、`restart`、`recovered`、`failed`、`manual_stop`、`reload`、`cmd_exit`、`error`。

## 权限

- 看门狗要读 `/proc`、检查 `/proc/net/tcp`，并可能给目标进程发信号：建议用 root 运行（或与目标同用户）。
- 业务进程用独立会话（setsid）启动，看门狗退出或崩溃不会带走业务进程。

## 许可

Apache License 2.0
