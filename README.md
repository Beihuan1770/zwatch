# zwatch

给没上 systemd、用脚本（nohup / rc.local / start.sh）启动的程序用的看门狗：按端口 / 命令行 / pid 文件判断存活，挂了自动执行启动脚本拉起，支持状态查看、历史记录、手动启停。

## 安装

**RPM 系（openEuler / CentOS / RHEL）**

```bash
wget https://github.com/Beihuan1770/zwatch/raw/v0.1.6/zwatch-0.1.6-1.x86_64.rpm
rpm -ivh zwatch-0.1.6-1.x86_64.rpm
```

**Debian 系（Ubuntu / Debian）**

```bash
wget https://github.com/Beihuan1770/zwatch/raw/v0.1.6/zwatch_0.1.6_amd64.deb
apt install ./zwatch_0.1.6_amd64.deb
```

非 root 用户请在命令前加 `sudo`。

## 升级

直接覆盖升级，**无需先卸载**。

**RPM 系**

```bash
wget https://github.com/Beihuan1770/zwatch/raw/v0.1.6/zwatch-0.1.6-1.x86_64.rpm
rpm -Uvh zwatch-0.1.6-1.x86_64.rpm
```

**Debian 系**

```bash
wget https://github.com/Beihuan1770/zwatch/raw/v0.1.6/zwatch_0.1.6_amd64.deb
apt install ./zwatch_0.1.6_amd64.deb
```

说明：`rpm -Uvh` 未安装时会安装，已安装旧版本时会直接升级；`apt install ./xxx.deb` 同样会覆盖升级。

升级后验证版本：

```bash
zwatch version
```

卸载：

```bash
rpm -e zwatch        # RPM 系
dpkg -r zwatch       # Debian 系
```

## 使用

```bash
zwatch                          # 看配置/日志路径 + 每个目标详情
zwatch status                   # 表格总览所有目标
zwatch status emqx              # 单个目标详情 + 历史宕机/重启
zwatch history                  # 所有目标的历史宕机/重启/手动启停
zwatch history emqx             # 某个目标的历史记录
zwatch start emqx               # 手动启动目标
zwatch stop emqx                # 手动停止目标（之后不会自动拉起）
zwatch restart emqx             # 重启目标（同时重置失败计数）
zwatch reload                   # 改完配置后热加载
zwatch check                    # 只检查一遍存活（不需要看门狗在运行）
zwatch run -d                   # 后台启动看门狗
zwatch shutdown                 # 退出看门狗（不影响被守护的进程）
zwatch init                     # 生成示例配置 /etc/zwatch/config.yaml
zwatch help                     # 查看全部命令
zwatch version                  # 显示版本
```

配置文件默认 `/etc/zwatch/config.yaml`，示例见 [config.example.yaml](config.example.yaml)，EMQX 示例见 [emqx-zwatch.yaml](emqx-zwatch.yaml)。
