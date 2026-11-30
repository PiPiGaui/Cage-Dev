package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"al.essio.dev/pkg/shellescape"
)

// The shared terminal's Channels input accepts only text. Reserve its CLI
// history, deliver a native user message on stdin, then let the workbench
// reconnect the original terminal to the very same Claude session.
func (s *Server) sendNativeTerminalAttachments(ctx context.Context, view mobileSession, id, prompt string, attachments []phoneMessageAttachment, sendNow bool) (mobileSession, error) {
	var empty mobileSession
	s.mobileConnectMu.Lock()
	defer s.mobileConnectMu.Unlock()
	if !s.op.TryLock() {
		return empty, errTerminalBusy
	}
	defer s.op.Unlock()
	m := &s.mobileCLI
	m.mu.Lock()
	rec, err := m.record(s.profile, view.ID)
	if err != nil {
		m.mu.Unlock()
		return empty, err
	}
	ownerID, connection := rec.TerminalID, rec.Connection
	busy := rec.Archived || rec.Deleted || rec.Paused || rec.Active || m.active[view.ID] != nil || !rec.Terminal || rec.Switch != nil && rec.Switch.Phase != "completed"
	m.mu.Unlock()
	if busy || view.Active {
		if sendNow {
			return empty, errors.New("当前轮仍在运行，附件保留在队列，空闲时可发送")
		}
		return empty, errors.New("请等待当前轮和授权完成，附件已保留")
	}
	owner := s.terminals.get(ownerID)
	if connection == "" {
		return empty, errors.New("请先连接此 Claude Code 终端，附件已保留")
	}
	if owner != nil {
		owner.mu.Lock()
		match := !owner.closed && !owner.conversationEnded && owner.kind == "claude" && !owner.paused && owner.workspace == rec.Workspace && owner.sharedID == view.ID && owner.connectionID == connection
		owner.mu.Unlock()
		if !match {
			return empty, errors.New("此终端的会话归属已变化")
		}
	}
	selection, launcher, runner, err := s.prepareMobileLaunch(rec)
	if err != nil {
		return empty, err
	}
	fence := newMobileControlFence(rec)
	query := map[string]any{"cli_id": fence.CLIID, "workspace": fence.Workspace, "config": fence.Config, "connection": fence.Connection, "fence": fence.ID}
	managed := launcher == "claude" && selection.Subject != "" && selection.GuestID != ""
	if managed {
		query["source_subject"] = selection.Subject
	}
	if err = s.runCLIChannel(ctx, "controls-fence", query, &fence.Reply); err != nil {
		return empty, err
	}
	if !fence.Reply.OK {
		return empty, errors.New(fence.Reply.Error)
	}
	defer func() {
		var ignored struct{ OK bool }
		_ = s.runCLIChannel(s.lifetimeContext(), "controls-unfence", fence, &ignored)
	}()
	// Existing, unmanaged sessions require their original mobile provider
	// binding. A managed subscription also carries a guest-verified original
	// subject in the fenced terminal. Register it through the same verifier
	// before releasing the old PTY, then check the established resume binding.
	if managed {
		if err = s.verifyNativeAttachmentIdentity(ctx, rec, selection, launcher, false); err != nil {
			return empty, err
		}
	}
	if err = s.verifyNativeAttachmentIdentity(ctx, rec, selection, launcher, true); err != nil {
		return empty, err
	}
	s.account.mu.Lock()
	authorized := s.mobileAuthorized(ctx)
	s.account.mu.Unlock()
	if !authorized {
		return empty, errMobileLocked
	}
	if err = s.releaseFencedTerminal(ctx, fence, owner); err != nil {
		return empty, err
	}
	m.mu.Lock()
	rec, err = m.record(s.profile, view.ID)
	if err == nil && (rec.Deleted || rec.Archived || rec.CLIID != fence.CLIID || rec.Connection != connection || m.active[view.ID] != nil) {
		err = errors.New("会话已变化，附件已保留")
	}
	if err == nil {
		rec.NativeAttachmentHandoff = true
		rec.Terminal, rec.TerminalRunning, rec.Active = false, false, false
		rec.TerminalID, rec.Connection = "", ""
		rec.CanSend = nil
		rec.changed()
		err = writePrivate(mobileRecordPath(s.profile, view.ID), rec)
	}
	m.mu.Unlock()
	if err != nil {
		return empty, err
	}
	return s.admitMobileTurn(ctx, rec, id, prompt, attachments, selection, launcher, runner)
}

func (s *Server) verifyNativeAttachmentIdentity(ctx context.Context, record *mobileRecord, selection claudeSelection, launcher string, resume bool) error {
	prefix, err := mobileLaunchArgs(launcher, selection)
	if err != nil {
		return err
	}
	flag := "--session-id"
	if resume {
		flag = "--resume"
	}
	args := mobileIdentityCommand(prefix, []string{"--cage-verify", "--setting-sources", "user", flag, record.CLIID})
	body := "exec 1>&3 3>&-; cd -- " + shellescape.Quote(guestPath(record.Workspace)) + " && exec " + shellescape.QuoteCommand(args)
	command := "exec /bin/bash -c " + shellescape.Quote("exec 3>&1 1>&2; exec /bin/bash -lc "+shellescape.Quote(body))
	check, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command, err = s.routeAccountCommand(check, selection.ID, command)
	if err != nil {
		return err
	}
	cmd := s.sshCommand(check, "-T", s.sshTarget(), "--", command)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	b, err := cmd.Output()
	var result struct {
		Config string `json:"config"`
	}
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &result) != nil || result.Config == "" || result.Config != record.GuestConfig {
		return errors.New("无法核实此会话原先的账号和服务，附件仍在手机")
	}
	return nil
}
