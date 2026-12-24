package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// parseCommonArgs 解析通用参数（-c/--config 可以写在任意位置），返回配置路径和位置参数。
func parseCommonArgs(args []string) (cfgPath string, pos []string) {
	cfgPath = defaultConfigPath
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			printHelp()
			os.Exit(0)
		case a == "-c" || a == "--config":
			if i+1 >= len(args) {
				fail("-c 需要一个配置文件路径")
			}
			i++
			cfgPath = args[i]
		case strings.HasPrefix(a, "-c="):
			cfgPath = strings.TrimPrefix(a, "-c=")
		case strings.HasPrefix(a, "--config="):
			cfgPath = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-"):
			fail("未知参数：" + a + "（zwatch help 查看用法）")
		default:
			pos = append(pos, a)
		}
	}
	return
}

func unixHTTPClient(sock string) *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", sock)
			},
		},
	}
}

func socketFromConfig(cfgPath string) (string, error) {
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return "", err
	}
	return cfg.Daemon.Socket, nil
}

// connErr 区分连接看门狗 socket 失败的两种原因：
// 权限不足（用非 root 用户执行）会明确提示，而不是误报“没在运行”。
func connErr(err error, sock, cfgPath string) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("当前用户（uid %d）没有权限访问看门狗 socket %s，请用 root 执行（或 sudo zwatch ...）", os.Geteuid(), sock)
	}
	return fmt.Errorf("看门狗没有在运行（连接 %s 失败）。启动：zwatch run -c %s -d", sock, cfgPath)
}

func fetchStatus(cfgPath string) (*StatusResponse, string, error) {
	sock, err := socketFromConfig(cfgPath)
	if err != nil {
		return nil, "", err
	}
	resp, err := unixHTTPClient(sock).Get("http://zwatch/status")
	if err != nil {
		return nil, sock, connErr(err, sock, cfgPath)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var st StatusResponse
	if err := json.Unmarshal(body, &st); err != nil {
		return nil, sock, fmt.Errorf("看门狗返回了无法解析的内容：%v", err)
	}
	return &st, sock, nil
}

func postAction(cfgPath, action, name string) (string, error) {
	sock, err := socketFromConfig(cfgPath)
	if err != nil {
		return "", err
	}
	u := "http://zwatch/" + action
	if name != "" {
		u += "?name=" + url.QueryEscape(name)
	}
	resp, err := unixHTTPClient(sock).Post(u, "application/json", nil)
	if err != nil {
		return "", connErr(err, sock, cfgPath)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var r apiResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("看门狗返回了无法解析的内容：%v", err)
	}
	if !r.OK {
		return "", fmt.Errorf("%s", r.Message)
	}
	return r.Message, nil
}

func statusLabel(s string) string {
	switch s {
	case "running":
		return "运行中"
	case "stopped":
		return "已停止"
	case "waiting":
		return "等待确认"
	case "failed":
		return "已暂停"
	default:
		return "未知"
	}
}

func colorStatus(status, s string) string {
	switch status {
	case "running":
		return green(s)
	case "waiting":
		return yellow(s)
	case "failed":
		return red(s)
	case "stopped":
		return dim(s)
	}
	return s
}

// cmdStatus 查看看门狗与目标状态。用法：zwatch status [名称] [-c 配置]
func cmdStatus(args []string) {
	cfgPath, pos := parseCommonArgs(args)
	st, _, err := fetchStatus(cfgPath)
	if err != nil {
		fail(err.Error())
	}

	fmt.Printf("%s %s · 运行中（pid %d，已运行 %s）\n", bold("zwatch"), green("看门狗"), st.DaemonPID, formatDurCN(st.Now.Sub(st.StartedAt).Round(time.Second)))

	if len(pos) > 0 {
		name := pos[0]
		for i := range st.Targets {
			if st.Targets[i].Name == name {
				fmt.Println()
				printTargetDetail(&st.Targets[i])
				printHistory(st.LogDir, name)
				return
			}
		}
		fail("没有这个目标：" + name)
	}

	fmt.Println()
	headers := []string{"名称", "状态", "存活", "PID", "重启", "最近变化", "说明"}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = dispWidth(h)
	}
	var rows [][]string
	var rawStatus []string
	for i := range st.Targets {
		t := &st.Targets[i]
		pid := "-"
		if t.PID > 0 {
			pid = strconv.Itoa(t.PID)
		}
		alive := "✗"
		if t.Alive {
			alive = "✓"
		}
		change := "-"
		if !t.LastChange.IsZero() {
			change = formatClock(t.LastChange) + "（" + ago(t.LastChange) + "）"
		}
		note := t.LastError
		if note == "" {
			note = t.Detail
		}
		if note == "" && t.Status == "running" {
			note = t.CheckMethods
		}
		if t.ManualStopped && t.Status != "running" {
			note = "手动停止"
		}
		rows = append(rows, []string{t.Name, statusLabel(t.Status), alive, pid, strconv.Itoa(t.Restarts), change, note})
		rawStatus = append(rawStatus, t.Status)
	}
	for _, r := range rows {
		for i, c := range r {
			if w := dispWidth(c); w > widths[i] {
				widths[i] = w
			}
		}
	}
	for i, h := range headers {
		fmt.Print(bold(padRight(h, widths[i])))
		if i < len(headers)-1 {
			fmt.Print("  ")
		}
	}
	fmt.Println()
	for ri, r := range rows {
		for i, c := range r {
			cell := c
			if i < len(r)-1 {
				cell = padRight(c, widths[i])
			}
			if i == 1 {
				cell = colorStatus(rawStatus[ri], cell)
			}
			fmt.Print(cell)
			if i < len(r)-1 {
				fmt.Print("  ")
			}
		}
		fmt.Println()
	}
}

