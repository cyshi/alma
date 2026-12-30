package swarm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func (r *rig) pause(pane string, paused bool) {
	r.t.Helper()
	if _, err := r.svc.Pause(obj("pane", pane, "paused", paused)); err != nil {
		r.t.Fatal(err)
	}
}

func TestStopHoldsMentionsAcrossRestart(t *testing.T) {
	r := newRig(t)
	r.add("pane", "w1:p1", "name", "review", "brief", "check")
	r.add("pane", "w1:p1", "name", "other", "brief", "work")
	r.herdr.set("w1:p1", "idle")
	r.herdr.ignoreEsc = 1
	r.post("pane", "w1:p1", "text", "@review queued before stop")
	r.pause("w1:p1", true)
	r.pause("w1:p1", true)
	if calls := r.herdr.calls; len(calls) != 3 {
		t.Fatalf("two busy panes and one retry: %v", calls)
	}
	for _, c := range r.herdr.calls {
		if c.params.Val("pane_id") == "w1:p1" {
			t.Fatal("Esc went to the idle coordinator")
		}
	}
	if _, err := r.svc.Add(obj("pane", "w1:p2", "name", "more", "brief", "more")); err == nil {
		t.Fatal("added a helper during pause")
	}
	if _, err := r.svc.Model(obj("pane", "w1:p1", "name", "review", "model", "other")); err == nil {
		t.Fatal("model switch started a turn during pause")
	}
	r.post("pane", "w1:p2", "text", "@coordinator late report")
	r.svc.Stop()
	r.svc = r.make()
	r.herdr.resetStarts()
	r.advance(StallMS + 1)
	r.settle()
	r.advance(StallMS + 1)
	r.settle()
	snap := r.snap("pane", "w1:p1")
	if sw := snap["swarm"].(map[string]any); sw["control"] != "paused" || sw["stalls"] != 0.0 || len(r.herdr.startsCopy()) != 0 {
		t.Fatal(sw, r.herdr.startsCopy())
	}
	r.pause("w1:p1", false)
	r.settle()
	got := map[string]string{}
	for _, b := range r.herdr.startsCopy() {
		got[str(b.Val("pane"))] = str(b.Val("text"))
	}
	if len(r.herdr.startsCopy()) != 3 || !strings.Contains(got["w1:p2"], "queued before stop") || !strings.Contains(got["w1:p1"], "late report") || !strings.Contains(got["w1:p3"], "Resume") {
		t.Fatal(got)
	}
}

func TestWorkerPauseSurvivesGroupResume(t *testing.T) {
	r := newRig(t)
	r.add("pane", "w1:p1", "name", "review", "brief", "check")
	r.add("pane", "w1:p1", "name", "other", "brief", "work")
	r.pause("w1:p2", true)
	r.post("pane", "w1:p1", "text", "@all finish")
	if panes := r.herdr.Panes(); panes["w1:p2"].AgentStatus != "idle" || panes["w1:p3"].AgentStatus != "working" || panes["w1:p1"].AgentStatus != "working" {
		t.Fatal(panes)
	}
	r.pause("w1:p1", true)
	if _, err := r.svc.Pause(obj("pane", "w1:p2", "paused", false)); err == nil {
		t.Fatal("worker escaped group pause")
	}
	r.herdr.resetStarts()
	r.pause("w1:p1", false)
	r.settle()
	snap := r.snap("pane", "w1:p1")
	if m := member(snap, "review"); m["control"] != "paused" || m["unread"] != 1.0 || len(r.herdr.startsCopy()) != 2 {
		t.Fatal(m, r.herdr.startsCopy())
	}
	r.pause("w1:p2", false)
	r.settle()
	if r.herdr.Panes()["w1:p2"].AgentStatus != "working" {
		t.Fatal("held post not delivered")
	}
}

