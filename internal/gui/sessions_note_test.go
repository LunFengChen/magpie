package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// A session's note is written from the page and comes back on its row, a
// gateway session's as a native one's; an empty note takes it away.
func TestSessionsNoteOnTheRows(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	if err := sessions.SetGatewayRecording(true, false); err != nil {
		t.Fatal(err)
	}
	const id = "0b6f2a4e-8d1c-4f7a-9c3e-2a5d7e9f1b3c"
	then := time.Now().Add(-2 * time.Hour)
	usage.Append(usage.Record{Time: then, Agent: "claude", Session: id, Provider: "deepseek", Model: "deepseek-flash", Input: 40, Output: 9, Status: 200})
	mux := http.NewServeMux()
	sessionManageRoutes(mux, folderOnly{})
	call := func(method, path, body string, code int, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	type row struct {
		ID   string `json:"id"`
		Note string `json:"note"`
	}
	type manage struct {
		Sessions []row `json:"sessions"`
	}
	rows := func() map[string]row {
		t.Helper()
		var m manage
		call("GET", "/api/sessions/manage?agent=claude", "", 200, &m)
		out := map[string]row{}
		for _, s := range m.Sessions {
			out[s.ID] = s
		}
		return out
	}
	if _, ok := rows()[id]; !ok {
		t.Fatal("no gateway session listed to note")
	}
	var saved struct {
		Note string `json:"note"`
	}
	call("POST", "/api/sessions/note", `{"agent":"claude","id":"`+id+`","note":"  写 APK 逆向  "}`, 200, &saved)
	if saved.Note != "写 APK 逆向" {
		t.Fatalf("kept note %q", saved.Note)
	}
	if got := rows()[id].Note; got != "写 APK 逆向" {
		t.Fatalf("the row's note %q", got)
	}
	// trimmed to nothing takes it away
	call("POST", "/api/sessions/note", `{"agent":"claude","id":"`+id+`","note":"   "}`, 200, &saved)
	if saved.Note != "" {
		t.Fatalf("an all-space note was kept: %q", saved.Note)
	}
	if got := rows()[id].Note; got != "" {
		t.Fatalf("the row's note outlived its removal: %q", got)
	}
	// no session is nothing to write
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/sessions/note", strings.NewReader(`{"agent":"","id":"`+id+`","note":"x"}`)))
	if w.Code == 200 {
		t.Fatalf("a note with no agent was written")
	}
}

// A session seen only through the gateway is listed with the command that
// resumes it where its agent keeps it, and its skip-permissions variant,
// as a native row has them.
func TestSessionsGatewayRowsResume(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	if err := sessions.SetGatewayRecording(true, false); err != nil {
		t.Fatal(err)
	}
	const id = "0b6f2a4e-8d1c-4f7a-9c3e-2a5d7e9f1b3c"
	then := time.Now().Add(-2 * time.Hour)
	usage.Append(usage.Record{Time: then, Agent: "claude", Session: id, Provider: "deepseek", Model: "deepseek-flash", Input: 40, Output: 9, Status: 200})
	mux := http.NewServeMux()
	sessionManageRoutes(mux, folderOnly{})
	var m struct {
		Sessions []struct {
			ID         string `json:"id"`
			Gateway    bool   `json:"gateway"`
			Resume     string `json:"resume"`
			ResumeSkip string `json:"resume_skip"`
		} `json:"sessions"`
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/manage?agent=claude", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	var row *struct {
		ID         string `json:"id"`
		Gateway    bool   `json:"gateway"`
		Resume     string `json:"resume"`
		ResumeSkip string `json:"resume_skip"`
	}
	for i := range m.Sessions {
		if m.Sessions[i].ID == id {
			row = &m.Sessions[i]
		}
	}
	if row == nil {
		t.Fatal("no gateway session listed")
	}
	if row.Resume != "claude --resume "+id {
		t.Errorf("resume %q", row.Resume)
	}
	if row.ResumeSkip != "claude --dangerously-skip-permissions --resume "+id {
		t.Errorf("resume skip %q", row.ResumeSkip)
	}
}
