package xray

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"vpnpanel/internal/assignment"
	"vpnpanel/internal/logbook"
	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
)

type Status struct {
	Enabled    bool   `json:"enabled"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	TemplateID string `json:"template_id"`
}
type Runtime struct {
	mu      sync.Mutex
	status  Status
	db      *sql.DB
	changed chan struct{}
	Logs    logbook.Buffer
}

func (runtime *Runtime) Status() Status {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.status
}

func NewRuntime(db *sql.DB) (*Runtime, error) {
	r := &Runtime{db: db, changed: make(chan struct{}, 1), status: Status{State: "not_configured"}}
	if err := db.QueryRow("SELECT enabled FROM xray_control WHERE id=1").Scan(&r.status.Enabled); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Runtime) SetEnabled(ctx context.Context, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.db.ExecContext(ctx, "UPDATE xray_control SET enabled=? WHERE id=1", enabled); err != nil {
		return err
	}
	r.status.Enabled = enabled
	select {
	case r.changed <- struct{}{}:
	default:
	}
	return nil
}

func (runtime *Runtime) Run(ctx context.Context, s *store.Store, binary, dir string, collector *Collector, meter *metrics.ProviderMeter) {
	releaseThread := bindXraySupervisor()
	defer releaseThread()
	var process *exec.Cmd
	var exited chan error
	var activeHash [32]byte
	var activePath string
	var activeBody []byte
	stop := func() {
		if process != nil {
			collector.pollMu.Lock()
			defer collector.pollMu.Unlock()
			collector.beforeStop(s)
			_ = process.Process.Kill()
			<-exited
			process = nil
		}
	}
	defer func() {
		stop()
		if activePath != "" {
			_ = os.Remove(activePath)
		}
	}()
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		state, body := assignment.ActiveConfig(ctx, s)
		status := Status{State: "unassigned", TemplateID: state.TemplateID, Error: state.Error}
		if process != nil {
			select {
			case err := <-exited:
				process = nil
				status.Error = fmt.Sprintf("Xray завершился: %v", err)
			default:
			}
		}
		switch {
		case !runtime.Status().Enabled:
			stop()
			status.State = "disabled"
			status.Error = ""
		case binary != "" && meter.Blocked():
			stop()
			status.State = "quota_exceeded"
			status.Error = ""
		case state.TemplateID == "" && state.Error != "":
			status.State = "error"
		case state.TemplateID == "":
			stop()
		case !state.Ready:
			stop()
			status.State = "waiting"
		case binary == "":
			status.State = "not_configured"
		default:
			hash := sha256.Sum256(body)
			if hash == activeHash && process != nil {
				status.State = "running"
			} else {
				path, err := validateXray(ctx, binary, dir, body)
				if err != nil {
					stop()
					status.State = "error"
					status.Error = err.Error()
				} else if process != nil && applyUsers(ctx, binary, collector.Address(), activeBody, body) {
					_ = os.Remove(activePath)
					activePath, activeHash, activeBody = path, hash, body
					status.State = "running"
				} else {
					previousPath := activePath
					stop()
					if ctx.Err() != nil || meter.Blocked() || !runtime.Status().Enabled {
						_ = os.Remove(path)
						if ctx.Err() != nil {
							return
						}
						continue
					}
					// stop collects the last counters before terminating the child.
					command := exec.Command(binary, "run", "-config", path)
					configureManagedXray(command)
					command.Stdout = runtime.Logs.Writer("Xray")
					command.Stderr = command.Stdout
					if err = command.Start(); err != nil {
						status.State = "error"
						status.Error = err.Error()
						_ = os.Remove(path)
					} else {
						process = command
						exited = make(chan error, 1)
						done := exited
						go func() { done <- command.Wait() }()
						activePath, activeHash, activeBody = path, hash, body
						status.State = "running"
						if previousPath != "" {
							_ = os.Remove(previousPath)
						}
					}
				}
			}
		}
		runtime.mu.Lock()
		status.Enabled = runtime.status.Enabled
		if runtime.status.State != status.State || runtime.status.Error != status.Error {
			runtime.Logs.Add("Xray", status.State+" "+status.Error)
		}
		runtime.status = status
		runtime.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-runtime.changed:
		case <-meter.Changed():
		case <-ticker.C:
		}
	}
}

func validateXray(ctx context.Context, binary, dir string, body []byte) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "xray-*.json")
	if err != nil {
		return "", err
	}
	path, _ := filepath.Abs(file.Name())
	if _, err = file.Write(body); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	if err = file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	validation, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(validation, binary, "run", "-test", "-config", path).CombinedOutput(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("проверка Xray: %s (%w)", string(output), err)
	}
	return path, nil
}
