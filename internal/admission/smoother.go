package admission

import (
	"time"

	"github.com/grainulation/irrigator/internal/clock"
)

// smoother turns the composed target envelope into the one that is applied. It
// is asymmetric on purpose: a limit that tightens takes effect at once, to
// protect the hardware or the quota, while a limit that relaxes must stay relaxed
// for ExitDwell and then grows one slot at a time, no faster than one per
// RampThrottle, so a worker admitted into recovered capacity has time to claim
// its memory and heat before the next one starts. A one-second spike therefore
// cannot make admission flap. Timing comes from the injected clock.
type smoother struct {
	clk          clock.Clock
	exitDwell    time.Duration
	rampThrottle time.Duration

	local  slotRamp
	remote slotRamp
	total  slotRamp
	allow  boolRamp
	tier   tierRamp
}

// newSmoother returns a smoother reading time from clk.
func newSmoother(clk clock.Clock, exitDwell, rampThrottle time.Duration) *smoother {
	return &smoother{clk: clk, exitDwell: exitDwell, rampThrottle: rampThrottle}
}

// apply returns the envelope to enforce for target. ceiling is the most slots
// that can ever run at once (the worker limit): a limit above it means "no
// limit", and recovery only needs to ramp up to it.
func (s *smoother) apply(target Envelope, ceiling int) Envelope {
	now := s.clk.Now()
	tl, tr, tt := clampSlots(target.MaxLocalSlots, ceiling), clampSlots(target.MaxRemoteSlots, ceiling), clampSlots(target.MaxTotalSlots, ceiling)
	if target.Hold != holdNone {
		// A hold is zero slots for recovery purposes, so lifting it ramps the same way.
		tl, tr, tt = 0, 0, 0
	}
	out := target
	out.Bindings = append([]bindingReason(nil), target.Bindings...)
	out.MaxLocalSlots = s.local.step(now, tl, s.exitDwell, s.rampThrottle)
	out.MaxRemoteSlots = s.remote.step(now, tr, s.exitDwell, s.rampThrottle)
	out.MaxTotalSlots = s.total.step(now, tt, s.exitDwell, s.rampThrottle)
	out.AllowRemote = s.allow.step(now, target.AllowRemote, s.exitDwell)
	out.ModelTier = s.tier.step(now, target.ModelTier, s.exitDwell)
	if out.MaxLocalSlots < tl {
		out.Bindings = append(out.Bindings, bindingReason{Field: "max_local_slots", Sensor: "ramp", Reason: "recovering after a limit", Severity: soft})
	}
	if out.MaxRemoteSlots < tr {
		out.Bindings = append(out.Bindings, bindingReason{Field: "max_remote_slots", Sensor: "ramp", Reason: "recovering after a limit", Severity: soft})
	}
	if out.MaxTotalSlots < tt {
		out.Bindings = append(out.Bindings, bindingReason{Field: "max_total_slots", Sensor: "ramp", Reason: "recovering after a limit", Severity: soft})
	}
	if out.AllowRemote != target.AllowRemote {
		out.Bindings = append(out.Bindings, bindingReason{Field: "allow_remote", Sensor: "dwell", Reason: "waiting out the exit dwell", Severity: soft})
	}
	// A limit at or above the worker ceiling limits nothing: report it as no
	// limit once the ramp has reached the ceiling.
	if target.MaxLocalSlots >= ceiling && out.MaxLocalSlots >= ceiling {
		out.MaxLocalSlots = Unlimited
	}
	if target.MaxRemoteSlots >= ceiling && out.MaxRemoteSlots >= ceiling {
		out.MaxRemoteSlots = Unlimited
	}
	if target.MaxTotalSlots >= ceiling && out.MaxTotalSlots >= ceiling {
		out.MaxTotalSlots = Unlimited
	}
	return out
}

func clampSlots(v, ceiling int) int {
	if v > ceiling {
		return ceiling
	}
	if v < 0 {
		return 0
	}
	return v
}

type slotRamp struct {
	init        bool
	cur         int
	looserSince time.Time
	hasLooser   bool
	lastStep    time.Time
	hasStep     bool
}

func (r *slotRamp) step(now time.Time, target int, dwell, throttle time.Duration) int {
	if !r.init {
		r.init, r.cur = true, target
		return r.cur
	}
	if target <= r.cur {
		r.cur, r.hasLooser = target, false
		return r.cur
	}
	if !r.hasLooser {
		r.hasLooser, r.looserSince = true, now
	}
	if now.Sub(r.looserSince) >= dwell && (!r.hasStep || now.Sub(r.lastStep) >= throttle) {
		r.cur++
		if r.cur > target {
			r.cur = target
		}
		r.lastStep, r.hasStep = now, true
		if r.cur >= target {
			// Reached it: a later loosening is a new one and waits out its own dwell.
			r.hasLooser = false
		}
	}
	return r.cur
}

type boolRamp struct {
	init       bool
	cur        bool
	openSince  time.Time
	hasOpening bool
}

func (r *boolRamp) step(now time.Time, target bool, dwell time.Duration) bool {
	if !r.init {
		r.init, r.cur = true, target
		return r.cur
	}
	if !target {
		r.cur, r.hasOpening = false, false
		return r.cur
	}
	if r.cur {
		return true
	}
	if !r.hasOpening {
		r.hasOpening, r.openSince = true, now
	}
	if now.Sub(r.openSince) >= dwell {
		r.cur, r.hasOpening = true, false
	}
	return r.cur
}

type tierRamp struct {
	init        bool
	cur         tier
	looserSince time.Time
	hasLooser   bool
}

func (r *tierRamp) step(now time.Time, target tier, dwell time.Duration) tier {
	if !r.init {
		r.init, r.cur = true, target
		return r.cur
	}
	if target <= r.cur {
		r.cur, r.hasLooser = target, false
		return r.cur
	}
	if !r.hasLooser {
		r.hasLooser, r.looserSince = true, now
	}
	if now.Sub(r.looserSince) >= dwell {
		r.cur++
		r.looserSince = now
		if r.cur >= target {
			r.cur, r.hasLooser = target, false
		}
	}
	return r.cur
}