func TestEndInterruptsAndNeverRevives(t *testing.T) {
	r := newRig(t)
	res := r.add("pane", "w1:p1", "name", "review", "brief", "check")
	r.post("pane", "w1:p1", "text", "@review queued")
	if _, err := r.svc.End(obj("id", res.Swarm)); err != nil || len(r.herdr.calls) != 2 {
		t.Fatal(err, r.herdr.calls)
	}
	r.svc.Stop()
	r.svc = r.make()
	r.herdr.resetStarts()
	r.settle()
	r.herdr.mu.Lock()
	r.herdr.panes = r.herdr.panes[:1]
	r.herdr.mu.Unlock()
	r.advance(120_000)
	r.settle()
	if _, err := r.svc.PostText(obj("pane", "w1:p1", "text", "@review more")); err == nil {
		t.Fatal("late coordinator post reopened ended swarm")
	}
	if _, err := r.svc.Pause(obj("id", res.Swarm, "paused", false)); err == nil {
		t.Fatal("resumed ended swarm")
	}
	if got := r.herdr.startsCopy(); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestStopFailureKeepsHoldAndAllowsRetry(t *testing.T) {
	r := newRig(t)
	r.add("pane", "w1:p1", "name", "review", "brief", "check")
	r.herdr.ignoreEsc = 3
	if _, err := r.svc.Pause(obj("pane", "w1:p2", "paused", true)); err == nil {
		t.Fatal("key delivery treated as proof of stop")
	}
	if m := member(r.snap("pane", "w1:p1"), "review"); m["control"] != "retry" {
		t.Fatal(m)
	}
	if _, err := r.svc.Pause(obj("pane", "w1:p2", "paused", false)); err == nil {
		t.Fatal("resumed before stop was confirmed")
	}
	r.pause("w1:p2", true)
	if m := member(r.snap("pane", "w1:p1"), "review"); m["control"] != "paused" {
		t.Fatal(m)
	}
}

type delayedHost struct {
	*fakeHerdr
	starting, release chan struct{}
}

func (h *delayedHost) Start(body *jsonx.Object) (Started, error) {
	close(h.starting)
	<-h.release
	return h.fakeHerdr.Start(body)
}

func TestStopCatchesLateWorker(t *testing.T) {
	r := newRig(t)
	h := &delayedHost{r.herdr, make(chan struct{}), make(chan struct{})}
	r.svc.o.Host = func() Host { return h }
	done := make(chan error, 1)
	go func() {
		_, err := r.svc.Add(obj("pane", "w1:p1", "name", "slow", "brief", "work"))
		done <- err
	}()
	<-h.starting
	_, err := r.svc.Pause(obj("pane", "w1:p1", "paused", true))
	close(h.release)
	if addErr := <-done; addErr != nil || err == nil {
		t.Fatal("should not confirm while a start is outstanding", addErr, err)
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if r.snap("pane", "w1:p1")["swarm"].(map[string]any)["control"] == "paused" && h.Panes()["w1:p2"].AgentStatus == "idle" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("late pane escaped stop")
}

func TestChatStopResolvesHoldOnServer(t *testing.T) {
	r := newRig(t)
	r.add("pane", "w1:p1", "name", "review", "brief", "check")
	stop := func(pane string, handled bool) {
		t.Helper()
		res, err := r.svc.Pause(obj("pane", pane, "paused", true, "chatStop", true))
		if err != nil || res.OK != handled {
			t.Fatalf("chat stop %s: %+v %v", pane, res, err)
		}
	}
	r.herdr.set("w1:p1", "idle")
	r.herdr.ignoreEsc = 3
	if _, err := r.svc.Pause(obj("pane", "w1:p1", "paused", true)); err == nil {
		t.Fatal("expected unconfirmed stop")
	}
	stop("w1:p2", true)  // retry from the still-working member
	stop("w1:p1", false) // a new manual turn needs ordinary Stop
	stop("w1:p2", false)
	r.pause("w1:p1", false)
	stop("w1:p1", true) // the client may still show Paused
	if _, err := r.svc.End(obj("pane", "w1:p1")); err != nil {
		t.Fatal(err)
	}
	stop("w1:p1", false)
}

func TestEndJoinsPendingPause(t *testing.T) {
	r := newRig(t)
	res := r.add("pane", "w1:p1", "name", "review", "brief", "check")
	// Simulate a worker whose Esc is still being verified by another
	// request. End must wait and report the same failure.
	r.svc.mu.Lock()
	st := r.svc.swarms[res.Swarm]
	m := st.Members.Get("review")
	m.Paused, m.StopPending = true, true
	r.svc.takeStops([]*Member{m})
	r.svc.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := r.svc.End(obj("id", res.Swarm))
		done <- err
	}()
	for deadline := time.Now().Add(2 * time.Second); ; {
		r.svc.mu.Lock()
		waiting := st.Ended && !st.Members.Get(Coordinator).StopPending
		r.svc.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("End did not stop coordinator")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("End returned before worker stop was verified")
	case <-time.After(10 * time.Millisecond):
	}
	r.svc.mu.Lock()
	m.stopFailed = true
	close(m.stopping)
	m.stopping = nil
	r.svc.mu.Unlock()
	if err := <-done; err == nil {
		t.Fatal("End ignored the failed stop")
	}
}

func TestResumeSaveFailureLeavesBoardAlone(t *testing.T) {
	r := newRig(t)
	res := r.add("pane", "w1:p1", "name", "review", "brief", "check")
	r.pause("w1:p1", true)
	before := r.snap("id", res.Swarm)["total"]
	// Block the atomic replacement without touching the last good state.
	tmp := filepath.Join(r.svc.dirOf(res.Swarm), "swarm.json."+itoa(os.Getpid())+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Pause(obj("id", res.Swarm, "paused", false)); err == nil {
		t.Fatal("reported success after failed write")
	}
	if snap := r.snap("id", res.Swarm); snap["total"] != before || snap["swarm"].(map[string]any)["control"] != "paused" {
		t.Fatal(snap)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	r.pause("w1:p1", false)
	if got := member(r.snap("id", res.Swarm), "review")["unread"]; got != 1.0 {
		t.Fatal("lost interrupted work", got)
	}
}

// The worker starts during the coordinator's Esc. The first snapshot
// after Start returns still shows idle, then the worker ignores two Escs.
type laggingHost struct {
	*fakeHerdr
	finishStart func()
	stale       bool
}

func (h *laggingHost) Call(method string, params *jsonx.Object) error {
	err := h.fakeHerdr.Call(method, params)
	if params.Val("pane_id") == "w1:p1" {
		h.finishStart()
	}
	return err
}

func (h *laggingHost) Panes() map[string]*Pane {
	panes := h.fakeHerdr.Panes()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stale {
		h.stale = false
		panes["w1:p2"].AgentStatus = "idle"
	}
	return panes
}

func TestStopVerifiesAfterStartReturns(t *testing.T) {
	r := newRig(t)
	res := r.add("pane", "w1:p1", "name", "slow", "brief", "work")
	r.svc.Stop() // drive the snapshots ourselves
	r.herdr.set("w1:p2", "idle")
	st := r.svc.swarms[res.Swarm]
	m := st.Members.Get("slow")
	m.inFlight++
	h := &laggingHost{fakeHerdr: r.herdr}
	h.finishStart = func() {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		h.set("w1:p2", "working")
		h.mu.Lock()
		h.stale, h.ignoreEsc = true, 2
		h.mu.Unlock()
		r.svc.startFinished(st, m)
	}
	r.svc.o.Host = func() Host { return h }
	r.pause("w1:p1", true)
	if h.Panes()["w1:p2"].AgentStatus != "idle" || len(h.calls) != 4 {
		t.Fatal("stop confirmed too early", h.calls)
	}
}
