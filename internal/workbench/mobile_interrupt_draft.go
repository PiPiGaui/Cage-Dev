package workbench

import "net/http"

// Recovery is per pairing rather than per WebView origin: the mobile shell
// allocates a fresh loopback port on reconnect. Only the non-secret turn ID is
// persisted, after that phone has actually restored its local draft.
func (s *Server) mobileInterruptDraft(w http.ResponseWriter, r *http.Request) {
	if !s.devPhoneAccess(r) {
		http.Error(w, "需要当前已配对手机", http.StatusForbidden)
		return
	}
	var input struct {
		Action     string `json:"action"`
		Turn       string `json:"turn_id"`
		Generation string `json:"generation"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if (input.Action != "check" && input.Action != "ack") || !validCLIUUID(input.Turn) || !mobileID(input.Generation) {
		http.Error(w, "中断草稿参数无效", http.StatusBadRequest)
		return
	}
	view, _, ok := s.authorizedMobileSessionRecord(w, r)
	if !ok {
		return
	}
	peer := s.phoneMessagePeer(r)
	s.account.mu.Lock()
	defer s.account.mu.Unlock()
	if peer == "" || !s.mobileAuthorized(r.Context()) {
		http.Error(w, "手机连接已结束", http.StatusForbidden)
		return
	}
	m := &s.mobileCLI
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.record(s.profile, view.ID)
	if err != nil || record.Deleted || record.Archived || record.Generation != input.Generation || len(record.Turns) == 0 {
		http.Error(w, "会话已变化，请重新读取", http.StatusConflict)
		return
	}
	turn := record.Turns[len(record.Turns)-1]
	if turn.ID != input.Turn || turn.Status != "stopped" {
		http.Error(w, "本轮状态已变化，请重新读取", http.StatusConflict)
		return
	}
	old := record.RecoveredStops[peer]
	available := old != turn.ID
	if input.Action == "ack" && available {
		if record.RecoveredStops == nil {
			record.RecoveredStops = make(map[string]string)
		}
		record.RecoveredStops[peer] = turn.ID
		if err = writePrivate(mobileRecordPath(s.profile, view.ID), record); err != nil {
			if old == "" {
				delete(record.RecoveredStops, peer)
			} else {
				record.RecoveredStops[peer] = old
			}
			http.Error(w, "无法保存中断草稿回执", http.StatusInternalServerError)
			return
		}
		available = false
	}
	jsonReply(w, map[string]bool{"available": available})
}
