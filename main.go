package main

import (
	"fmt"
	"os"
	"runtime"
)

const version = "0.1.7"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		cmdOverview()
		return
	}
	switch args[0] {
	case "help", "-h", "--help":
		printHelp()
	case "version", "--version", "-v":
		fmt.Printf("zwatch v%s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
	case "run", "daemon":
		cmdRun(args[1:])
	case "status":
		cmdStatus(args[1:])
	case "history":
		cmdHistory(args[1:])
	case "start", "stop", "restart":
		cmdAction(args[0], args[1:])
	case "reload":
		cmdReload(args[1:])
	case "shutdown":
		cmdShutdown(args[1:])
	case "check":
		cmdCheck(args[1:])
	case "init":
		cmdInit(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "%s 未知命令：%s\n[建议] 运行 zwatch help 查看用法\n", red("[错误]"), args[0])
		os.Exit(2)
	}
}
