package workbench

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/sylvinus/agent-vm/internal/desktop"
)

type phoneDecision struct {
	Scope    desktop.Scope
	Answered bool
}
type phoneHostPrompt struct {
	ID      string               `json:"id"`
	Prompt  remoteApprovalPrompt `json:"prompt"`
	Expires time.Time            `json:"expires"`
	channel chan phoneDecision
	context context.Context
}
type mobileHostOperations struct {
	rulesMu sync.Mutex
	mu      sync.Mutex
	pending map[string]*phoneHostPrompt
}

// All phone operations require both the request's unlock epoch and the
// authenticated room belonging to a currently paired device.
func (s *Server) pairedActionPhone(r *http.Request) *phoneSlot {
	epoch, _ := r.Context().Value(accountEpochKey{}).(context.Context)
	if epoch == nil || epoch.Err() != nil || r.Context().Err() != nil {
		return nil
	}
	s.phones.mu.Lock()
	defer s.phones.mu.Unlock()
	return s.phones.matchPhoneLocked(r)
}

func (s *Server) hasConnectedPhone() bool {
	p := &s.phones
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	for _, slot := range p.slots {
		if slot.roomCtx != nil && slot.roomCtx.Err() == nil {
			return true
		}
	}
	return false
}
func (s *Server) offerHostPrompt(ctx context.Context, prompt remoteApprovalPrompt, native func(context.Context) (desktop.Scope, bool)) (desktop.Scope, bool) {
	epoch, unlocked := s.account.accessFor(false, true)
	if !unlocked || !s.hasConnectedPhone() {
		return native(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(epoch, cancel)
	defer stop()
	defer cancel()
	deadline, _ := ctx.Deadline()
	h := &s.mobileHostOps
	slot := &phoneHostPrompt{ID: randomToken()[:24], Prompt: prompt, Expires: deadline, context: ctx, channel: make(chan phoneDecision, 1)}
	h.mu.Lock()
	if h.pending == nil {
		h.pending = map[string]*phoneHostPrompt{}
	}
	h.pending[slot.ID] = slot
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.pending, slot.ID); h.mu.Unlock() }()
	go func() {
		scope, ok := native(ctx)
		if ok {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.pending[slot.ID] == slot && ctx.Err() == nil {
				delete(h.pending, slot.ID)
				slot.channel <- phoneDecision{scope, true}
			}
		}
	}()
	select {
	case v := <-slot.channel:
		return v.Scope, v.Answered
	case <-ctx.Done():
		return desktop.Deny, false
	}
}

type mobileHostPlugin struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Enabled bool     `json:"enabled"`
	Loaded  bool     `json:"loaded"`
	Tools   []string `json:"tools"`
}

func (s *Server) mobileHostPlugins(w http.ResponseWriter, r *http.Request) {
	phone := s.pairedActionPhone(r)
	if phone == nil {
		http.Error(w, "设备授权已结束", 403)
		return
	}
	var in struct {
		Action  string
		Plugin  string
		Enabled *bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Action == "clearRules" {
		s.revokePhoneRules(w, r, phone.record.ID)
		return
	}
	if in.Action == "toggle" {
		if in.Enabled == nil || in.Plugin == "" {
			http.Error(w, "请选择插件", 400)
			return
		}
		if !s.op.TryLock() {
			http.Error(w, "另一个操作正在进行", 409)
			return
		}
		defer s.op.Unlock()
		if s.pairedActionPhone(r) != phone {
			http.Error(w, "设备授权已结束", 403)
			return
		}
		if err := s.setHostPluginOn(in.Plugin, *in.Enabled); err != nil {
			requestError(w, err)
			return
		}
		s.closeHostTools()
		s.ensureHostTools()
	} else if in.Action != "list" {
		http.Error(w, "无效操作", 400)
		return
	}
	view := s.hostToolsView()
	items := []mobileHostPlugin{}
	for _, p := range view.Plugins {
		tools := []string{}
		for _, t := range p.Tools {
			if !t.PageOnly {
				tools = append(tools, t.Name)
			}
		}
		items = append(items, mobileHostPlugin{p.Name, p.DisplayName, p.Enabled, p.Loaded, tools})
	}
	jsonReply(w, map[string]any{"enabled": view.Enabled, "approve": true, "manage": true, "plugins": items})
}
func (s *Server) mobileHostApproval(w http.ResponseWriter, r *http.Request) {
	if s.pairedActionPhone(r) == nil {
		http.Error(w, "设备授权已结束", 403)
		return
	}
	var in struct{ Action, ID, Scope string }
	if !readJSON(w, r, &in) {
		return
	}
	h := &s.mobileHostOps
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.pairedActionPhone(r) == nil {
		http.Error(w, "设备授权已结束", http.StatusForbidden)
		return
	}
	if in.Action == "list" {
		items := []*phoneHostPrompt{}
		for _, p := range h.pending {
			if p.context.Err() == nil {
				items = append(items, p)
			}
		}
		jsonReply(w, map[string]any{"granted": true, "pending": items})
		return
	}
	if in.Action != "reply" {
		http.Error(w, "无效操作", http.StatusBadRequest)
		return
	}
	p := h.pending[in.ID]
	if p == nil || p.context.Err() != nil {
		http.Error(w, "请求已结束", 409)
		return
	}
	answer := desktop.Deny
	switch in.Scope {
	case "once":
		answer = desktop.Once
	case "deny":
	case "project":
		if p.Prompt.Kind != "command" || p.Prompt.Project == "" {
			http.Error(w, "缺少可核验的项目归属", 400)
			return
		}
		answer = desktop.Always
	default:
		http.Error(w, "范围无效", 400)
		return
	}
	select {
	case p.channel <- phoneDecision{answer, true}:
		delete(h.pending, in.ID)
		jsonReply(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "审批已处理", 409)
	}
}
func (s *Server) devHostRoutes(mux routeRegistrar) {
	mux.HandleFunc("POST /api/mobile/cli/sessions/{id}/mcp-rule", s.mobileApprovalRule)
	mux.HandleFunc("POST /api/mobile/cli/host-plugins", s.mobileHostPlugins)
	mux.HandleFunc("POST /api/mobile/cli/host-approval", s.mobileHostApproval)
}
