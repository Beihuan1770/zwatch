package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration 让 YAML 里可以写 "3s" / "10m" 或纯数字（按秒）。
type Duration time.Duration

func (d Duration) Duration() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Tag == "!!int" {
		var n int64
		if err := value.Decode(&n); err != nil {
			return err
		}
		*d = Duration(time.Duration(n) * time.Second)
		return nil
	}
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	if s == "" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("无法解析时长 %q（示例：3s、10m）", s)
	}
	*d = Duration(v)
	return nil
}

type Config struct {
	Daemon  DaemonConfig   `yaml:"daemon"`
	Targets []TargetConfig `yaml:"targets"`
}

type DaemonConfig struct {
	CheckInterval Duration `yaml:"check_interval"`
	LogDir        string   `yaml:"log_dir"`
	RunDir        string   `yaml:"run_dir"`
	Socket        string   `yaml:"socket"`
	LogMaxMB      int      `yaml:"log_max_mb"`
}

type TargetConfig struct {
	Name          string   `yaml:"name"`
	Desc          string   `yaml:"desc"`
	PIDFile       string   `yaml:"pid_file"`
	Pattern       string   `yaml:"pattern"`
	Port          int      `yaml:"port"`
	Start         string   `yaml:"start"`
	Stop          string   `yaml:"stop"`
	User          string   `yaml:"user"`
	Workdir       string   `yaml:"workdir"`
	Env           []string `yaml:"env"`
	Interval      Duration `yaml:"interval"`
	RestartDelay  Duration `yaml:"restart_delay"`
	MaxRestarts   *int     `yaml:"max_restarts"`
	RestartWindow Duration `yaml:"restart_window"`
}

// CheckMethods 返回目标存活判断方式的中文描述。
func (t *TargetConfig) CheckMethods() string {
	var parts []string
	if t.PIDFile != "" {
		parts = append(parts, "pid 文件 "+t.PIDFile)
	}
	if t.Pattern != "" {
		parts = append(parts, "命令行包含 "+t.Pattern)
	}
	if t.Port > 0 {
		parts = append(parts, fmt.Sprintf("TCP 端口 %d", t.Port))
	}
	return strings.Join(parts, " ｜ ")
}

func (c *Config) applyDefaults() {
	if c.Daemon.CheckInterval == 0 {
		c.Daemon.CheckInterval = Duration(3 * time.Second)
	}
	if c.Daemon.LogDir == "" {
		c.Daemon.LogDir = "/var/log/zwatch"
	}
	if c.Daemon.RunDir == "" {
		c.Daemon.RunDir = "/run/zwatch"
	}
	if c.Daemon.Socket == "" {
		c.Daemon.Socket = filepath.Join(c.Daemon.RunDir, "zwatch.sock")
	}
	if c.Daemon.LogMaxMB == 0 {
		c.Daemon.LogMaxMB = 50
	}
	for i := range c.Targets {
		t := &c.Targets[i]
		if t.Interval == 0 {
			t.Interval = c.Daemon.CheckInterval
		}
		if t.RestartDelay == 0 {
			t.RestartDelay = Duration(3 * time.Second)
		}
		if t.RestartWindow == 0 {
			t.RestartWindow = Duration(10 * time.Minute)
		}
		if t.MaxRestarts == nil {
			v := 5
			t.MaxRestarts = &v
		}
	}
}

func (c *Config) validate() error {
	if len(c.Targets) == 0 {
		return fmt.Errorf("配置里没有 targets（至少配置一个要守护的程序）")
	}
	seen := map[string]bool{}
	for i := range c.Targets {
		t := &c.Targets[i]
		if t.Name == "" {
			return fmt.Errorf("第 %d 个 target 缺少 name", i+1)
		}
		if seen[t.Name] {
			return fmt.Errorf("target 名称重复：%s", t.Name)
		}
		seen[t.Name] = true
		if t.PIDFile == "" && t.Pattern == "" && t.Port == 0 {
			return fmt.Errorf("target %s 没有任何存活判断方式：至少配置 pid_file、pattern、port 之一", t.Name)
		}
		if t.Port < 0 || t.Port > 65535 {
			return fmt.Errorf("target %s 的 port 无效：%d", t.Name, t.Port)
		}
		if t.User != "" {
			if _, err := user.Lookup(t.User); err != nil {
				return fmt.Errorf("target %s 的 user %q 不存在：%v", t.Name, t.User, err)
			}
		}
		if t.Interval < Duration(time.Second) {
			return fmt.Errorf("target %s 的 interval 不能小于 1s", t.Name)
		}
		if t.RestartWindow < Duration(time.Second) {
			return fmt.Errorf("target %s 的 restart_window 不能小于 1s", t.Name)
		}
		if *t.MaxRestarts < -1 {
			return fmt.Errorf("target %s 的 max_restarts 只能是 >=0 的数字，或 -1 表示不限", t.Name)
		}
	}
	return nil
}

// LoadConfig 读取并校验 YAML 配置，补齐默认值。
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("找不到配置文件 %s（可用 zwatch init 生成示例，或用 -c 指定）", path)
		}
		return nil, fmt.Errorf("读取配置文件失败：%v", err)
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("解析 YAML 失败：%v", err)
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

const exampleConfig = `# zwatch 看门狗配置（给没上 systemd、用脚本启动的程序用）
# 用法见：zwatch help

daemon:
  check_interval: 3s        # 默认检查间隔
  log_dir: /var/log/zwatch  # 日志目录（看门狗日志、事件日志、目标输出）
  run_dir: /run/zwatch      # 运行目录（pid 文件、socket）
  log_max_mb: 50            # 单个日志文件上限（MB），超过后轮转为 .1

targets:
  - name: demo
    desc: 示例：脚本启动的程序
    # —— 怎么判断它还活着（至少写一项；写几项就同时满足几项）——
    pid_file: /tmp/demo/app.pid   # 脚本里 echo $! > app.pid
    # pattern: "demo-server"      # 命令行里包含这个字符串的进程存在就算活着
    port: 18080                   # TCP 端口在监听才算活着
    # —— 挂了以后怎么拉起（不写 start 则只监控、不自动拉起）——
    start: /tmp/demo/start.sh
    stop: /tmp/demo/stop.sh       # 可选；不写则按 pid 自动 kill
    user: drone                   # 可选：以该用户登录环境执行 start/stop（su - drone，需 root 运行看门狗；不写则继承看门狗身份）
    workdir: /tmp/demo            # 可选：执行 start/stop 时的工作目录
    # env:                        # 可选：附加环境变量
    #   - FOO=bar
    # —— 重启策略 ——
    restart_delay: 5s             # 执行启动命令后，等多久再确认/重试
    max_restarts: 5               # 窗口内最多自动拉起几次（-1 表示不限）
    restart_window: 10m           # 统计窗口
    interval: 3s                  # 这个目标的检查间隔（默认取 daemon.check_interval）
`
