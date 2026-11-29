package sizing

import "testing"

// refuseGate stands in for the admission envelope: it refuses the named tasks
// and admits everything else, up to limit tasks.
type refuseGate struct {
	refuse map[string]bool
	limit  int
	taken  int
}

func (g *refuseGate) Done() bool { return g.taken >= g.limit }
func (g *refuseGate) Try(id string) bool {
	if g.Done() || g.refuse[id] {
		return false
	}
	g.taken++
	return true
}

// Sizing used to cut the ready list to its slots before the environment saw it,
// so tasks the environment refused (say, remote work while the network is down)
// used up every pick and the startable tasks behind them never got one.
func TestSizingPicksTasksTheGateAcceptsNotJustTheFirstOnes(t *testing.T) {
	ts := szIndep(4, "")
	s := szState(ts, "mock")
	g := &sizingGate{cfg: resCfg(map[string]float64{"mock": 100})}
	ready := szIDs(ts)

	plain, allowed := g.Admit(s, ready, map[string]bool{}, 2, .25)
	if allowed != 2 || len(plain) != 2 || plain[0] != ready[0] || plain[1] != ready[1] {
		t.Fatalf("without a gate sizing should take the first two ready tasks, got %v (allowed %d)", plain, allowed)
	}

	gate := &refuseGate{refuse: map[string]bool{ready[0]: true, ready[1]: true}, limit: 2}
	got, _ := g.AdmitThrough(s, ready, map[string]bool{}, 2, .25, gate)
	if len(got) != 2 || got[0] != ready[2] || got[1] != ready[3] {
		t.Fatalf("the two refused tasks held up the two startable ones: got %v, want %v", got, ready[2:])
	}
}

func TestSizingStopsScanningOnceTheGateIsDone(t *testing.T) {
	ts := szIndep(4, "")
	s := szState(ts, "mock")
	g := &sizingGate{cfg: resCfg(map[string]float64{"mock": 100})}
	gate := &refuseGate{limit: 0}
	got, _ := g.AdmitThrough(s, szIDs(ts), map[string]bool{}, 4, .25, gate)
	if len(got) != 0 {
		t.Fatalf("a finished gate still admitted %v", got)
	}
}

func TestSizingRefusedByTheGateDoesNotClaimItsPaths(t *testing.T) {
	ts := szIndep(2, "shared.txt")
	s := szState(ts, "mock")
	g := &sizingGate{cfg: resCfg(map[string]float64{"mock": 100})}
	ready := szIDs(ts)
	gate := &refuseGate{refuse: map[string]bool{ready[0]: true}, limit: 2}
	got, _ := g.AdmitThrough(s, ready, map[string]bool{}, 2, .25, gate)
	if len(got) != 1 || got[0] != ready[1] {
		t.Fatalf("a task the gate refused still claimed the path its neighbour needs: got %v", got)
	}
}