// cmdOverview 直接运行 zwatch（无参数）时显示：配置/日志路径、操作提示和每个目标的详情。
func cmdOverview() {
	st, _, err := fetchStatus(defaultConfigPath)
	if err != nil {
		fail(err.Error() + "\n[提示] 运行 zwatch help 查看全部命令")
	}
	fmt.Printf("配置：%s\n", st.ConfigPath)
	fmt.Printf("日志：%s\n", st.LogDir)
	fmt.Printf("操作：zwatch stop/start/restart <名称>\n")
	for i := range st.Targets {
		fmt.Println()
		printTargetDetail(&st.Targets[i])
	}
}

// loadHistory 从 events.jsonl 里筛出宕机/重启/手动启停记录，返回格式化好的行（时间升序）。
// name 为空表示所有目标；limit>0 时只保留最近 limit 条。
func loadHistory(logDir, name string, limit int) (lines []string, total int) {
	data, err := os.ReadFile(filepath.Join(logDir, "events.jsonl"))
	if err != nil {
		return nil, 0
	}
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var rec eventRecord
		if json.Unmarshal([]byte(ln), &rec) != nil {
			continue
		}
		if rec.Target == "" || (name != "" && rec.Target != name) {
			continue
		}
		var label string
		switch rec.Event {
		case "died":
			label = "宕机！"
		case "recovered":
			label = "重启成功！"
		case "failed":
			label = "重启达到上限，已暂停"
		case "manual_stop":
			label = "手动停止"
		case "manual_start":
			label = "手动启动"
		case "manual_restart":
			label = "手动重启"
		default:
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s %s", rec.Time.Format("2006-01-02 15:04:05"), rec.Target, label))
		total++
	}
	if limit > 0 && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, total
}

