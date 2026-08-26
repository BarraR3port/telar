package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"time"
)

// A client that draws telar cannot poll for this. A run changes phase in seconds and an agent parks
// on a human without warning, so asking every second is either too slow to be useful or too often to
// be free — and `status` is not free: it reads GitHub and the app.
//
// So the daemon pushes instead. One line of JSON per event, on a connection that stays open, which
// is all a unix socket needs to be a stream.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Run  *Run      `json:"run,omitempty"`
	// Only on `sync`, the first event a subscriber gets: what is in flight the moment it connected,
	// so a client is never painting an empty board while it waits for something to happen.
	Board *Board `json:"board,omitempty"`
	Text  string `json:"text,omitempty"`
}

const (
	EventSync    = "sync"
	EventStarted = "started"
	EventPhase   = "phase"
	EventNote    = "event"
	EventEnded   = "ended"
	EventWorld   = "world"
	// The rules changed under the loop: somebody saved from a settings window, or edited
	// ~/.telar/config.json. Like `world`, it carries nothing — it is the signal to ask for a
	// board again, which is where the new config is.
	EventConfig = "config"
	EventPing   = "ping"
	EventDown   = "down"
)

// Sized so a client that stalls for a moment —a redraw, a scheduler hiccup— does not lose events it
// could still have caught up on. Past that it does lose them, on purpose: see publish.
const eventBuffer = 64

// Long enough not to be chatter, short enough that a connection whose other end died is noticed
// before the daemon accumulates subscribers nobody is reading.
const heartbeat = 30 * time.Second

func (d *Daemon) subscribe() chan Event {
	ch := make(chan Event, eventBuffer)
	d.subsMu.Lock()
	if d.subs == nil {
		d.subs = map[chan Event]bool{}
	}
	d.subs[ch] = true
	d.subsMu.Unlock()
	return ch
}

func (d *Daemon) unsubscribe(ch chan Event) {
	d.subsMu.Lock()
	delete(d.subs, ch)
	d.subsMu.Unlock()
}

// A slow subscriber is dropped an event, never given the loop to hold. This is the whole reason the
// send is non-blocking: a GUI that stops reading —paused in a debugger, its window closed by the
// window server— would otherwise block the run that published, and through it the tick.
//
// Losing an event is survivable because none of them carry state a client cannot get again: one
// `snapshot` re-establishes the truth.
func (d *Daemon) publish(ev Event) {
	ev.At = time.Now().UTC()
	d.subsMu.Lock()
	defer d.subsMu.Unlock()
	for ch := range d.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// The run on the stream is the same run the board carries, and it goes out under the same rule: a
// typed client tells `null` from `[]` and should not have to.
func (d *Daemon) publishRun(kind string, r Run) {
	if r.Subagents == nil {
		r.Subagents = []Subagent{}
	}
	d.publish(Event{Kind: kind, Run: &r})
}

// stream holds the connection open until the client hangs up or the daemon stops. Errors end it and
// are not reported anywhere: the only failure mode is a client that went away, which is not news.
func (d *Daemon) stream(conn net.Conn) {
	ch := d.subscribe()
	defer d.unsubscribe(ch)

	board := d.runs(Watch())
	enc := json.NewEncoder(conn)
	if enc.Encode(Event{At: time.Now().UTC(), Kind: EventSync, Board: &board}) != nil {
		return
	}

	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-d.stop:
			_ = enc.Encode(Event{At: time.Now().UTC(), Kind: EventDown})
			return
		case ev := <-ch:
			if enc.Encode(ev) != nil {
				return
			}
		case <-beat.C:
			// The write is the point: a closed connection is only discovered by writing to it.
			if enc.Encode(Event{At: time.Now().UTC(), Kind: EventPing}) != nil {
				return
			}
		}
	}
}

// ─── the client side ─────────────────────────────────────────────────────────────────────────────

// Listen calls onEvent for every event until the connection drops or onEvent returns false. The
// caller decides what a dropped connection means: `telar events` prints and exits, a GUI reconnects.
func Listen(dir string, onEvent func(Event) bool) error {
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "sock"), 2*time.Second)
	if err != nil {
		return fmt.Errorf("no daemon listening at %s — try `telar up`", dir)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(Request{Cmd: "events"}); err != nil {
		return err
	}
	dec := json.NewDecoder(bufio.NewReader(conn))
	for {
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			return nil
		}
		if !onEvent(ev) {
			return nil
		}
	}
}

// cmdEvents is the stream as a human can read it: one JSON object per line, which is also exactly
// what a program wants. It is how you watch what a client would be seeing without writing one.
func cmdEvents(dir string) error {
	return Listen(dir, func(ev Event) bool {
		line, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		fmt.Println(string(line))
		return ev.Kind != EventDown
	})
}
