package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"sort"
	"sync"
	"unicode/utf8"
)

// PTYs belong to a pairing, so a phone can reconnect while the shell runs.
// Removing the pairing cancels its lifetime and reaps its PTYs.
type phoneShellGroup struct {
	ctx     context.Context
	mu      sync.Mutex
	entries map[string]*phoneShell
}

type phoneShell struct {
	pty       *terminalSession
	inputSeq  uint64
	lastInput [32]byte
}

func newPhoneShellGroup(lifetime context.Context, manager *terminalManager) *phoneShellGroup {
	g := &phoneShellGroup{ctx: lifetime, entries: map[string]*phoneShell{}}
	context.AfterFunc(lifetime, func() {
		g.mu.Lock()
		entries := g.entries
		g.entries = nil
		g.mu.Unlock()
		for _, entry := range entries {
			manager.remove(entry.pty.id)
		}
	})
	return g
}

type phoneShellRequest struct {
	Action    string `json:"action"`
	Workspace string `json:"workspace"`
	ID        string `json:"id"`
	Offset    uint64 `json:"offset"`
	Seq       uint64 `json:"seq"`
	Data      string `json:"data"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
}

type phoneShellSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Order int    `json:"order"`
	Ended bool   `json:"ended"`
	Seq   uint64 `json:"seq"`
}

func (sh *phoneShell) summary(id string) phoneShellSummary {
	t := sh.pty
	t.mu.Lock()
	defer t.mu.Unlock()
	return phoneShellSummary{ID: id, Title: t.title, Order: t.creationOrder, Ended: t.closed, Seq: sh.inputSeq}
}

// Each input must acknowledge its sequence before the next input is sent.
// Retrying the same input after a transport interruption cannot execute it twice.
func (sh *phoneShell) input(ctx context.Context, seq uint64, data string) error {
	if seq == 0 || len(data) == 0 || len(data) > 16<<10 || !utf8.ValidString(data) {
		return errors.New("无效的终端输入")
	}
	hash := sha256.Sum256([]byte(data))
	if seq == sh.inputSeq && hash == sh.lastInput {
		return nil
	}
	if seq != sh.inputSeq+1 {
		return errors.New("终端输入顺序已变化，请重新打开终端并核对输出")
	}
	if err := sh.pty.enqueueInputWait(ctx, data, terminalInputWait); err != nil {
		return err
	}
	sh.inputSeq = seq
	sh.lastInput = hash
	return nil
}

type phoneShellOutput struct {
	Data  []byte `json:"data"`
	Start uint64 `json:"start"`
	Next  uint64 `json:"next"`
	End   uint64 `json:"end"`
	Ended bool   `json:"ended"`
	Seq   uint64 `json:"seq"`
}

func (sh *phoneShell) output(after uint64) phoneShellOutput {
	t := sh.pty
	t.mu.Lock()
	defer t.mu.Unlock()
	first := t.outputEnd - uint64(len(t.history))
	if after < first || after > t.outputEnd {
		after = first
	}
	next := min(t.outputEnd, after+64<<10)
	return phoneShellOutput{Data: bytes.Clone(t.history[after-first : next-first]), Start: after, Next: next, End: t.outputEnd, Ended: t.closed, Seq: sh.inputSeq}
}

func (s *Server) mobileShell(w http.ResponseWriter, r *http.Request) {
	slot := s.pairedActionPhone(r)
	if slot == nil || slot.shells == nil {
		http.Error(w, "需要当前配对手机的连接", http.StatusForbidden)
		return
	}
	group := slot.shells
	var in phoneShellRequest
	if !readJSON(w, r, &in, 70<<10) {
		return
	}
	if in.Workspace == "" {
		http.Error(w, "请选择已授权的项目", 400)
		return
	}
	workspace, err := s.projectWorkspace(in.Workspace)
	if err != nil {
		http.Error(w, "项目未授权或已移除", 403)
		return
	}
	group.mu.Lock()
	defer group.mu.Unlock()
	if group.ctx.Err() != nil || r.Context().Err() != nil {
		http.Error(w, "手机终端授权已经结束", 403)
		return
	}
	switch in.Action {
	case "list":
		list := make([]phoneShellSummary, 0)
		for id, sh := range group.entries {
			t := sh.pty
			t.mu.Lock()
			dismissed := t.dismissed
			t.mu.Unlock()
			if dismissed || s.terminals.get(t.id) != t {
				delete(group.entries, id)
				continue
			}
			if t.workspace == workspace {
				list = append(list, sh.summary(id))
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Order < list[j].Order })
		jsonReply(w, map[string]any{"shells": list})
		return
	}
	if !mobileID(in.ID) {
		http.Error(w, "无效的手机终端编号", 400)
		return
	}
	sh := group.entries[in.ID]
	if sh != nil && sh.pty.workspace != workspace {
		http.NotFound(w, r)
		return
	}
	if in.Action == "create" {
		if sh == nil {
			// Devices may not choose kind, account, shell command, or host path.
			t, err := s.createTerminal(terminalRequest{Kind: "shell", Workspace: workspace, requestContext: r.Context()})
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			if group.ctx.Err() != nil || r.Context().Err() != nil {
				s.terminals.remove(t.id)
				http.Error(w, "手机终端连接已经结束", 403)
				return
			}
			sh = &phoneShell{pty: t}
			group.entries[in.ID] = sh
		}
		jsonReply(w, sh.summary(in.ID))
		return
	}
	if in.Action == "close" {
		if sh != nil {
			delete(group.entries, in.ID)
			s.terminals.remove(sh.pty.id)
		}
		jsonReply(w, map[string]bool{"ok": true})
		return
	}
	if sh == nil || s.terminals.get(sh.pty.id) != sh.pty {
		http.NotFound(w, r)
		return
	}
	switch in.Action {
	case "read":
		jsonReply(w, sh.output(in.Offset))
	case "input":
		if err := sh.input(r.Context(), in.Seq, in.Data); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		jsonReply(w, sh.summary(in.ID))
	case "resize":
		if in.Cols <= 1 || in.Rows <= 1 || in.Cols >= 600 || in.Rows >= 400 {
			http.Error(w, "终端尺寸无效", 400)
			return
		}
		if err := sh.pty.file.Resize(in.Cols, in.Rows); err != nil {
			http.Error(w, "终端已结束", 409)
			return
		}
		jsonReply(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "不支持的终端操作", 400)
	}
}
