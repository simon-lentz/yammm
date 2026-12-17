package neo4j

// scoped carries a remote object with the schema-owned label or relationship type that admitted it. at is the
// object's position in the sorted remote rows.
type scoped[A any] struct {
	obj   A
	label string
	at    int
}

// pair is one desired object and the remote object realising it. byName marks a match by name alone, the only
// kind whose identities can differ.
type pair[D, A any] struct {
	Desired D
	Actual  A
	byName  bool
}

// identityFuncs supplies [pairObjects]' projections. Nil exact projections skip the exact phase.
type identityFuncs[D, A any] struct {
	desiredName  func(D) string
	actualName   func(A) string
	desiredKey   func(D) string
	actualKey    func(A) string
	desiredExact func(D) string
	actualExact  func(A) string
}

// pairObjects matches each desired object with at most one remote object, strongest evidence first. Within a
// phase the first unclaimed candidate in actual's order wins, so [Diff] sorts actual.
func pairObjects[D, A any](desired []D, actual []A, f identityFuncs[D, A]) (pairs []pair[D, A], unmatched []D, orphans []A) {
	claimed := make([]bool, len(actual))
	matchedTo := make([]int, len(desired))
	byName := make([]bool, len(desired))
	for i := range matchedTo {
		matchedTo[i] = -1
	}

	index := func(key func(A) string) map[string][]int {
		m := make(map[string][]int, len(actual))
		for i, a := range actual {
			if !claimed[i] {
				m[key(a)] = append(m[key(a)], i)
			}
		}
		return m
	}
	// claim rescans a bucket from its front each time: a candidate one desired object rejected can be the
	// realisation of a later one.
	claim := func(candidates map[string][]int, key func(D) string, accept func(di, ai int) bool, viaName bool) {
		for di := range desired {
			if matchedTo[di] >= 0 {
				continue
			}
			for _, ai := range candidates[key(desired[di])] {
				if claimed[ai] || !accept(di, ai) {
					continue
				}
				claimed[ai] = true
				matchedTo[di] = ai
				byName[di] = viaName
				break
			}
		}
	}

	sameIdentity := func(di, ai int) bool { return f.desiredKey(desired[di]) == f.actualKey(actual[ai]) }
	always := func(int, int) bool { return true }

	claim(index(f.actualName), f.desiredName, sameIdentity, false)
	if f.desiredExact != nil && f.actualExact != nil {
		claim(index(f.actualExact), f.desiredExact, always, false)
	}
	claim(index(f.actualKey), f.desiredKey, always, false)
	claim(index(f.actualName), f.desiredName, always, true)

	for di, d := range desired {
		if ai := matchedTo[di]; ai >= 0 {
			pairs = append(pairs, pair[D, A]{Desired: d, Actual: actual[ai], byName: byName[di]})
			continue
		}
		unmatched = append(unmatched, d)
	}
	for i, a := range actual {
		if !claimed[i] {
			orphans = append(orphans, a)
		}
	}
	return pairs, unmatched, orphans
}

type planState int

const (
	planMatch planState = iota
	planUnverified
	planCreate
	planDrift
)

// plan is one declaration's classification while [Diff] settles it. at is its realisation's row, realised
// that row's drop target, and served marks a realisation that is a constraint's backing index.
type plan[D, A any] struct {
	desired          D
	realisation      *A
	at               int
	realised         string
	served           bool
	state            planState
	ownCause         string
	unverifiedReason string
	blockers         []blocker
}

// blocker is one remote object a create needs dropped. Exactly one of constraint and index is set.
type blocker struct {
	constraint *RemoteConstraint
	index      *RemoteIndex
	why        string
	target     string
}

func (b blocker) addTo(bs *Blockers) {
	if b.constraint != nil {
		bs.Constraints = append(bs.Constraints, *b.constraint)
		return
	}
	bs.Indexes = append(bs.Indexes, *b.index)
}

// constraintTarget and indexTarget give a remote row its drop target, the object one DROP removes. A backing
// index's target is its constraint's.
func constraintTarget(rc RemoteConstraint) string {
	return "c" + rc.Name
}

func indexTarget(ri RemoteIndex) string {
	if ri.OwningConstraint != "" {
		return "c" + ri.OwningConstraint
	}
	return "i" + ri.Name
}

// settlement is the fixed point of one plan over both sides. waiting holds the plans each drop target
// realises, and blocking the targets of every drift's blockers.
type settlement struct {
	blocking map[string]struct{}
	waiting  map[string][]func()
	queue    []func()
}

func newSettlement() *settlement {
	return &settlement{blocking: make(map[string]struct{}), waiting: make(map[string][]func())}
}

// settleRules is how one side's plans settle. moved gives the clause for a realisation another drift drops.
type settleRules[D, A any] struct {
	find  func(D) []blocker
	moved func(A) string
	own   func(*A) blocker
}

// enqueue adds plans to s. A Match or Unverified plan waits until its realisation's target is removed.
func enqueue[D, A any](s *settlement, plans []plan[D, A], rules settleRules[D, A]) {
	for i := range plans {
		p := &plans[i]
		run := func() { settlePlan(s, p, rules) }
		if p.state == planMatch || p.state == planUnverified {
			s.waiting[p.realised] = append(s.waiting[p.realised], run)
			continue
		}
		s.queue = append(s.queue, run)
	}
}

// settlePlan gives p its blockers, each target once, and moves it to Drift when there is one. A Match or
// Unverified plan reaching here lost its realisation.
func settlePlan[D, A any](s *settlement, p *plan[D, A], rules settleRules[D, A]) {
	if p.state == planMatch || p.state == planUnverified {
		if p.served {
			p.state, p.realisation = planCreate, nil
		} else {
			p.state, p.ownCause = planDrift, rules.moved(*p.realisation)
		}
	}
	seen := make(map[string]struct{})
	if p.state == planDrift && p.realisation != nil {
		own := rules.own(p.realisation)
		own.why, own.target = p.ownCause, p.realised
		p.blockers = append(p.blockers, own)
		seen[p.realised] = struct{}{}
	}
	for _, b := range rules.find(p.desired) {
		if _, dup := seen[b.target]; dup {
			continue
		}
		seen[b.target] = struct{}{}
		p.blockers = append(p.blockers, b)
	}
	if len(p.blockers) > 0 {
		p.state = planDrift
	}
	for _, b := range p.blockers {
		s.blocking[b.target] = struct{}{}
		s.remove(b.target)
	}
}

// remove wakes the plans that target realised, once.
func (s *settlement) remove(target string) {
	s.queue = append(s.queue, s.waiting[target]...)
	delete(s.waiting, target)
}

func (s *settlement) run() {
	for len(s.queue) > 0 {
		next := s.queue[0]
		s.queue = s.queue[1:]
		next()
	}
}