// printHistory 用于 zwatch status <名称>：该目标最近 10 条宕机/重启/手动启停记录。
func printHistory(logDir, name string) {
	fmt.Println()
	fmt.Println(bold("历史宕机/重启"))
	lines, _ := loadHistory(logDir, name, 10)
	if len(lines) == 0 {
		fmt.Println("  （暂无记录）")
		return
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}

// cmdHistory 用于 zwatch history [名称]：查看所有目标（或指定目标）的历史宕机/重启/手动启停记录。
func cmdHistory(args []string) {
	cfgPath, pos := parseCommonArgs(args)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		fail("配置有误：" + err.Error())
	}
	name := ""
	title := "历史宕机/重启（全部目标）"
	if len(pos) > 0 {
		name = pos[0]
		title = "历史宕机/重启（" + name + "）"
	}
	fmt.Println(bold(title))
	const limit = 50
	lines, total := loadHistory(cfg.Daemon.LogDir, name, limit)
	if len(lines) == 0 {
		fmt.Println("  （暂无记录）")
		return
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	if total > len(lines) {
		fmt.Printf("（仅显示最近 %d 条，共 %d 条）\n", len(lines), total)
	}
}

func printTargetDetail(t *TargetStatus) {
	fmt.Printf("%s%s", bold("目标："), bold(t.Name))
	if t.Desc != "" {
		fmt.Printf("（%s）", t.Desc)
	}
	fmt.Println()
	fmt.Printf("  状态：%s", colorStatus(t.Status, statusLabel(t.Status)))
	if t.ManualStopped && t.Status != "running" {
		fmt.Print("（手动停止）")
	}
	fmt.Println()
	alive := "✗"
	if t.Alive {
		alive = "✓"
	}
	fmt.Printf("  存活：%s\n", alive)
	if t.PID > 0 {
		fmt.Printf("  PID：%d\n", t.PID)
	} else {
		fmt.Println("  PID：-")
	}
	fmt.Printf("  重启次数：%d\n", t.Restarts)
	if t.User != "" {
		fmt.Printf("  执行用户：%s\n", t.User)
	}
	fmt.Printf("  存活判断：%s（每 %d 秒检查一次）\n", t.CheckMethods, t.IntervalSec)
	fmt.Printf("  最近检查：%s（%s）\n", formatClock(t.LastCheck), ago(t.LastCheck))
	if t.LastError != "" {
		fmt.Printf("  最近错误：%s\n", t.LastError)
	}
	if t.Detail != "" {
		fmt.Printf("  检测详情：%s\n", t.Detail)
	}
}

// cmdAction 执行 start / stop / restart。用法：zwatch start <名称> [-c 配置]
func cmdAction(kind string, args []string) {
	cfgPath, pos := parseCommonArgs(args)
	if len(pos) < 1 {
		fail(fmt.Sprintf("用法：zwatch %s <目标名称> [-c 配置文件]", kind))
	}
	msg, err := postAction(cfgPath, kind, pos[0])
	if err != nil {
		fail(err.Error())
	}
	fmt.Printf("%s %s\n", green("[完成]"), msg)
}

func cmdReload(args []string) {
	cfgPath, _ := parseCommonArgs(args)
	msg, err := postAction(cfgPath, "reload", "")
	if err != nil {
		fail(err.Error())
	}
	fmt.Printf("%s %s\n", green("[完成]"), msg)
}

func cmdShutdown(args []string) {
	cfgPath, _ := parseCommonArgs(args)
	msg, err := postAction(cfgPath, "shutdown", "")
	if err != nil {
		fail(err.Error())
	}
	fmt.Printf("%s %s\n", green("[完成]"), msg)
}

// cmdCheck 不依赖看门狗在运行，直接检查一遍配置里的目标存活状态。
func cmdCheck(args []string) {
	cfgPath, _ := parseCommonArgs(args)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		fail("配置有误：" + err.Error())
	}
	fmt.Printf("%s %s\n", bold("zwatch 配置检查"), cfgPath)
	anyDown := false
	for i := range cfg.Targets {
		t := &cfg.Targets[i]
		alive, pid, detail := checkTarget(t)
		if alive {
			fmt.Printf("  [存活] %s（pid %d）\n", t.Name, pid)
		} else {
			anyDown = true
			fmt.Printf("  [未运行] %s：%s\n", t.Name, detail)
		}
	}
	if anyDown {
		os.Exit(1)
	}
}

func cmdInit(args []string) {
	cfgPath := defaultConfigPath
	force := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			printHelp()
			os.Exit(0)
		case a == "-c" || a == "--config":
			if i+1 >= len(args) {
				fail("-c 需要一个配置文件路径")
			}
			i++
			cfgPath = args[i]
		case strings.HasPrefix(a, "-c="):
			cfgPath = strings.TrimPrefix(a, "-c=")
		case strings.HasPrefix(a, "--config="):
			cfgPath = strings.TrimPrefix(a, "--config=")
		case a == "--force" || a == "-f":
			force = true
		default:
			fail("未知参数：" + a)
		}
	}
	if _, err := os.Stat(cfgPath); err == nil && !force {
		fail(fmt.Sprintf("配置文件已存在：%s（如需覆盖加 --force）", cfgPath))
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		fail("创建目录失败：" + err.Error())
	}
	if err := os.WriteFile(cfgPath, []byte(exampleConfig), 0o644); err != nil {
		fail("写入配置失败：" + err.Error())
	}
	fmt.Printf("%s 已生成示例配置：%s\n", green("[完成]"), cfgPath)
	fmt.Println("[下一步] 按注释改好 targets，然后：zwatch run -c " + cfgPath + " -d")
}

func cmdRun(args []string) {
	cfgPath := defaultConfigPath
	background := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			printHelp()
			os.Exit(0)
		case a == "-c" || a == "--config":
			if i+1 >= len(args) {
				fail("-c 需要一个配置文件路径")
			}
			i++
			cfgPath = args[i]
		case strings.HasPrefix(a, "-c="):
			cfgPath = strings.TrimPrefix(a, "-c=")
		case strings.HasPrefix(a, "--config="):
			cfgPath = strings.TrimPrefix(a, "--config=")
		case a == "-d" || a == "--daemon":
			background = true
		case strings.HasPrefix(a, "-"):
			fail("未知参数：" + a)
		default:
			fail("多余的参数：" + a)
		}
	}
	runDaemon(cfgPath, background)
}
