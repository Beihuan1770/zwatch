package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// httpServerCloser 抽象 *http.Server，方便 daemon.go 引用。
type httpServerCloser interface {
	Close() error
}

type TargetStatus struct {
	Name          string    `json:"name"`
	Desc          string    `json:"desc"`
	Status        string    `json:"status"`
	Alive         bool      `json:"alive"`
	PID           int       `json:"pid"`
	Restarts      int       `json:"restarts"`
	LastCheck     time.Time `json:"last_check"`
	LastChange    time.Time `json:"last_change"`
	LastStart     time.Time `json:"last_start"`
	NextAttempt   time.Time `json:"next_attempt,omitempty"`
	LastError     string    `json:"last_error"`
	Detail        string    `json:"detail"`
	CheckMethods  string    `json:"check_methods"`
	IntervalSec   int       `json:"interval_seconds"`
	User          string    `json:"user,omitempty"`
	ManualStopped bool      `json:"manual_stopped"`
}

type StatusResponse struct {
	OK         bool           `json:"ok"`
	DaemonPID  int            `json:"daemon_pid"`
	StartedAt  time.Time      `json:"started_at"`
	ConfigPath string         `json:"config_path"`
	LogDir     string         `json:"log_dir"`
	RunDir     string         `json:"run_dir"`
	Now        time.Time      `json:"now"`
	Targets    []TargetStatus `json:"targets"`
}

type apiResponse struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func (d *Daemon) startServer() error {
	sock := d.cfg.Daemon.Socket
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	_ = os.Chmod(sock, 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc("/status", d.handleStatus)
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) { d.handleAction(w, r, "start") })
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) { d.handleAction(w, r, "stop") })
	mux.HandleFunc("/restart", func(w http.ResponseWriter, r *http.Request) { d.handleAction(w, r, "restart") })
	mux.HandleFunc("/reload", d.handleReload)
	mux.HandleFunc("/shutdown", d.handleShutdown)
	srv := &http.Server{Handler: mux}
	d.httpSrv = srv
	go func() { _ = srv.Serve(ln) }()
	return nil
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	resp := d.statusLocked()
	d.mu.Unlock()
	writeJSON(w, resp)
}

func (d *Daemon) handleAction(w http.ResponseWriter, r *http.Request, kind string) {
	name := r.URL.Query().Get("name")
	if name == "" {
		writeJSON(w, apiResponse{OK: false, Message: "缺少 name 参数"})
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.targets[name]
	if rt == nil {
		writeJSON(w, apiResponse{OK: false, Message: "没有这个目标：" + name})
		return
	}
	var msg string
	switch kind {
	case "start":
		msg = d.startTargetLocked(rt, "manual_start")
	case "stop":
		msg = d.stopTargetLocked(rt, "manual_stop")
	case "restart":
		msg = d.restartTargetLocked(rt)
	}
	writeJSON(w, apiResponse{OK: true, Message: msg})
}

func (d *Daemon) handleReload(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	msg := d.reloadLocked()
	d.mu.Unlock()
	writeJSON(w, apiResponse{OK: !strings.HasPrefix(msg, "重载失败"), Message: msg})
}

func (d *Daemon) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, apiResponse{OK: true, Message: "看门狗即将退出（被守护的进程不受影响）"})
	d.shutdownOnce.Do(func() { close(d.shutdownCh) })
}
