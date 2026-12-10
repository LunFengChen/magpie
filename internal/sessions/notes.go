package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/yetone/magpie/internal/settings"
)

// A session note is a line of the user's own on a session ("备注": which
// task the session is for), kept on this computer beside the session
// lists. It is not written into the agent's files: a session seen only
// through magpie's gateway has none here, and a native one is resumed by
// its agent, whose own metadata magpie never edits. Deleting a session
// keeps its note: it comes back with the session on a restore, and it
// costs a few bytes while it doesn't.

var notesMu sync.Mutex

func notesPath() string { return filepath.Join(settings.Dir(), "session-notes.json") }

// noteMax is the most a note holds; the field on the page stops at it too.
const noteMax = 500

type sessionNote struct {
	Agent string `json:"agent"`
	ID    string `json:"id"`
	Note  string `json:"note"`
}

func readNotes() []sessionNote {
	var out []sessionNote
	b, err := os.ReadFile(notesPath())
	if err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func writeNotes(list []sessionNote) error {
	if len(list) == 0 {
		if err := os.Remove(notesPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		return err
	}
	tmp := notesPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, notesPath())
}

// NoteOf is a lookup of the notes written so far, by the session's key as
// the page keys a row ("agent|id").
func NoteOf() func(agent, id string) string {
	notesMu.Lock()
	list := readNotes()
	notesMu.Unlock()
	m := make(map[string]string, len(list))
	for _, n := range list {
		m[n.Agent+"|"+n.ID] = n.Note
	}
	return func(agent, id string) string { return m[agent+"|"+id] }
}

// SetNote writes a session's note, or takes it away for an empty one, and
// answers what is kept. It is capped at noteMax runes; what the note is
// about is never checked — the note is the user's, and a mistyped id
// costs a few bytes of nothing.
func SetNote(agent, id, note string) (string, error) {
	if agent == "" || id == "" {
		return "", errors.New("no such session")
	}
	// a rune round-trip drops an invalid byte as U+FFFD, so what is kept
	// is valid text either way
	runes := []rune(note)
	if len(runes) > noteMax {
		note = string(runes[:noteMax])
	}
	notesMu.Lock()
	defer notesMu.Unlock()
	list := readNotes()
	kept := list[:0]
	for _, n := range list {
		if n.Agent != agent || n.ID != id {
			kept = append(kept, n)
		}
	}
	if note != "" {
		kept = append(kept, sessionNote{Agent: agent, ID: id, Note: note})
	}
	return note, writeNotes(kept)
}
