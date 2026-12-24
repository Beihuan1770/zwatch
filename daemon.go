package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TargetRuntime 是某个目标在内存中的运行状态（所有字段由 Daemon.mu 保护）。
type TargetRuntime struct {
	Cfg TargetConfig

	status        string // unknown / running / stopped / waiting / failed
	alive         bool
	pid           int
	seenAlive     bool // 守护进程运行期间是否见过它活着（见过之后再拉起就算重启）
	startAttempts int // 自动拉起的总次数（含首次）
	restarts      int // 首次拉起之后的“重启”次数
	restartTimes  []time.Time
	lastCheck     time.Time
	lastChange    time.Time
	lastStart     time.Time
	nextAttempt   time.Time
	lastError     string
	detail        string
	manualStopped bool
}

type Daemon struct {
	cfgPath string
	mu      sync.Mutex
	cfg     *Config
	targets map[string]*TargetRuntime
	order   []string
	started time.Time

	logMu   sync.Mutex
	logFile *os.File
	evFile  *os.File

	shutdownOnce sync.Once
	shutdownCh   chan struct{}
	httpSrv      httpServerCloser
	pidPath      string
}

type eventRecord struct {
	Time   time.Time `json:"time"`
	Target string    `json:"target,omitempty"`
	Event  string    `json:"event"`
	Detail string    `json:"detail,omitempty"`
}

