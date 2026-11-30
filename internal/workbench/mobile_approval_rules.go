package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type phoneToolRule struct {
	Device    string `json:"device"`
	Account   string `json:"account"`
	Workspace string `json:"workspace"`
	Session   string `json:"session,omitempty"`
	Plugin    string `json:"plugin"`
	Signature string `json:"signature"`
}

func (s *Server) phoneRuleFile() string { return filepath.Join(s.profile, "phone-tool-rules.json") }
func (s *Server) loadPhoneRules() ([]phoneToolRule, error) {
	b, e := os.ReadFile(s.phoneRuleFile())
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var rows []phoneToolRule
	e = json.Unmarshal(b, &rows)
	return rows, e
}
func (s *Server) boundToolRule(view mobileSession, turnID, id, device string) (phoneToolRule, bool) {
	if device == "" || view.Archived || view.Paused || view.AccountID == "" || len(view.Turns) == 0 {
		return phoneToolRule{}, false
	}
	t := view.Turns[len(view.Turns)-1]
	a := t.Approval
	if t.ID != turnID || t.Status != "running" || a == nil || a.ID != id || a.Preview {
		return phoneToolRule{}, false
	}
	tool, ok := strings.CutPrefix(a.Tool, "mcp__computer__")
	if !ok || tool == workspaceControlManageTool || tool == workspaceControlPreferencesTool {
		return phoneToolRule{}, false
	}
	// Read identity and scope from the host's session record and plugin manifest.
	// A changed tool surface invalidates the old decision.
	for _, p := range s.hostToolsView().Plugins {
		if !p.Enabled || !p.Loaded {
			continue
		}
		for _, item := range p.Tools {
			if !item.PageOnly && item.Name == tool {
				surface, _ := json.Marshal([]any{p.Version, p.Permissions, p.Tools})
				sum := sha256.Sum256(surface)
				return phoneToolRule{device, view.AccountID, view.Workspace, view.ID, p.Name, hex.EncodeToString(sum[:])}, true
			}
		}
	}
	return phoneToolRule{}, false
}
func (s *Server) mobileApprovalRule(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action, Scope, Turn, Approval string }
	if !readJSON(w, r, &in) {
		return
	}
	phone := s.pairedActionPhone(r)
	if phone == nil {
		http.Error(w, "配对已失效", http.StatusForbidden)
		return
	}
	view, ok := s.authorizedMobileSession(w, r)
	if !ok {
		return
	}
	rule, ok := s.boundToolRule(view, in.Turn, in.Approval, phone.record.ID)
	if !ok {
		jsonReply(w, map[string]bool{"eligible": false})
		return
	}
	project := rule
	project.Session = ""
	s.mobileHostOps.rulesMu.Lock()
	defer s.mobileHostOps.rulesMu.Unlock()
	if s.pairedActionPhone(r) == nil {
		http.Error(w, "配对已失效", http.StatusForbidden)
		return
	}
	list, e := s.loadPhoneRules()
	if e != nil {
		requestError(w, e)
		return
	}
	allowed := slices.Contains(list, rule) || slices.Contains(list, project)
	if in.Action == "grant" {
		switch in.Scope {
		case "session":
		case "project":
			rule = project
		default:
			http.Error(w, "请选择有效范围", 400)
			return
		}
		if !slices.Contains(list, rule) {
			list = append(list, rule)
			if e = writePrivate(s.phoneRuleFile(), list); e != nil {
				requestError(w, e)
				return
			}
		}
		allowed = true
	} else if in.Action != "check" {
		http.Error(w, "请选择操作", 400)
		return
	}
	jsonReply(w, map[string]any{"eligible": true, "allowed": allowed, "plugin": rule.Plugin, "project": view.Workspace, "session": view.Title})
}
func (s *Server) revokePhoneRules(w http.ResponseWriter, r *http.Request, device string) {
	s.mobileHostOps.rulesMu.Lock()
	defer s.mobileHostOps.rulesMu.Unlock()
	if s.pairedActionPhone(r) == nil {
		http.Error(w, "配对已失效", http.StatusForbidden)
		return
	}
	list, e := s.loadPhoneRules()
	if e != nil {
		requestError(w, e)
		return
	}
	list = slices.DeleteFunc(list, func(v phoneToolRule) bool { return v.Device == device })
	if e = writePrivate(s.phoneRuleFile(), list); e != nil {
		requestError(w, e)
		return
	}
	jsonReply(w, map[string]bool{"ok": true})
}
