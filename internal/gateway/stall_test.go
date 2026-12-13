package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// stallTestAfter swaps stallAfter for the test's, put back after.
func stallTestAfter(t *testing.T, d time.Duration) {
	t.Helper()
	was := stallAfter
	stallAfter = d
	t.Cleanup(func() { stallAfter = was })
}

// A streamed reply whose upstream goes silent mid-reply is ended as the
// mid-reply failure it is, within the watch's span: before the watch the
// read waited on the dead connection for good, and the agent's own
// timeout canceling the turn was all that ever ended one — the dead
// upstream indistinguishable from the user walking away (#370's stream
// said so only when the connection spoke an error).
func TestSilentUpstreamEndsAsStall(t *testing.T) {
	fresh(t)
	stallTestAfter(t, 300*time.Millisecond)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"r1","model":"m1","status":"in_progress"}}`,
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"partial text"}`,
		))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// silent from here: hung, not ended — until the client side of
		// the connection goes, which the watch's close brings about
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	t.Setenv("XDG_CONFIG_HOME", testenv.TempDir(t))
	t.Setenv("XDG_CACHE_HOME", testenv.TempDir(t))
	p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Responses: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	w := httptest.NewRecorder()
	start := time.Now()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"fake/m1","stream":true,"input":"hi"}`)))
	took := time.Since(start)
	body := w.Body.String()
	if !strings.Contains(body, "partial text") {
		t.Fatalf("what came is lost: %s", body)
	}
	if !strings.Contains(body, "connection lost mid-reply") || !strings.Contains(body, "died silently") {
		t.Fatalf("the stall isn't said in the stream: %s", body)
	}
	if strings.Contains(body, "response.completed") {
		t.Fatalf("a stalled stream ended as if whole: %s", body)
	}
	// detection within stallAfter and a seventh of it, plus the walk's
	// own beat: far under the 90s a real one would wait without the watch
	if took > 5*time.Second {
		t.Fatalf("the stall took %v to be ended", took)
	}
}

// A slow reply is not a stall: bytes seconds apart keep the watch off,
// and the stream ends as whole as it came.
func TestSlowUpstreamIsNoStall(t *testing.T) {
	fresh(t)
	stallTestAfter(t, 400*time.Millisecond)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		io.WriteString(w, sse(`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"r1","model":"m1","status":"in_progress"}}`))
		if f != nil {
			f.Flush()
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, sse(
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"slow but alive"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","model":"m1","status":"completed","usage":{"input_tokens":3,"output_tokens":1}}}`,
		))
	}))
	t.Cleanup(up.Close)
	t.Setenv("XDG_CONFIG_HOME", testenv.TempDir(t))
	t.Setenv("XDG_CACHE_HOME", testenv.TempDir(t))
	p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Responses: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"fake/m1","stream":true,"input":"hi"}`)))
	body := w.Body.String()
	if !strings.Contains(body, "response.completed") || !strings.Contains(body, "slow but alive") {
		t.Fatalf("a slow reply was cut as a stall: %s", body)
	}
	if strings.Contains(body, "died silently") {
		t.Fatalf("a slow reply was failed: %s", body)
	}
}

// A group member that goes silent while its reply is still held — no
// text of it sent — is failed over like any mid-reply death: the next
// member answers in the same stream, and the agent never hears of the
// first one's stall. scripted's hang waits before its reply, so the
// silent member is a server of its own: the lead frames, then nothing.
func TestStalledMemberFailsOverToTheNext(t *testing.T) {
	fresh(t)
	stallTestAfter(t, 300*time.Millisecond)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"id":"x","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	// the silent member is no scripted: scripted answers its reply whole
	// or hangs before it, and this one's silence comes after the lead
	b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	c := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	scriptedOn(t, "b", provider.Chat, b)
	scriptedOn(t, "c", provider.Chat, c)
	// no XDG_CONFIG_HOME of its own past this point: fresh(t) set one
	// already, and a second one here leaves the members saved above in
	// the old folder — the group then has one candidate, whose retries
	// in place are by design
	if err := provider.Save(provider.Provider{ID: "silentone", Name: "Silent One", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"silentone/m", "b/m", "c/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"group/g","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
	code, body := rec.Code, rec.Body.String()
	if code != 200 || !strings.Contains(body, "from b") {
		t.Fatalf("the next member never answered: %d %s", code, body)
	}
	if strings.Contains(body, "died silently") || strings.Contains(body, "connection lost mid-reply") {
		t.Fatalf("the held member's stall reached the agent: %s", body)
	}
	if b.n != 1 || c.n != 0 {
		t.Fatalf("b asked %d, c asked %d", b.n, c.n)
	}
}

// The watch itself: silence after bytes have flowed fires it, bytes
// don't, and a stopped watch leaves no goroutine running.
func TestStallWatchItself(t *testing.T) {
	stallTestAfter(t, 120*time.Millisecond)
	// silent once a byte came: fires, and why says so
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	go io.Copy(io.Discard, pr)
	w := watchStall(pr)
	pw.Write([]byte("x"))
	w.heard(1)
	time.Sleep(500 * time.Millisecond)
	if w.why() == nil {
		t.Error("a silent body never fired the watch")
	}
	w.stop()
	// fed: no fire. The pipe is drained as a relay would read it — a
	// pipe write blocks without one, and the watch counts what heard
	// says, not what the pipe itself moves
	pr2, pw2 := io.Pipe()
	defer pr2.Close()
	defer pw2.Close()
	go io.Copy(io.Discard, pr2)
	alive := watchStall(pr2)
	for range 4 {
		pw2.Write([]byte("x"))
		alive.heard(1)
		time.Sleep(40 * time.Millisecond)
	}
	if alive.why() != nil {
		t.Error("a fed body fired the watch")
	}
	alive.stop()
	// a nil watch (a reply that isn't streamed) is nobody's business
	var none *stallWatch
	none.heard(3)
	none.stop()
	if none.why() != nil {
		t.Error("a nil watch fired")
	}
}

// The translated relay reads the same upstream through an event scanner,
// never touching its bytes itself: the silence the watch counts is the
// scanner's. A translated stream whose upstream dies mid-reply is ended
// as the stall it is too, in the client's own protocol.
func TestTranslatedSilentUpstreamEndsAsStall(t *testing.T) {
	fresh(t)
	stallTestAfter(t, 300*time.Millisecond)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"r1","model":"m1","status":"in_progress"}}`,
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"partial text"}`,
		))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	noRests()
	t.Cleanup(noRests)
	t.Setenv("XDG_CONFIG_HOME", testenv.TempDir(t))
	t.Setenv("XDG_CACHE_HOME", testenv.TempDir(t))
	// the upstream speaks Responses, the client asks Chat: translated,
	// not relayed as sent
	p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Responses: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	w := httptest.NewRecorder()
	start := time.Now()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"fake/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
	took := time.Since(start)
	body := w.Body.String()
	if !strings.Contains(body, "partial text") {
		t.Fatalf("what came is lost: %s", body)
	}
	if !strings.Contains(body, "connection lost mid-reply") || !strings.Contains(body, "died silently") {
		t.Fatalf("the stall isn't said in the stream: %s", body)
	}
	if took > 5*time.Second {
		t.Fatalf("the stall took %v to be ended", took)
	}
}

// Nothing fires before the first byte: a slow start is a thinking
// model's, not a dead connection's, and the header wait and the held
// stream's own bounds already cover it. The watch counts only silence
// after bytes have flowed.
func TestSlowStartIsNoStall(t *testing.T) {
	stallTestAfter(t, 120*time.Millisecond)
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	w := watchStall(pr)
	// three times the span with not one byte: a slow start, not a stall
	time.Sleep(360 * time.Millisecond)
	if w.why() != nil {
		t.Error("the watch fired before the first byte")
	}
	// bytes flow, then stop: now the silence counts
	go io.Copy(io.Discard, pr)
	pw.Write([]byte("x"))
	w.heard(1)
	time.Sleep(360 * time.Millisecond)
	if w.why() == nil {
		t.Error("the watch never fired once bytes had flowed")
	}
	w.stop()
}

// A client that asked a remote magpie for one Messages body has its reply
// asked streamed and gathered here (wholeMessages), a read the relay
// loop's own watch never reaches: its silence is the same dead
// connection, ended within the watch's span instead of the gather
// waiting on it for good.
func TestGatheredWholeMessagesEndsAsStall(t *testing.T) {
	fresh(t)
	stallTestAfter(t, 300*time.Millisecond)
	var attempts atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		attempts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"message_start","message":{"id":"msg_hung","content":[]}}`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`,
		))
		w.(http.Flusher).Flush()
		// silent from here: hung, not ended — until the watch's close
		<-r.Context().Done()
	}))
	t.Cleanup(remote.Close)
	t.Setenv("XDG_CONFIG_HOME", testenv.TempDir(t))
	t.Setenv("XDG_CACHE_HOME", testenv.TempDir(t))
	if err := provider.Save(provider.Provider{ID: "office", Preset: provider.RemoteMagpiePreset, Key: "k", Chat: remote.URL, Anthropic: remote.URL, Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	local := httptest.NewServer(New().Handler())
	t.Cleanup(local.Close)
	start := time.Now()
	res, err := local.Client().Post(local.URL+"/v1/messages", "application/json", strings.NewReader(`{"model":"office/m1","stream":false,"max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	took := time.Since(start)
	if !strings.Contains(string(b), "died silently") {
		t.Fatalf("the stall isn't said in the reply: %d %s", res.StatusCode, b)
	}
	if res.StatusCode == 200 {
		t.Fatalf("a stalled gather answered as if whole: %s", b)
	}
	// each try dies inside the watch's span (300ms here) and the walk
	// asks the dead upstream again in place until its own patience ends,
	// so the total is the patience's, far under the 90s a real try would
	// wait for each attempt without the watch
	if took > 10*time.Second {
		t.Fatalf("the stall took %v to be ended over %d attempts", took, attempts.Load())
	}
}
