//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// processAlive 判断 pid 是否存在且不是僵尸进程。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// 格式：pid (comm) state ...
	s := string(data)
	i := strings.LastIndex(s, ")")
	if i < 0 || i+2 >= len(s) {
		return false
	}
	state := s[i+2]
	return state != 'Z' && state != 'X'
}

// findPidsByPattern 扫描 /proc，找出命令行里包含 pattern 的进程。
func findPidsByPattern(pattern string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		cmd, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil || len(cmd) == 0 {
			continue
		}
		// cmdline 用 NUL 分隔参数，转成空格后再匹配，这样 ps 里看到的带空格片段也能用
		if !strings.Contains(strings.ReplaceAll(string(cmd), "\x00", " "), pattern) {
			continue
		}
		if !processAlive(pid) {
			continue
		}
		out = append(out, pid)
	}
	return out
}

// portListening 检查本机是否有 TCP 端口处于 LISTEN 状态。
func portListening(port int) bool {
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for _, line := range lines[1:] {
			fs := strings.Fields(line)
			if len(fs) < 4 {
				continue
			}
			// fs[1] = "0100007F:1F90"（本地地址:端口，十六进制），fs[3] = 状态，0A 表示 LISTEN
			idx := strings.LastIndex(fs[1], ":")
			if idx < 0 {
				continue
			}
			p, err := strconv.ParseInt(fs[1][idx+1:], 16, 32)
			if err != nil || int(p) != port {
				continue
			}
			if strings.EqualFold(fs[3], "0A") {
				return true
			}
		}
	}
	return false
}

// readPidFile 读取 pid 文件里的 pid（取第一个数字段）。
func readPidFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, errors.New("文件不存在")
		}
		return 0, err
	}
	s := strings.TrimSpace(string(data))
	if i := strings.IndexAny(s, "\r\n \t"); i >= 0 {
		s = s[:i]
	}
	pid, err := strconv.Atoi(s)
	if err != nil || pid <= 0 {
		return 0, errors.New("内容不是有效 pid")
	}
	return pid, nil
}

// checkTarget 按目标配置的存活条件判断是否存活。
// 配置了几种方式就必须同时满足几种；返回当前 pid（可能为 0）和中文失败原因。
func checkTarget(t *TargetConfig) (alive bool, pid int, detail string) {
	var reasons []string
	if t.PIDFile != "" {
		p, err := readPidFile(t.PIDFile)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("pid 文件不可用：%v", err))
		} else if !processAlive(p) {
			reasons = append(reasons, fmt.Sprintf("pid 文件里的进程 %d 已不在", p))
		} else {
			pid = p
		}
	}
	if t.Pattern != "" {
		pids := findPidsByPattern(t.Pattern)
		if len(pids) == 0 {
			reasons = append(reasons, fmt.Sprintf("没有命令行包含 %q 的进程", t.Pattern))
		} else if pid == 0 {
			pid = pids[0]
		}
	}
	if t.Port > 0 {
		if !portListening(t.Port) {
			reasons = append(reasons, fmt.Sprintf("端口 %d 未在监听", t.Port))
		} else if pid == 0 {
			// 只写了 port 没写 pattern/pid_file 时，按端口反查监听进程的 pid
			pid = pidListeningPort(t.Port)
		}
	}
	if len(reasons) > 0 {
		return false, pid, strings.Join(reasons, "；")
	}
	return true, pid, ""
}

// pidListeningPort 通过 /proc/net/tcp 的 socket inode 反查监听该端口的进程 pid。
func pidListeningPort(port int) int {
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for _, line := range lines[1:] {
			fs := strings.Fields(line)
			if len(fs) < 10 {
				continue
			}
			idx := strings.LastIndex(fs[1], ":")
			if idx < 0 {
				continue
			}
			p, err := strconv.ParseInt(fs[1][idx+1:], 16, 32)
			if err != nil || int(p) != port || !strings.EqualFold(fs[3], "0A") {
				continue
			}
			inode := fs[9]
			if inode == "0" {
				continue
			}
			if pid := findPidBySocketInode(inode); pid > 0 {
				return pid
			}
		}
	}
	return 0
}

// findPidBySocketInode 扫描 /proc/*/fd，找出持有指定 socket inode 的进程。
func findPidBySocketInode(inode string) int {
	target := "socket:[" + inode + "]"
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fdDir := "/proc/" + e.Name() + "/fd"
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(fdDir + "/" + fd.Name())
			if err == nil && link == target {
				return pid
			}
		}
	}
	return 0
}

