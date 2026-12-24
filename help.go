package main

import "fmt"

func printHelp() {
	fmt.Printf(`%s %s — 给没上 systemd 的脚本程序用的看门狗

%s
  zwatch run -c <配置> [-d]        启动看门狗（-d 后台运行，默认前台）
  zwatch（不带参数）               看配置/日志路径 + 每个目标的详情
  zwatch status [-c <配置>]        表格总览所有目标
  zwatch status <名称>             看单个目标详情 + 历史宕机/重启
  zwatch history [名称] [-c <配置>] 查看所有目标的历史宕机/重启/手动启停记录
  zwatch start <名称> [-c <配置>]  手动拉起目标
  zwatch stop <名称> [-c <配置>]   手动停止目标（之后不会自动拉起）
  zwatch restart <名称> [-c <配置>] 重启目标（同时重置失败计数）
  zwatch reload [-c <配置>]        重载配置
  zwatch shutdown [-c <配置>]      退出看门狗（不停止被守护的进程）
  zwatch check [-c <配置>]         只检查一遍存活状态（不需要看门狗在运行）
  zwatch init [-c <配置>]          生成示例配置
  zwatch version                   显示版本

%s
  · 目标存活判断支持三种方式，在配置里写几个就同时满足几个：
      pid_file   脚本里 echo $! > pid 文件，看这个 pid 是否活着
      pattern    命令行里包含关键字（类似 pgrep -f）
      port       TCP 端口处于 LISTEN 状态
  · 挂了以后执行 start 命令拉起（就是你的启动脚本）；不写 start 则只监控、不拉起
  · 配置 user 后，start/stop 用 su - <user> 以该用户登录环境执行（自动加载其 profile 环境变量；需 root 运行看门狗）
  · max_restarts / restart_window 防止反复崩溃时无限重启（默认 5 次 / 10 分钟，-1 不限）
  · 看门狗自身用 -d 脱离终端，不需要 systemd；被守护的进程独立会话，看门狗退出不影响它们
  · 默认配置路径 %s，可用 -c 指定

%s
  zwatch init -c /etc/zwatch/config.yaml
  zwatch run -c /etc/zwatch/config.yaml -d
  zwatch                           看所有目标详情
  zwatch status                    看表格总览
  zwatch status emqx               看 emqx 详情 + 历史宕机/重启
  zwatch history                   看所有目标的历史宕机/重启/手动启停记录
  zwatch stop myapp -c /etc/zwatch/config.yaml
  zwatch start myapp -c /etc/zwatch/config.yaml
  zwatch restart myapp -c /etc/zwatch/config.yaml
  zwatch check -c /etc/zwatch/config.yaml
`,
		bold("zwatch v"+version), dim("(无需 systemd · 单文件 · 全中文)"),
		bold("用法："),
		bold("说明："),
		defaultConfigPath,
		bold("示例："),
	)
}
