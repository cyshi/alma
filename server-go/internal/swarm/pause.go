package swarm

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The hold is durable before the first Esc. Done alone is different: the
// coordinator can finish a task and take another on the same board.
func (st *State) held(m *Member) bool {
	return st.Paused || st.Ended || m.Paused || m.Killed
}

func errHeld() error {
	return fail(409, "swarm_held", "the user paused or ended this work")
}

func (m *Member) control() string {
	switch {
	case m.Killed:
		return ""
	case m.StopPending && m.stopFailed:
		return "retry"
	case m.StopPending:
		return "stopping"
	case m.Paused:
		return "paused"
	}
	return "running"
}

func (st *State) control() string {
	if !st.Paused && !st.Ended {
		return "running"
	}
	state := "paused"
	if st.Ended {
		state = "ended"
	}
	for _, m := range st.Members.Values() {
		if m.Killed || !m.StopPending {
			continue
		}
		if m.stopFailed {
			return "retry"
		}
		state = "stopping"
	}
	return state
}

// Pause is the person's Stop or Resume. A pane addresses its own member;
// the coordinator (or a swarm id alone) addresses the entire swarm.
func (s *Service) Pause(b *jsonx.Object) (*OK, error) {
	paused, ok := b.Val("paused").(bool)
	if !ok {
		return nil, fail(400, "bad_pause", "expected paused to be true or false")
	}
	return s.control(b, paused, false)
}

func (s *Service) End(b *jsonx.Object) (*OK, error) {
	return s.control(b, true, true)
}

func (s *Service) control(b *jsonx.Object, pause, end bool) (*OK, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.forYou(b)
	if err != nil {
		return nil, err
	}
	targets := st.Members.Values()
	hold := &st.Paused
	if pane := str(b.Val("pane")); pane != "" && !end {
		current, m := s.memberOf(pane)
		if current != st || m == nil || m.Killed {
			return nil, fail(404, "not_in_swarm", "no such member")
		}
		// A chat can have a new, manual turn after Stop or End. Only
		// the host knows whether the scheduling hold is already in place.
		if pause && b.Val("chatStop") == true && st.held(m) && !m.StopPending {
			return &OK{false}, nil // let the chat stop just its new turn
		}
		if pause && m.StopPending && (st.Paused || st.Ended) {
			end = st.Ended // join or retry the group stop from either chat
		} else if m.Role != "coordinator" {
			hold, targets = &m.Paused, []*Member{m}
		}
	}
	if !end && (st.Ended || (st.Paused && hold != &st.Paused)) {
		return nil, errHeld()
	}
	if !pause {
		if !*hold {
			return &OK{true}, nil
		}
		for _, m := range targets {
			if !m.Killed && m.StopPending {
				return nil, fail(409, "stopping", "not all members have stopped")
			}
		}
		*hold = false
		monitor := st.Monitor
		st.Monitor = &Monitor{}
		var interrupted []*Member
		var names []string
		for _, m := range targets {
			if st.held(m) || !m.Interrupted {
				continue
			}
			// A pending mention will do the waking itself.
			if !m.Done && m.Intro == "" && len(PendingFor(m, s.posts[st.ID])) == 0 {
				names = append(names, "@"+m.Name)
			}
			interrupted = append(interrupted, m)
			m.Interrupted = false
		}
		if err := s.save(st); err != nil {
			*hold, st.Monitor = true, monitor
			for _, m := range interrupted {
				m.Interrupted = true
			}
			return nil, err
		}
		if len(names) > 0 {
			s.append(st, You, strings.Join(names, " ")+" Resume the work interrupted by Stop.", "", "system")
		}
		s.kick(0)
		return &OK{true}, nil
	}

	alreadyHeld := (*hold && !end) || st.Ended
	if end {
		st.Ended, st.Paused = true, false
	} else {
		*hold = true
	}
	l := s.liveOf(st.ID)
	for _, m := range targets {
		if m.Killed || m.stopping != nil || (alreadyHeld && !m.StopPending) {
			continue
		}
		delete(l.working, m.Name)
		delete(l.stoppedAt, m.Name)
		m.StopPending, m.stopFailed = true, false
	}
	if end && st.Done == nil {
		s.finish(st, "Ended from the swarm panel.")
	}
	// Even if the disk is full, hold scheduling in memory and try the
	// interrupts. Never report a durable pause when the write failed.
	err = s.save(st)
	pending := s.takeStops(targets)
	s.mu.Unlock()
	s.stopTurns(st, pending)
	s.mu.Lock()
	// Another request or restart recovery may own some of our targets.
	for _, m := range targets {
		for !m.Killed && m.stopping != nil {
			done := m.stopping
			s.mu.Unlock()
			<-done
			s.mu.Lock()
		}
	}
	if err != nil {
		return nil, err
	}
	for _, m := range targets {
		if !m.Killed && m.StopPending {
			return nil, fail(503, "stop_failed", "could not confirm stop for @"+m.Name)
		}
	}
	return &OK{true}, nil
}

