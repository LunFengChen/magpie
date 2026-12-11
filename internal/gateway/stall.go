package gateway

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// stallAfter is how long a relayed stream's upstream may go without one
// byte before the connection is taken for dead, counted only once bytes
// have flowed: SSE vendors speak all through a reply, thinking included
// — Devin's frames measured at most 13s apart on a real one — so a
// minute and a half of nothing mid-stream is a dead or hung connection,
// not a slow reply. Command
// Code's worker dies so mid-reply, and a hung one said nothing at all,
// the agent giving the turn up whenever its own patience ran out — its
// cancel read here as "context canceled", a dead upstream
// indistinguishable from the user walking away. Only streamed relays are
// watched: one that answers whole can say nothing for minutes on a slow
// generation and mean it, and so can a slow start before the first byte.
// It is a var so a test needn't wait it out.
var stallAfter = 90 * time.Second

// counting reads through r into w's tally: a relay that reads its
// upstream through an event scanner never sees the bytes themselves,
// so they are counted here as they pass.
type counting struct {
	r io.Reader
	w *stallWatch
}

func (c counting) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.w.heard(n)
	return n, err
}

// counted is r read through w's tally, r itself when there is no watch:
// a reply that isn't streamed is never watched.
func (w *stallWatch) counted(r io.Reader) io.Reader {
	if w == nil {
		return r
	}
	return counting{r, w}
}

// watchStallSSE is watchStall for a streamed relay, nil for any other:
// its calls are nil-safe, so the loop reads the same either way.
func watchStallSSE(sse bool, body io.Closer) *stallWatch {
	if !sse {
		return nil
	}
	return watchStall(body)
}

// stallWatch is a relayed stream's upstream watched for silence. Neither
// the transport nor the plugin host answers a hung connection with an
// error, and nothing in the chain bounded how long a read could wait:
// the watch closes the body once nothing has come for stallAfter, so
// the relay ends the stream as the mid-reply failure it is. Held, the
// failure goes to the next candidate in place; sent already, the client
// is told now rather than whenever its own timeout cancels the turn.
type stallWatch struct {
	body  io.Closer
	read  atomic.Int64 // bytes the relay has read of the body
	fired atomic.Bool
	done  chan struct{}
	over  chan struct{}
}

// watchStall starts the watch on body. The relay says what it reads
// (heard), and stop ends the watch when the relay is done — never before,
// or a silent close would read as the stall it reports.
func watchStall(body io.Closer) *stallWatch {
	w := &stallWatch{body: body, done: make(chan struct{}), over: make(chan struct{})}
	go w.loop()
	return w
}

// heard counts n bytes the relay read of the body: anything at all, a
// heartbeat included, is the connection alive, however slow. Nil-safe:
// a relay with no watch goes as it always did.
func (w *stallWatch) heard(n int) {
	if w != nil && n > 0 {
		w.read.Add(int64(n))
	}
}

// loop closes the body once the count stops moving for stallAfter. The
// count is read at intervals of a sixth of it, so a death is seen within
// stallAfter and a seventh of it at most. Nothing fires before the first
// byte: a slow start is no stall — a thinking model may say nothing for
// minutes before its first token and mean it, which the header wait and
// the held stream's own bounds already cover. Once bytes have flowed the
// stream is an interactive one, heartbeats or a running generation
// seconds apart on every vendor magpie relays, and a long silence is the
// connection's, not the model's.
func (w *stallWatch) loop() {
	defer close(w.over)
	every := stallAfter / 6
	if every <= 0 {
		every = time.Millisecond
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	var last int64
	silent := time.Duration(0)
	for {
		select {
		case <-w.done:
			return
		case <-tick.C:
			now := w.read.Load()
			if now != last {
				last, silent = now, 0
				continue
			}
			silent += every
			if silent >= stallAfter && now > 0 {
				w.fired.Store(true)
				w.body.Close()
				return
			}
		}
	}
}

// stop ends the watch, waiting for its loop to be over: a close after
// the relay has finished is nobody's error, but the goroutine is not
// left running either. Nil-safe, as heard and why are.
func (w *stallWatch) stop() {
	if w == nil {
		return
	}
	close(w.done)
	<-w.over
}

// why is the error the watch fired with, nil while it hasn't: the read
// its close ends says only "read on closed response body", which neither
// the client nor the routing loop could tell from a crash — this says
// what happened instead.
func (w *stallWatch) why() error {
	if w == nil || !w.fired.Load() {
		return nil
	}
	return fmt.Errorf("no data for %v — the upstream connection died silently", stallAfter)
}