// openRotateLog 打开追加写日志文件；超过上限时把旧文件轮转为 .1。
func openRotateLog(path string, maxMB int) (*os.File, error) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if maxMB > 0 {
		if fi, err := os.Stat(path); err == nil && fi.Size() > int64(maxMB)*1024*1024 {
			_ = os.Rename(path, path+".1")
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

func (d *Daemon) logf(format string, args ...any) {
	line := fmt.Sprintf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	d.logMu.Lock()
	defer d.logMu.Unlock()
	if d.logFile != nil {
		_, _ = d.logFile.WriteString(line)
	}
	fmt.Print(line)
}

func (d *Daemon) event(target, ev, detail string) {
	rec := eventRecord{Time: time.Now(), Target: target, Event: ev, Detail: detail}
	b, _ := json.Marshal(rec)
	d.logMu.Lock()
	defer d.logMu.Unlock()
	if d.evFile != nil {
		_, _ = d.evFile.Write(append(b, '\n'))
	}
}

// runDaemon 是看门狗主入口。
func runDaemon(cfgPath string, background bool) {
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		fail("配置有误：" + err.Error())
	}

	// -d：脱离终端，重新启动自己
	if background && os.Getenv("_ZWATCH_DAEMON") != "1" {
		exe, err := os.Executable()
		if err != nil {
			fail("无法获取自身路径：" + err.Error())
		}
		cmd := exec.Command(exe, "run", "-c", cfgPath)
		cmd.Env = append(os.Environ(), "_ZWATCH_DAEMON=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Dir = "/"
		if devnull, derr := os.OpenFile("/dev/null", os.O_RDWR, 0); derr == nil {
			cmd.Stdin = devnull
			cmd.Stdout = devnull
			cmd.Stderr = devnull
		}
		if err := cmd.Start(); err != nil {
			fail("后台启动失败：" + err.Error())
		}
		fmt.Printf("%s 看门狗已在后台启动（pid %d）\n", green("[完成]"), cmd.Process.Pid)
		fmt.Printf("[配置] %s\n", cfgPath)
		fmt.Printf("[查看] zwatch status -c %s\n", cfgPath)
		return
	}

	// 单实例检查
	pidPath := filepath.Join(cfg.Daemon.RunDir, "zwatch.pid")
	if oldPid, perr := readPidFile(pidPath); perr == nil && processAlive(oldPid) && oldPid != os.Getpid() {
		fail(fmt.Sprintf("看门狗已经在运行（pid %d），无需重复启动；用 zwatch status 查看状态", oldPid))
	}
	if err := os.MkdirAll(cfg.Daemon.LogDir, 0o755); err != nil {
		fail("无法创建日志目录 " + cfg.Daemon.LogDir + "：" + err.Error())
	}
	if err := os.MkdirAll(cfg.Daemon.RunDir, 0o700); err != nil {
		fail("无法创建运行目录 " + cfg.Daemon.RunDir + "：" + err.Error())
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		fail("写入 pid 文件失败：" + err.Error())
	}
	defer os.Remove(pidPath)

	logFile, err := openRotateLog(filepath.Join(cfg.Daemon.LogDir, "zwatch.log"), cfg.Daemon.LogMaxMB)
	if err != nil {
		fail("打开日志文件失败：" + err.Error())
	}
	evFile, err := openRotateLog(filepath.Join(cfg.Daemon.LogDir, "events.jsonl"), cfg.Daemon.LogMaxMB)
	if err != nil {
		fail("打开事件日志失败：" + err.Error())
	}
	defer logFile.Close()
	defer evFile.Close()

	d := &Daemon{
		cfgPath:    cfgPath,
		cfg:        cfg,
		targets:    make(map[string]*TargetRuntime),
		started:    time.Now(),
		logFile:    logFile,
		evFile:     evFile,
		shutdownCh: make(chan struct{}),
		pidPath:    pidPath,
	}
	for _, tc := range cfg.Targets {
		d.targets[tc.Name] = &TargetRuntime{Cfg: tc, status: "unknown"}
		d.order = append(d.order, tc.Name)
	}

	if err := d.startServer(); err != nil {
		fail("启动本地接口失败：" + err.Error())
	}
	defer func() { _ = os.Remove(cfg.Daemon.Socket) }()

	d.logf("看门狗已启动（pid %d，配置 %s，目标 %d 个）", os.Getpid(), cfgPath, len(cfg.Targets))
	d.event("", "daemon_start", "看门狗启动，pid "+strconv.Itoa(os.Getpid()))

	if !background {
		fmt.Printf("%s 看门狗前台运行中（pid %d，Ctrl+C 退出；后台运行加 -d）\n", green("[运行]"), os.Getpid())
		fmt.Printf("[配置] %s ｜ 日志目录 %s\n", cfgPath, cfg.Daemon.LogDir)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-sigCh:
			d.event("", "daemon_stop", "收到退出信号")
			d.logf("看门狗收到退出信号，退出")
			d.cleanup()
			return
		case <-d.shutdownCh:
			d.cleanup()
			return
		case now := <-ticker.C:
			d.mu.Lock()
			for _, name := range d.order {
				rt := d.targets[name]
				if rt == nil {
					continue
				}
				if rt.lastCheck.IsZero() || now.Sub(rt.lastCheck) >= rt.Cfg.Interval.Duration() {
					d.checkAndAct(rt, now)
				}
			}
			d.mu.Unlock()
		}
	}
}

func (d *Daemon) cleanup() {
	if d.httpSrv != nil {
		_ = d.httpSrv.Close()
	}
	_ = os.Remove(d.cfg.Daemon.Socket)
	_ = os.Remove(d.pidPath)
	d.logf("看门狗已退出（被守护的进程不受影响）")
}

// checkAndAct 检查一个目标，存活则更新状态，不存活则按策略拉起（需持有 d.mu）。
func (d *Daemon) checkAndAct(rt *TargetRuntime, now time.Time) {
	alive, pid, detail := checkTarget(&rt.Cfg)
	rt.lastCheck = now
	rt.alive = alive
	rt.pid = pid

	if alive {
		rt.seenAlive = true
		if rt.status != "running" {
			prev := rt.status
			rt.status = "running"
			rt.lastChange = now
			rt.detail = ""
			rt.lastError = ""
			rt.nextAttempt = time.Time{}
			if prev == "unknown" || prev == "" {
				d.event(rt.Cfg.Name, "alive", fmt.Sprintf("检测到运行中（pid %d）", pid))
			} else {
				d.event(rt.Cfg.Name, "recovered", fmt.Sprintf("已恢复运行（pid %d）", pid))
			}
			d.logf("目标 %s 运行中（pid %d）", rt.Cfg.Name, pid)
		}
		return
	}

	rt.detail = detail
	if rt.status == "running" || rt.status == "unknown" || rt.status == "" {
		rt.lastChange = now
		d.event(rt.Cfg.Name, "died", "检测到不在运行："+detail)
		d.logf("目标 %s 不在运行：%s", rt.Cfg.Name, detail)
		rt.status = "stopped"
	}

	if rt.manualStopped {
		rt.status = "stopped"
		return
	}
	if rt.status == "failed" {
		return
	}
	if rt.Cfg.Start == "" {
		rt.status = "stopped"
		return
	}
	if now.Before(rt.nextAttempt) {
		rt.status = "waiting"
		return
	}

	// 清掉窗口外的重启记录
	cutoff := now.Add(-rt.Cfg.RestartWindow.Duration())
	kept := rt.restartTimes[:0]
	for _, t := range rt.restartTimes {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	rt.restartTimes = kept

	maxRestarts := 5
	if rt.Cfg.MaxRestarts != nil {
		maxRestarts = *rt.Cfg.MaxRestarts
	}
	if maxRestarts >= 0 && len(rt.restartTimes) >= maxRestarts {
		rt.status = "failed"
		rt.lastChange = now
		rt.lastError = fmt.Sprintf("%s内已自动拉起 %d 次，达到上限，已暂停；排查后执行 zwatch restart %s 可重置",
			formatDurCN(rt.Cfg.RestartWindow.Duration()), len(rt.restartTimes), rt.Cfg.Name)
		d.event(rt.Cfg.Name, "failed", rt.lastError)
		d.logf("目标 %s 暂停自动拉起：%s", rt.Cfg.Name, rt.lastError)
		return
	}

	rt.startAttempts++
	if rt.startAttempts > 1 || rt.seenAlive {
		rt.restarts++
		rt.restartTimes = append(rt.restartTimes, now)
	}
	rt.lastStart = now
	rt.lastChange = now
	rt.nextAttempt = now.Add(rt.Cfg.RestartDelay.Duration())
	rt.status = "waiting"
	rt.lastError = ""
	d.event(rt.Cfg.Name, "restart", "执行启动命令："+rt.Cfg.Start)
	d.logf("目标 %s 不在运行，执行启动命令：%s", rt.Cfg.Name, rt.Cfg.Start)
	d.runStartCommand(rt)
}

// runStartCommand 异步执行目标的 start 命令（独立会话，看门狗退出后它继续活着）。
func (d *Daemon) runStartCommand(rt *TargetRuntime) {
	cfg := rt.Cfg
	cmd := exec.Command("/bin/sh", "-c", cfg.Start)
	if cfg.Workdir != "" {
		cmd.Dir = cfg.Workdir
	}
	logPath := filepath.Join(d.cfg.Daemon.LogDir, cfg.Name+".log")
	out, err := openRotateLog(logPath, d.cfg.Daemon.LogMaxMB)
	if err == nil {
		cmd.Stdout = out
		cmd.Stderr = out
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if uerr := applyCmdUser(cmd, cfg.User, cfg.Env); uerr != nil {
		rt.lastError = "启动命令执行失败：" + uerr.Error()
		d.event(cfg.Name, "error", rt.lastError)
		d.logf("目标 %s %s", cfg.Name, rt.lastError)
		if out != nil {
			_ = out.Close()
		}
		return
	}
	if err := cmd.Start(); err != nil {
		rt.lastError = "启动命令执行失败：" + err.Error()
		d.event(cfg.Name, "error", rt.lastError)
		d.logf("目标 %s %s", cfg.Name, rt.lastError)
		if out != nil {
			_ = out.Close()
		}
		return
	}
	go func(name string, c *exec.Cmd, f *os.File) {
		werr := c.Wait()
		if f != nil {
			_ = f.Close()
		}
		if werr != nil {
			d.logf("目标 %s 的启动进程已退出：%v", name, werr)
			d.event(name, "cmd_exit", werr.Error())
		} else {
			d.logf("目标 %s 的启动进程已退出（exit 0）", name)
			d.event(name, "cmd_exit", "exit 0")
		}
	}(cfg.Name, cmd, out)
}

// startTargetLocked 手动拉起目标；ev 非空时记录一条事件（manual_start）。
func (d *Daemon) startTargetLocked(rt *TargetRuntime, ev string) string {
	rt.manualStopped = false
	if rt.status == "failed" {
		rt.status = "stopped"
		rt.restartTimes = nil
		rt.lastError = ""
	}
	rt.nextAttempt = time.Time{}
	d.checkAndAct(rt, time.Now())
	var msg string
	switch rt.status {
	case "running":
		msg = fmt.Sprintf("目标 %s 已在运行（pid %d）", rt.Cfg.Name, rt.pid)
	case "waiting":
		msg = fmt.Sprintf("已触发启动目标 %s，%s后确认存活（zwatch status 查看）",
			rt.Cfg.Name, formatDurCN(rt.Cfg.RestartDelay.Duration()))
	default:
		if rt.Cfg.Start == "" {
			msg = fmt.Sprintf("目标 %s 不在运行，且配置里没有 start 启动命令（只监控、不自动拉起）", rt.Cfg.Name)
		} else {
			msg = fmt.Sprintf("目标 %s 启动失败，当前状态：%s", rt.Cfg.Name, statusLabel(rt.status))
		}
	}
	if ev != "" {
		d.event(rt.Cfg.Name, ev, msg)
	}
	return msg
}

// stopTargetLocked 停止目标；ev 非空时记录一条事件（manual_stop）。
func (d *Daemon) stopTargetLocked(rt *TargetRuntime, ev string) string {
	rt.manualStopped = true
	now := time.Now()
	var msg string
	if rt.Cfg.Stop != "" {
		cmd := exec.Command("/bin/sh", "-c", rt.Cfg.Stop)
		if rt.Cfg.Workdir != "" {
			cmd.Dir = rt.Cfg.Workdir
		}
		if uerr := applyCmdUser(cmd, rt.Cfg.User, rt.Cfg.Env); uerr != nil {
			msg = fmt.Sprintf("停止命令执行失败：%v", uerr)
			d.event(rt.Cfg.Name, "error", msg)
			d.logf("目标 %s %s", rt.Cfg.Name, msg)
		} else if out, err := cmd.CombinedOutput(); err != nil {
			msg = fmt.Sprintf("停止命令执行失败：%v（输出：%s）", err, strings.TrimSpace(string(out)))
			d.event(rt.Cfg.Name, "error", msg)
			d.logf("目标 %s %s", rt.Cfg.Name, msg)
		} else {
			msg = "已执行停止命令"
		}
	} else {
		pids := targetPids(&rt.Cfg)
		if len(pids) == 0 {
			msg = "没有找到正在运行的进程"
		} else {
			for _, p := range pids {
				_ = syscall.Kill(p, syscall.SIGTERM)
			}
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				anyAlive := false
				for _, p := range pids {
					if processAlive(p) {
						anyAlive = true
					}
				}
				if !anyAlive {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			for _, p := range pids {
				if processAlive(p) {
					_ = syscall.Kill(p, syscall.SIGKILL)
				}
			}
			msg = fmt.Sprintf("已结束进程 %v", pids)
		}
	}
	alive, pid, detail := checkTarget(&rt.Cfg)
	rt.lastCheck = now
	rt.alive = alive
	rt.pid = pid
	rt.detail = detail
	if alive {
		rt.status = "running"
		msg += fmt.Sprintf("；但检测到进程仍在运行（pid %d）", pid)
	} else {
		rt.status = "stopped"
		rt.lastChange = now
	}
	if ev != "" {
		d.event(rt.Cfg.Name, ev, msg)
	}
	d.logf("目标 %s 手动停止：%s", rt.Cfg.Name, msg)
	return msg
}

func (d *Daemon) restartTargetLocked(rt *TargetRuntime) string {
	var msgs []string
	if alive, _, _ := checkTarget(&rt.Cfg); alive {
		msgs = append(msgs, d.stopTargetLocked(rt, ""))
	}
	rt.manualStopped = false
	rt.status = "stopped"
	rt.restartTimes = nil
	rt.lastError = ""
	rt.nextAttempt = time.Time{}
	msgs = append(msgs, d.startTargetLocked(rt, ""))
	result := strings.Join(msgs, "；")
	d.event(rt.Cfg.Name, "manual_restart", result)
	d.logf("目标 %s 手动重启：%s", rt.Cfg.Name, result)
	return result
}

func (d *Daemon) reloadLocked() string {
	newCfg, err := LoadConfig(d.cfgPath)
	if err != nil {
		d.event("", "reload_failed", err.Error())
		return "重载失败：" + err.Error()
	}
	added, updated := 0, 0
	oldCount := len(d.targets)
	newTargets := make(map[string]*TargetRuntime, len(newCfg.Targets))
	var newOrder []string
	for _, tc := range newCfg.Targets {
		if old, ok := d.targets[tc.Name]; ok {
			old.Cfg = tc
			newTargets[tc.Name] = old
			updated++
		} else {
			newTargets[tc.Name] = &TargetRuntime{Cfg: tc, status: "unknown"}
			added++
		}
		newOrder = append(newOrder, tc.Name)
	}
	removed := oldCount - (len(newTargets) - added)
	d.targets = newTargets
	d.order = newOrder
	d.cfg = newCfg
	d.event("", "reload", fmt.Sprintf("重载配置：新增 %d，更新 %d，移除 %d", added, updated, removed))
	d.logf("配置已重载：新增 %d 个目标，更新 %d 个目标，移除 %d 个目标", added, updated, removed)
	return fmt.Sprintf("配置已重载（新增 %d 个，更新 %d 个，移除 %d 个）", added, updated, removed)
}

func (d *Daemon) statusLocked() StatusResponse {
	resp := StatusResponse{
		OK:         true,
		DaemonPID:  os.Getpid(),
		StartedAt:  d.started,
		ConfigPath: d.cfgPath,
		LogDir:     d.cfg.Daemon.LogDir,
		RunDir:     d.cfg.Daemon.RunDir,
		Now:        time.Now(),
	}
	for _, name := range d.order {
		rt := d.targets[name]
		if rt == nil {
			continue
		}
		resp.Targets = append(resp.Targets, TargetStatus{
			Name:          name,
			Desc:          rt.Cfg.Desc,
			Status:        rt.status,
			Alive:         rt.alive,
			PID:           rt.pid,
			Restarts:      rt.restarts,
			LastCheck:     rt.lastCheck,
			LastChange:    rt.lastChange,
			LastStart:     rt.lastStart,
			NextAttempt:   rt.nextAttempt,
			LastError:     rt.lastError,
			Detail:        rt.detail,
			CheckMethods:  rt.Cfg.CheckMethods(),
			IntervalSec:   int(rt.Cfg.Interval.Duration().Seconds()),
			User:          rt.Cfg.User,
			ManualStopped: rt.manualStopped,
		})
	}
	return resp
}