// takeStops claims the interrupts under the lock. Repeated clicks and a
// simultaneous End must not send two Escs into a chat that's gone idle.
func (s *Service) takeStops(targets []*Member) []*Member {
	var out []*Member
	for _, m := range targets {
		if m.StopPending && m.stopping == nil && !m.stopFailed && !m.Killed {
			m.stopping = make(chan struct{})
			out = append(out, m)
		}
	}
	return out
}

func (s *Service) retryPending(st *State) {
	if pending := s.takeStops(st.Members.Values()); len(pending) != 0 {
		go s.stopTurns(st, pending)
	}
}

// startUnlessHeld checks again in the goroutine, after any workspace
// preparation. An already dispatched start is covered by inFlight until
// its pane is known, even if it takes longer than the stop retries.
func (s *Service) startUnlessHeld(h Host, st *State, m *Member, body *jsonx.Object) (Started, error) {
	s.mu.Lock()
	held := st.held(m)
	s.mu.Unlock()
	if held {
		return Started{}, errHeld()
	}
	return h.Start(body)
}

func (s *Service) startFinished(st *State, m *Member) {
	m.inFlight--
	if m.StopPending && m.stopping == nil && !m.Killed {
		m.stopFailed = false
		s.save(st)
		s.retryPending(st)
	}
}

// stopTurns uses a fresh snapshot after each round. A successful key
// write doesn't prove an interrupt; a menu can consume the first Esc.
// Never send keys to an idle chat or to a shell.
func (s *Service) stopTurns(st *State, pending []*Member) {
	if len(pending) == 0 {
		return
	}
	h := s.hostOrNil()
	// Starts can finish just before a status poll. Each member gets a
	// fresh observation interval and its own Esc budget after starting.
	seen := make(map[*Member]bool)
	attempts := make(map[*Member]int)
	for round := 0; ; round++ {
		var wg sync.WaitGroup
		s.mu.Lock()
		panes := s.panes()
		left := pending[:0]
		for _, m := range pending {
			p := panes[m.PaneID]
			active := p != nil && p.Agent != nil && *p.Agent != "" &&
				(p.AgentStatus == "working" || (p.AgentStatus == "blocked" && p.waitsForReply()))
			if active || m.inFlight > 0 {
				m.Interrupted = true
			}
			confirmed := panes != nil && !active && m.inFlight == 0 && seen[m]
			if m.Killed || confirmed || attempts[m] >= 3 || (round >= 3 && m.inFlight > 0) || h == nil || panes == nil {
				m.stopFailed = !m.Killed && !confirmed
				m.StopPending = m.stopFailed
				close(m.stopping)
				m.stopping = nil
				continue
			}
			seen[m] = m.inFlight == 0
			left = append(left, m)
			if active {
				attempts[m]++
				params := jsonx.NewObject()
				params.Set("pane_id", m.PaneID)
				params.Set("keys", []any{"esc"})
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := h.Call("pane.send_keys", params); err != nil {
						log.Printf("[swarm] stop %s: %v", params.Val("pane_id"), err)
					}
				}()
			}
		}
		pending = left
		s.save(st)
		s.mu.Unlock()
		if len(pending) == 0 {
			return
		}
		wg.Wait()
		time.Sleep(s.stopDelay)
	}
}