// resolveSu 找到 su 可执行文件路径。
func resolveSu() string {
	if p, err := exec.LookPath("su"); err == nil {
		return p
	}
	for _, p := range []string{"/bin/su", "/usr/bin/su", "/sbin/su"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "su"
}

// shQuote 用单引号包住一段 shell 文本。
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// newTargetCmd 构造执行 start/stop 的命令：
//   - 配置了 user 且看门狗以 root 运行时：用 su - <user> -c 执行，自动加载该用户的登录环境（profile 里的环境变量）；
//   - 否则：/bin/sh -c 执行，user 非空时切换 uid/gid 并改写 HOME/USER/LOGNAME。
//
// 两种方式都会带上配置里的 env（env 前缀方式注入，保证对整条命令生效）。
func newTargetCmd(shellCmd string, tc *TargetConfig) (*exec.Cmd, error) {
	if tc.User != "" && os.Geteuid() == 0 {
		if _, err := user.Lookup(tc.User); err != nil {
			return nil, fmt.Errorf("找不到用户 %q：%v", tc.User, err)
		}
		inner := shellCmd
		if len(tc.Env) > 0 {
			parts := []string{"env"}
			for _, kv := range tc.Env {
				parts = append(parts, shQuote(kv))
			}
			parts = append(parts, "/bin/sh", "-c", shQuote(shellCmd))
			inner = strings.Join(parts, " ")
		}
		cmd := exec.Command(resolveSu(), "-", tc.User, "-c", inner)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd, nil
	}
	cmd := exec.Command("/bin/sh", "-c", shellCmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := applyCmdUser(cmd, tc.User, tc.Env); err != nil {
		return nil, err
	}
	return cmd, nil
}

// applyCmdUser 让 cmd 以指定用户身份执行：切换 uid/gid/附加组，并把 HOME/USER/LOGNAME 改为该用户的。
// username 为空时保持看门狗自身身份，只合并 extraEnv。
// 调用前先设置好 cmd.SysProcAttr（如 Setsid），这里只补充 Credential，不覆盖其他字段。
func applyCmdUser(cmd *exec.Cmd, username string, extraEnv []string) error {
	var u *user.User
	var cred *syscall.Credential
	if username != "" {
		var err error
		u, err = user.Lookup(username)
		if err != nil {
			return fmt.Errorf("找不到用户 %q：%v", username, err)
		}
		uid, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return fmt.Errorf("用户 %q 的 uid 无效：%s", username, u.Uid)
		}
		gid, err := strconv.ParseUint(u.Gid, 10, 32)
		if err != nil {
			return fmt.Errorf("用户 %q 的 gid 无效：%s", username, u.Gid)
		}
		if os.Geteuid() == 0 {
			cred = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
			if gids, gerr := u.GroupIds(); gerr == nil {
				for _, g := range gids {
					if n, perr := strconv.ParseUint(g, 10, 32); perr == nil {
						cred.Groups = append(cred.Groups, uint32(n))
					}
				}
			}
		} else if uint32(os.Geteuid()) != uint32(uid) {
			return fmt.Errorf("看门狗当前不是 root（euid=%d），无法切换到用户 %q 执行", os.Geteuid(), username)
		}
	}
	cmd.Env = mergeEnv(os.Environ(), extraEnv, u)
	if cred != nil {
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{}
		}
		cmd.SysProcAttr.Credential = cred
	}
	return nil
}

// mergeEnv 合并基础环境变量与附加环境变量；u 非空时把 HOME/USER/LOGNAME 改写为该用户的值。
// 同名变量以 extraEnv 为准，保证不出现重复项。
func mergeEnv(base, extra []string, u *user.User) []string {
	extraKeys := map[string]bool{}
	for _, kv := range extra {
		if i := strings.IndexByte(kv, '='); i > 0 {
			extraKeys[kv[:i]] = true
		}
	}
	override := map[string]bool{}
	if u != nil {
		override["HOME"] = true
		override["USER"] = true
		override["LOGNAME"] = true
	}
	out := make([]string, 0, len(base)+len(extra)+3)
	for _, kv := range base {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		k := kv[:i]
		if extraKeys[k] || override[k] {
			continue
		}
		out = append(out, kv)
	}
	if u != nil {
		if !extraKeys["HOME"] {
			out = append(out, "HOME="+u.HomeDir)
		}
		if !extraKeys["USER"] {
			out = append(out, "USER="+u.Username)
		}
		if !extraKeys["LOGNAME"] {
			out = append(out, "LOGNAME="+u.Username)
		}
	}
	out = append(out, extra...)
	return out
}

// targetPids 找出目标当前所有相关进程（用于没配置 stop 时的兜底停止）。
func targetPids(t *TargetConfig) []int {
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p > 0 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if t.PIDFile != "" {
		if p, err := readPidFile(t.PIDFile); err == nil && processAlive(p) {
			add(p)
		}
	}
	if t.Pattern != "" {
		for _, p := range findPidsByPattern(t.Pattern) {
			add(p)
		}
	}
	if t.Port > 0 {
		add(pidListeningPort(t.Port))
	}
	return out
}
