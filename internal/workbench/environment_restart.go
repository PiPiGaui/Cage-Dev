package workbench

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sylvinus/agent-vm/internal/containerenv"
	"github.com/sylvinus/agent-vm/internal/guestos"
)

const environmentRestartKind = "environment-restart"

type environmentRestartJob struct {
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
	Kind      string `json:"kind"`
	Running   bool   `json:"running"`
	Message   string `json:"message"`
	Error     string `json:"error,omitempty"`
	Canceled  bool   `json:"canceled,omitempty"`
}

func restartJobView(job Job) *environmentRestartJob {
	if job.Kind != environmentRestartKind {
		return nil
	}
	return &environmentRestartJob{ID: job.ID, RequestID: job.Target, Kind: job.Kind, Running: job.Running, Message: job.Message, Error: job.Error, Canceled: job.Canceled}
}

// Retain recent restart receipts when background jobs replace the current job.
// A retry from a phone lost in transit must not reboot the guest again.
func (m *jobManager) rememberReplacedRestartLocked(job Job) {
	if job.Kind != environmentRestartKind {
		return
	}
	job.Log = ""
	job.SetupProgress = nil
	const retained = 32
	if len(m.restartReceipts) == retained {
		copy(m.restartReceipts, m.restartReceipts[1:])
		m.restartReceipts = m.restartReceipts[:retained-1]
	}
	m.restartReceipts = append(m.restartReceipts, job)
}

func (m *jobManager) restartReceiptLocked(requestID string) (Job, bool) {
	if m.state.Kind == environmentRestartKind && (requestID == "" || requestID == m.state.Target) {
		return m.state, true
	}
	for i := len(m.restartReceipts) - 1; i >= 0; i-- {
		job := m.restartReceipts[i]
		if requestID == "" || requestID == job.Target {
			return job, true
		}
	}
	return Job{}, false
}

func (s *Server) environmentRestart(w http.ResponseWriter, r *http.Request) {
	mobile := strings.HasPrefix(r.URL.Path, "/api/mobile/cli/")
	if mobile {
		if s.pairedActionPhone(r) == nil {
			http.Error(w, "请从已配对手机进入", http.StatusForbidden)
			return
		}
	} else if !s.hasTrustedView(r) {
		http.Error(w, "请在本机 Cage 工作台操作", http.StatusForbidden)
		return
	}
	requestID := ""
	if r.Method == http.MethodPost {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if !mobileID(in.RequestID) {
			http.Error(w, "重启请求编号无效", http.StatusBadRequest)
			return
		}
		requestID = in.RequestID
		initiator := requestInitiator(r)
		if mobile {
			initiator = "mobile"
		}
		_, err := s.submitJobWithInitiatorTarget(initiator, environmentRestartKind, requestID, s.restartExistingEnvironment)
		if err != nil {
			code := http.StatusConflict
			if errors.Is(err, errJobsClosed) {
				code = http.StatusServiceUnavailable
			}
			http.Error(w, err.Error(), code)
			return
		}
	}
	s.jobs.mu.Lock()
	job, _ := s.jobs.restartReceiptLocked(requestID)
	busy := s.jobs.state.Running
	s.jobs.mu.Unlock()
	running := s.vmRunning()
	s.mu.Lock()
	ready, paused, open := s.ready, s.networkPaused, s.networkOpenLocked(time.Now())
	s.mu.Unlock()
	jsonReply(w, map[string]any{"ready": ready, "vm_running": running, "network_open": open, "network_paused": paused, "busy": busy, "job": restartJobView(job)})
}

func (s *Server) restartExistingEnvironment() error {
	if err := s.requireStorageReady(); err != nil {
		return err
	}
	pending, err := guestos.LoadInstallation(s.profile)
	if err != nil {
		return err
	}
	if pending != nil {
		return errors.New("请先在电脑端完成当前环境安装")
	}
	if _, err = s.installedLinuxSystem(); err != nil {
		return err
	}
	// A base image is not a deployed VM. Restart only the existing instance.
	if containerenv.Configured(s.profile) {
		if !s.environmentPrepared() {
			return errors.New("没有可重启的现有环境")
		}
	} else if !limaInstanceReady(s.instanceDir()) {
		return errors.New("没有可重启的现有环境")
	}
	if s.vmRunning() {
		if err = s.hookStopEnv(); err != nil {
			return err
		}
	}
	execution := s.jobs.execution()
	if err = execution.ctx.Err(); err != nil {
		return err
	}
	// A later explicit pause wins over the check requested by this click.
	if err = s.resumeNetworkIntentAt(execution.pauseVersion); err != nil {
		return err
	}
	return s.hookStartEnv(true)
}
