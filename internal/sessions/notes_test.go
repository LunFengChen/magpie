package sessions

import (
	"os"
	"strings"
	"testing"
)

// A note is written, read back, changed and taken away, and the file is
// gone when no note is left.
func TestNoteRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := NoteOf()("claude", "s1"); got != "" {
		t.Fatalf("no note yet, got %q", got)
	}
	if _, err := SetNote("claude", "s1", "写 APK 逆向分析"); err != nil {
		t.Fatal(err)
	}
	if got := NoteOf()("claude", "s1"); got != "写 APK 逆向分析" {
		t.Fatalf("note %q", got)
	}
	// another session's is its own, and the first survives its write
	if _, err := SetNote("claude", "s2", "second"); err != nil {
		t.Fatal(err)
	}
	note := NoteOf()
	if note("claude", "s1") != "写 APK 逆向分析" || note("claude", "s2") != "second" || note("claude", "s3") != "" {
		t.Fatalf("notes by session: %q %q", note("claude", "s1"), note("claude", "s2"))
	}
	// an update writes over the same key
	if _, err := SetNote("claude", "s1", "renamed"); err != nil {
		t.Fatal(err)
	}
	if got := NoteOf()("claude", "s1"); got != "renamed" {
		t.Fatalf("updated note %q", got)
	}
	// an empty one takes it away
	if _, err := SetNote("claude", "s1", ""); err != nil {
		t.Fatal(err)
	}
	note = NoteOf()
	if note("claude", "s1") != "" || note("claude", "s2") != "second" {
		t.Fatalf("after removal: %q %q", note("claude", "s1"), note("claude", "s2"))
	}
	// and with none left the file goes too
	if _, err := SetNote("claude", "s2", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(notesPath()); !os.IsNotExist(err) {
		t.Fatalf("the notes file outlived its last note: %v", err)
	}
}

// A note past the cap is kept to it, in runes.
func TestNoteIsCapped(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	long := strings.Repeat("汉", noteMax+20)
	kept, err := SetNote("claude", "s1", long)
	if err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(kept)); got != noteMax {
		t.Fatalf("kept %d runes", got)
	}
	if got := len([]rune(NoteOf()("claude", "s1"))); got != noteMax {
		t.Fatalf("read back %d runes", got)
	}
}

// A note with no agent or id is refused, writing nothing.
func TestNoteNeedsASession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := SetNote("", "s1", "x"); err == nil {
		t.Fatal("no agent, no error")
	}
	if _, err := SetNote("claude", "", "x"); err == nil {
		t.Fatal("no id, no error")
	}
	if _, err := os.Stat(notesPath()); !os.IsNotExist(err) {
		t.Fatalf("a refused note was written: %v", err)
	}
}
