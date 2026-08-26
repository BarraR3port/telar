package main

import (
	"testing"
	"time"
)

func TestPublishReachesSubscribers(t *testing.T) {
	d := &Daemon{}
	ch := d.subscribe()
	defer d.unsubscribe(ch)

	d.publish(Event{Kind: EventWorld})
	select {
	case ev := <-ch:
		if ev.Kind != EventWorld {
			t.Errorf("got kind %q, want %q", ev.Kind, EventWorld)
		}
		if ev.At.IsZero() {
			t.Error("publish should stamp the event: a client cannot order what has no time")
		}
	default:
		t.Fatal("the subscriber got nothing")
	}
}

// The one property the loop depends on: a client that stopped reading —paused in a debugger, its
// window gone— loses events instead of holding the run that published them.
func TestPublishNeverBlocksOnASlowSubscriber(t *testing.T) {
	d := &Daemon{}
	ch := d.subscribe()
	defer d.unsubscribe(ch)

	done := make(chan struct{})
	go func() {
		for i := 0; i < eventBuffer*3; i++ {
			d.publish(Event{Kind: EventPing})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publish blocked on a subscriber nobody is reading")
	}
	if len(ch) != eventBuffer {
		t.Errorf("the buffer should be full at %d, got %d", eventBuffer, len(ch))
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	d := &Daemon{}
	ch := d.subscribe()
	d.unsubscribe(ch)
	d.publish(Event{Kind: EventPing})
	if len(ch) != 0 {
		t.Errorf("an unsubscribed channel still received %d event(s)", len(ch))
	}
}

// The run in the event is a copy. If it were the pointer the daemon holds, the phase a client reads
// would be whatever the run had moved on to by the time the JSON was written.
func TestPublishedRunIsACopy(t *testing.T) {
	d := &Daemon{}
	ch := d.subscribe()
	defer d.unsubscribe(ch)

	r := Run{ID: "issue-1", Phase: "working"}
	d.publishRun(EventPhase, r)
	r.Phase = "verifying"

	ev := <-ch
	if ev.Run.Phase != "working" {
		t.Errorf("the event moved with the run: got phase %q, want %q", ev.Run.Phase, "working")
	}
}
