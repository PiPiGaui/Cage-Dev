package workbench

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"
)

type sessionControlValues struct {
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	Ultracode  string `json:"ultracode,omitempty"`
	Fast       *bool  `json:"fast,omitempty"`
	Permission string `json:"permission,omitempty"`
}

func (v sessionControlValues) validPreferences() bool {
	return slices.Contains([]string{"", "opus", "sonnet", "haiku", "fable"}, v.Model) &&
		slices.Contains([]string{"", "low", "medium", "high", "xhigh", "max"}, v.Effort) &&
		slices.Contains([]string{"", "manual", "plan", "acceptEdits", "auto", "bypassPermissions"}, v.Permission) &&
		slices.Contains([]string{"", "inherit", "on", "off"}, v.Ultracode)
}

func (v sessionControlValues) withPrevious(previous sessionControlValues) sessionControlValues {
	switch v.Ultracode {
	case "": // Older phones send only the original four fields.
		v.Ultracode = previous.Ultracode
	case "inherit":
		v.Ultracode = ""
	}
	return v
}

// Apply validated startup options to the same Claude CLI UUID. Fence its
// mobile channel and prompt hook before releasing an owned, idle terminal.
func (s *Server) mobileSessionControls(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需要当前配对手机的连接", 403)
		return
	}
	var in struct {
		Terminal   string               `json:"terminal_id"`
		Connection string               `json:"settings_connection"`
		Settings   sessionControlValues `json:"settings"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !in.Settings.validPreferences() || (in.Terminal == "" && in.Connection == "") {
		http.Error(w, "无效的会话设置或终端编号", http.StatusBadRequest)
		return
	}
	s.mobileConnectMu.Lock()
	defer s.mobileConnectMu.Unlock()
	if !s.op.TryLock() {
		http.Error(w, "环境正在处理其他操作，请稍后重试", http.StatusConflict)
		return
	}
	defer s.op.Unlock()
	view, ok := s.authorizedMobileSession(w, r)
	if !ok {
		return
	}
	if view.Active || view.Paused || !view.TerminalAvailable || view.CanSend == nil || !*view.CanSend ||
		view.AccountSwitch != nil && view.AccountSwitch.Phase != "completed" {
		http.Error(w, "请等待当前轮结束、审批完成并恢复连接后重试", http.StatusConflict)
		return
	}
	m := &s.mobileCLI
	m.mu.Lock()
	rec, err := m.record(s.profile, view.ID)
	m.mu.Unlock()
	if err != nil || !rec.Terminal || rec.Archived || rec.Deleted || rec.Connection == "" ||
		(in.Connection != "" && in.Connection != rec.Connection) || (in.Connection == "" && in.Terminal != rec.TerminalID) {
		http.Error(w, "此会话的终端连接已更新，请核对当前设置后重试", http.StatusConflict)
		return
	}
	// A phone can keep using a managed guest channel after its Mac PTY is
	// gone. The guest fence below verifies the actual process in both cases.
	owner := s.terminals.get(rec.TerminalID)
	if owner == nil {
		owner = s.terminals.forConversation(rec.Connection)
	}
	if owner != nil {
		owner.mu.Lock()
		match := owner.sharedID == rec.ID && owner.connectionID == rec.Connection && owner.workspace == rec.Workspace && owner.kind == "claude"
		owner.mu.Unlock()
		if !match {
			http.Error(w, "终端与当前会话的绑定已变化，请重新读取设置", http.StatusConflict)
			return
		}
	} else if err = s.terminals.canStart(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	fence := newMobileControlFence(rec)
	if err := s.runCLIChannel(r.Context(), "controls-fence", fence, &fence.Reply); err != nil || !fence.Reply.OK {
		message := fence.Reply.Error
		if message == "" {
			message = "无法确认终端空闲，请稍后重试"
		}
		http.Error(w, message, 409)
		return
	}
	// Drop the fence on failure without removing any handoff data.
	defer func() {
		var reply struct{ OK bool }
		_ = s.runCLIChannel(s.lifetimeContext(), "controls-unfence", fence, &reply)
	}()
	s.account.mu.Lock()
	if !s.mobileAuthorized(r.Context()) {
		s.account.mu.Unlock()
		http.Error(w, errMobileLocked.Error(), 423)
		return
	}
	m.mu.Lock()
	rec, err = m.record(s.profile, view.ID)
	if err == nil && (rec.CLIID != fence.CLIID || rec.GuestConfig != fence.Config || rec.GuestWorkspace != fence.Workspace || rec.Connection != fence.Connection || rec.Deleted || rec.Archived) {
		err = errors.New("会话归属已变化")
	}
	if err == nil {
		rec.PreferredControls = in.Settings.withPrevious(rec.PreferredControls)
		rec.changed()
		err = writePrivate(mobileRecordPath(s.profile, rec.ID), rec)
	}
	m.mu.Unlock()
	if err != nil {
		s.account.mu.Unlock()
		http.Error(w, "保存会话设置失败", 500)
		return
	}
	s.account.mu.Unlock()
	if err = s.releaseFencedTerminal(r.Context(), fence, owner); err != nil {
		http.Error(w, "启动设置已保存，重连未完成："+err.Error(), http.StatusConflict)
		return
	}
	next, err := s.createTerminalLocked(terminalRequest{Workspace: rec.Workspace, Kind: "claude", sharedID: rec.ID, requestContext: r.Context()})
	if err != nil {
		http.Error(w, "启动设置已保存，恢复当前会话失败："+err.Error(), http.StatusConflict)
		return
	}
	next.mu.Lock()
	connection := next.connectionID
	next.mu.Unlock()
	jsonReply(w, map[string]any{"reconnected": true, "settings_connection": connection})
}

func (s *Server) releaseFencedTerminal(ctx context.Context, fence *mobileControlFence, owner *terminalSession) error {
	var released struct {
		OK    bool
		Error string
	}
	if err := s.runCLIChannel(ctx, "release-native-source", fence, &released); err != nil {
		return err
	}
	if !released.OK {
		return errors.New(released.Error)
	}
	if owner != nil {
		s.terminals.remove(owner.id)
	}
	var state struct{ Running bool }
	for i := 0; i < 25; i++ {
		if err := s.runCLIChannel(ctx, "active", map[string]any{"cli_id": fence.CLIID, "config": fence.Config}, &state); err != nil {
			return err
		}
		if !state.Running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return errors.New("原终端仍在退出，请稍后重试")
}

type mobileControlFence struct {
	CLIID      string `json:"cli_id"`
	Connection string `json:"connection"`
	Workspace  string `json:"workspace"`
	Config     string `json:"config"`
	ID         string `json:"fence"`
	Reply      struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	} `json:"-"`
}

func newMobileControlFence(r *mobileRecord) *mobileControlFence {
	return &mobileControlFence{CLIID: r.CLIID, Connection: r.Connection, Workspace: r.GuestWorkspace, Config: r.GuestConfig, ID: randomToken()}
}
