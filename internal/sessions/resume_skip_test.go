package sessions

import (
	"strings"
	"testing"
)

// resumeSkipping adds each agent's skip-permissions flag where that agent
// takes it: codex's after its resume subcommand, claude's and agy's right
// after the binary, and none where the agent has no such flag.
func TestResumeSkipping(t *testing.T) {
	for _, row := range []struct {
		name string
		in   string
		want string
	}{
		{"claude anywhere", "claude --resume abc-123", "claude --dangerously-skip-permissions --resume abc-123"},
		{"claude in a folder", "cd '/home/me/project' && claude --resume abc-123", "cd '/home/me/project' && claude --dangerously-skip-permissions --resume abc-123"},
		{"claude quoted folder", "cd '/home/me/it''s' && claude --resume abc-123", "cd '/home/me/it''s' && claude --dangerously-skip-permissions --resume abc-123"},
		{"codex after its subcommand", "codex resume abc-123", "codex resume --dangerously-bypass-approvals-and-sandbox abc-123"},
		{"codex in a folder", "cd '/x' && codex resume abc-123", "cd '/x' && codex resume --dangerously-bypass-approvals-and-sandbox abc-123"},
		{"agy", "agy --conversation abc-123", "agy --dangerously-skip-permissions --conversation abc-123"},
		{"agy with its start", "MAGPIE_KEY=1 agy --model m --conversation abc-123", "MAGPIE_KEY=1 agy --dangerously-skip-permissions --model m --conversation abc-123"},
		{"wsl wrap", wslResume("Ubuntu", "/x", "claude --resume abc-123"),
			wslResume("Ubuntu", "/x", "claude --dangerously-skip-permissions --resume abc-123")},
		{"opencode has none", "opencode --session abc-123", ""},
		{"pi has none", "cd '/x' && pi --session abc-123", ""},
		{"empty", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := resumeSkipping(row.in); got != row.want {
				t.Errorf("resumeSkipping(%q)\n got %q\nwant %q", row.in, got, row.want)
			}
		})
	}
}

// The flag is never added twice when the command already has it.
func TestResumeSkippingNeverTwice(t *testing.T) {
	in := "claude --dangerously-skip-permissions --resume abc-123"
	if got := resumeSkipping(in); got != "" {
		t.Errorf("already skipping, got %q", got)
	}
}

// A session seen only through the gateway gets the resume that picks it up
// wherever its agent keeps it — no folder is known — with the same skip
// variant a native row has. In tests cliGone answers false, so the command
// is made whether or not the agent is installed here.
func TestExternalSessionResumes(t *testing.T) {
	for _, row := range []struct {
		agent, id, resume, skip string
	}{
		{"claude", "89082507-8749-4c0-837f-f451ccff7fed", "claude --resume 89082507-8749-4c0-837f-f451ccff7fed", "claude --dangerously-skip-permissions --resume 89082507-8749-4c0-837f-f451ccff7fed"},
		{"codex", "abc-123", "codex resume abc-123", "codex resume --dangerously-bypass-approvals-and-sandbox abc-123"},
		// cursor's chats are looked up by the folder it runs in, which a
		// gateway session knows nothing of
		{"cursor", "abc-123", "", ""},
	} {
		s := externalSession(ExternalSession{Agent: row.agent, ID: row.id}, nil)
		if s.Resume != row.resume {
			t.Errorf("%s resume %q, want %q", row.agent, s.Resume, row.resume)
		}
		if s.ResumeSkip != row.skip {
			t.Errorf("%s skip %q, want %q", row.agent, s.ResumeSkip, row.skip)
		}
	}
}

// resumeCommand's plain forms are unchanged by the variant: the skip is a
// string added to them, never what Resume itself holds.
func TestResumePlainIsUnchanged(t *testing.T) {
	got := resumeCommand("", "claude", "abc-123", "/home/me/project", "")
	if got != "cd '/home/me/project' && claude --resume abc-123" {
		t.Fatalf("plain resume %q", got)
	}
	if strings.Contains(got, "dangerously") {
		t.Fatal("the plain command has the flag")
	}
}
