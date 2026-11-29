package runops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/grainulation/irrigator/internal/admission"
	"github.com/grainulation/irrigator/internal/approvals"
	"github.com/grainulation/irrigator/internal/checkpoint"
	"github.com/grainulation/irrigator/internal/clock"
	"github.com/grainulation/irrigator/internal/commandflags"
	"github.com/grainulation/irrigator/internal/dashboard"
	"github.com/grainulation/irrigator/internal/executor"
	"github.com/grainulation/irrigator/internal/graph"
	"github.com/grainulation/irrigator/internal/launch"
	"github.com/grainulation/irrigator/internal/managed"
	"github.com/grainulation/irrigator/internal/messaging"
	"github.com/grainulation/irrigator/internal/model"
	"github.com/grainulation/irrigator/internal/phasetrace"
	"github.com/grainulation/irrigator/internal/provider"
	"github.com/grainulation/irrigator/internal/session"
	"github.com/grainulation/irrigator/internal/sizing"
)

func Reconcile(root string) error {
	s, err := checkpoint.ReadState(root)
	if err != nil {
		return err
	}
	return reconcileSnapshot(root, s)
}

func reconcileSnapshot(root string, s *model.State) error {
	for _, spec := range s.AllTasks() {
		id := spec.ID
		if st := s.Tasks[id].Status; st != "running" && st != "produced" {
			continue
		}
		lease, e := checkpoint.FileLock(filepath.Join(root, "cells", id, "lease"), true)
		if errors.Is(e, syscall.EWOULDBLOCK) {
			continue
		}
		if e != nil {
			return e
		}
		// A worker may commit and exit after the initial scan. Read the state
		// again under its lease; all produced results must use full finalization.
		fresh, e := checkpoint.ReadState(root)
		if e != nil {
			checkpoint.Unlock(lease)
			return e
		}
		if fresh.Tasks[id].Status == "produced" {
			if fresh.Control == "down" {
				checkpoint.Unlock(lease)
				continue
			}
			e = executor.Finalize(root, id, lease)
			checkpoint.Unlock(lease)
			if e != nil {
				return e
			}
			continue
		}
		e = checkpoint.Update(root, func(current *model.State) error {
			row := current.Tasks[id]
			switch row.Status {
			case "running":
				row.Status = "pending"
				unresolved, processErr := launch.UnresolvedProcess(filepath.Join(root, "cells", id), row.Attempt)
				if !graph.ReplaySafe(current, row.Spec) || unresolved || processErr != nil {
					row.Status = "uncertain"
					row.Error = "worker lost; reconcile external outcome before retry"
					if unresolved || processErr != nil {
						row.Error = "provider cleanup unconfirmed; inspect processes and reconcile before explicit retry"
					}
				}
				if row.CancelRequested && row.Status != "uncertain" {
					row.Status = "cancelled"
				}
				if checkpoint.ManagedRun(current) {
					if r, ok := current.Execution.Reservations[row.OperationID]; ok && r.ReservedMicros > 0 && r.Status != "settled" {
						row.Status = "uncertain"
						row.Error = "managed dispatch interrupted; reservation retained until reconciliation"
						if err := managed.ManagedHoldUncertain(current, row); err != nil {
							return err
						}
					}
				}
				if !checkpoint.ManagedRun(current) && checkpoint.ProviderName(current, row.Spec) == "haiku" {
					// The worker may die after receiving a cost report but before its
					// checkpoint commit. Reconcile once under the cell lease.
					// Cleanup certainty and observed billing are independent. A complete
					// bounded report from this exact attempt remains evidence even
					// when the supervisor could not confirm process termination.
					// Keep the unknown-billing event and uncertain status: this is
					// a reported subtotal, never proof of final cost or safe replay.
					raw, readErr := model.ReadProcessEvidence(filepath.Join(root, "cells", id, strconv.Itoa(row.Attempt)+".stdout.json"), model.MaxOutputBytes)
					if readErr == nil {
						if cost, ok := provider.HaikuReportedCost(raw); ok {
							// An unusable report (invalid or out of range) is ignored: the
							// unknown-billing event recorded below still marks the cost unknown.
							_ = row.AddCost(cost)
						}
					}
					provider.RecordLegacyCostUnknown(current, row, clock.ActiveClock.Now().UTC())
				}
				current.Event("recovered", id, nil)
			}
			return nil
		})
		checkpoint.Unlock(lease)
		if e != nil {
			return e
		}
	}
	return graph.ReconcileParents(root)
}

func Run(root string, opts model.Options) (code int, runErr error) {
	if err := checkpoint.RejectQuarantinedRun(root); err != nil {
		return 1, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return 1, err
	}
	controller, err := checkpoint.FileLock(filepath.Join(root, "controller.lock"), true)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return 1, errors.New("a controller is already running")
	}
	if err != nil {
		return 1, err
	}
	defer checkpoint.Unlock(controller)
	if err := checkpoint.RejectQuarantinedRun(root); err != nil {
		return 1, err
	}
	sizing, serr := sizing.LoadRunSizing(root, sizing.ActiveSizingPath)
	if serr != nil {
		return 1, serr
	}
	// nil unless the run opted into admission control, so the default costs nothing.
	governor, gerr := admission.LoadRun(root, admission.ActiveSpec, opts.Workers, admission.Deps{DiagnoseLimit: diagnoseLimit})
	if gerr != nil {
		return 1, gerr
	}
	if governor != nil {
		defer governor.Close()
	}
	previous, err := checkpoint.ReadState(root)
	if err != nil {
		return 1, err
	}
	if previous.Control == "down" {
		for id := range previous.Tasks {
			lease, e := checkpoint.FileLock(filepath.Join(root, "cells", id, "lease"), true)
			if e != nil {
				return 1, errors.New("down is still draining workers; resume after they stop")
			}
			checkpoint.Unlock(lease)
		}
	}
	if note := unqualifiedSizeNote(len(previous.Tasks)); note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
	if err = checkpoint.Update(root, func(s *model.State) error {
		if err := executor.AdmitUnbudgetedExecution(s); err != nil {
			return err
		}
		s.Control = "run"
		model.SaveCallLimits(s, opts)
		applySchedulingOrder(s, ActiveSchedulingOrder)
		if opts.Retry {
			for id, row := range s.Tasks {
				if row.Status == "failed" {
					if checkpoint.HasTurnSemantics(s.Plan.APIVersion) && row.ExpansionHash != "" {
						fmt.Fprintf(os.Stderr, "Skipped failed turn %s: its accepted result and descendant admissions are already committed. Retry failed descendants or inspect/recover the inconsistent parent state.\n", id)
						continue
					}
					if !graph.ReplaySafe(s, row.Spec) {
						fmt.Fprintf(os.Stderr, "Skipped failed node %s: provider %s is not safe for automatic replay. Inspect its outcome, then explicitly retry with: irrigator retry %q %q\n", id, checkpoint.ProviderName(s, row.Spec), root, id)
						continue
					}
					row.CostUnknown = false
					row.CostBasis = ""
					row.Usage = nil
					row.Model = ""
					row.Generation++
					row.OperationID = model.OperationID(s.RunID, id, row.Generation)
					row.Result = nil
					row.Validation = ""
					row.Status, row.Error = "pending", ""
					if checkpoint.ManagedRun(s) {
						row.BindingDigest = model.ManagedCurrentBinding(s, model.ManagedProfile(s.Plan, row.Spec)).Digest
					}
					if checkpoint.HasTurnSemantics(s.Plan.APIVersion) {
						row.ExpansionHash = ""
					}
				}
			}
		}
		s.Event("resumed", "", map[string]int{"workers": opts.Workers})
		if checkpoint.HasTurnSemantics(s.Plan.APIVersion) {
			return checkpoint.ValidateTurnState(s)
		}
		return nil
	}); err != nil {
		return 1, err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	ui := dashboard.NewTerminalUI(os.Stdout, root)
	if ui != nil {
		defer ui.Close()
	}
	if perr := session.PublishSession(session.ActiveSessionRegistry, root, previous.RunID); perr != nil {
		fmt.Fprintln(os.Stderr, "warning: run NOT registered in the session registry; it may be unavailable in the session registry:", perr)
	}
	executor, err := executor.ResolveWorkerExecutor(root, executor.ActiveExecutor)
	if err != nil {
		return 1, err
	}
	notifier, err := approvals.NewRunNotifier(root, approvals.ActiveNotify, os.Stderr)
	if err != nil {
		return 1, err
	}
	defer notifier.Flush()
	children := map[string]*controllerChild{}
	ownedChildren := map[string]*controllerChild{}
	defer func() {
		if runErr != nil && len(ownedChildren) > 0 {
			if drainErr := drainControllerChildren(root, ownedChildren, 3*time.Second, 8*time.Second); drainErr != nil {
				runErr = errors.Join(runErr, drainErr)
			}
		}
	}()
	wakeup := make(chan struct{}, 1)
	last := ""
	watch := checkpoint.StateWatch{Root: root, Refresh: controllerIdleRefresh}
	for {
		select {
		case <-signals:
			if err := checkpoint.SetControl(root, "pause"); err != nil {
				return 1, err
			}
		default:
		}
		phasetrace.Emit("ctl", "pass_start", "")
		// Stamp the checkpoint before this pass reads it: a publication that
		// races the pass then still ends the next wait.
		watch.Due(clock.ActiveClock.Now())
		// Experimental channels: post newly verified outputs (idempotent).
		if err = messaging.PublishChannels(root); err != nil {
			return 1, err
		}
		if err = messaging.ProcessMailbox(root, 32); err != nil {
			return 1, err
		}
		if err = Reconcile(root); err != nil {
			return 1, err
		}
		if err = graph.ProcessRevisionProposals(root); err != nil {
			return 1, err
		}
		s, err := checkpoint.ReadState(root)
		if err != nil {
			return 1, err
		}
		notifier.Observe(s)
		phasetrace.Emit("ctl", "pass_reads_done", "")
		var snapshot strings.Builder
		snapshot.WriteString(s.Control)
		for _, spec := range s.AllTasks() {
			fmt.Fprintf(&snapshot, "%s:%s;", spec.ID, s.Tasks[spec.ID].Status)
		}
		if ui != nil {
			ui.Render(s, clock.ActiveClock.Now())
		} else if snapshot.String() != last {
			dashboard.Display(s, root)
			last = snapshot.String()
		}
		for id, child := range children {
			select {
			case <-child.done:
				childErr := child.err
				delete(children, id)
				if childErr != nil {
					return 1, fmt.Errorf("worker %s exited: %w; resume to recover", id, childErr)
				}
			default:
			}
		}
		busy := map[string]bool{}
		for id := range children {
			busy[id] = true
		}
		if e := markHeldLeases(root, s.AllTasks(), busy); e != nil {
			return 1, e
		}
		phasetrace.Emit("ctl", "pass_probe_done", "")
		// A worker can commit and release its lease between reconcile and this
		// scan. Reconcile that response before declaring the run drained/blocked.
		needsReconcile := false
		for id, row := range s.Tasks {
			if !busy[id] && ((row.Status == "produced" && s.Control != "down") || row.Status == "running") {
				needsReconcile = true
			}
		}
		if needsReconcile {
			continue
		}
		var admissionHold admission.HoldKind
		var minPoll time.Duration
		if s.Control != "run" {
			if len(busy) == 0 {
				return 0, nil
			}
		} else {
			var ready []string
			canBegin := managed.SnapshotAdmissionCheck(s)
			for _, spec := range s.AllTasks() {
				if s.Tasks[spec.ID].Status != "pending" || s.Tasks[spec.ID].CancelRequested || busy[spec.ID] {
					continue
				}
				ok := true
				for _, d := range spec.DependsOn {
					ok = ok && s.Tasks[d].Status == "verified"
				}
				if ok && canBegin(s.Tasks[spec.ID]) == nil {
					ready = append(ready, spec.ID)
				}
			}
			orderReady(s, ready)
			slots := opts.Workers - len(busy)
			slotsBeforeSizing := slots
			// dispatchable is everything the dependency, budget and sizing gates
			// allow; ready is what the environment lets start right now. Without
			// admission control they are the same list.
			dispatchable := ready
			if sizing != nil && governor == nil {
				ready, slots = sizing.Admit(s, ready, busy, slots, opts.Budget)
				dispatchable = ready
			} else if sizing != nil {
				// Sizing's concurrency cap does not depend on which tasks are
				// offered, so read it first and let the envelope see it.
				_, slots = sizing.Admit(s, nil, busy, slotsBeforeSizing, opts.Budget)
				dispatchable, _ = sizing.Admit(s, ready, busy, slotsBeforeSizing, opts.Budget)
			}
			if governor != nil {
				if slots < slotsBeforeSizing {
					governor.NoteSizing(len(busy)+slots, "plan sizing caps concurrency")
				} else {
					governor.NoteSizing(admission.Unlimited, "")
				}
				// Admission decides task by task while sizing picks, so tasks the
				// environment will not start never use up sizing's picks and
				// the tasks queued behind them still get their turn.
				gate, env := governor.Gate(s, busy, slots)
				admissionHold, minPoll = env.Hold, env.MinPoll
				if sizing != nil {
					ready, _ = sizing.AdmitThrough(s, ready, busy, slotsBeforeSizing, opts.Budget, gate)
				} else {
					var admitted []string
					for _, id := range dispatchable {
						if gate.Done() {
							break
						}
						if gate.Try(id) {
							admitted = append(admitted, id)
						}
					}
					ready = admitted
				}
			}
			for _, id := range ready {
				if slots <= 0 {
					break
				}
				slots--
				binary, e := os.Executable()
				if e != nil {
					return 1, e
				}
				attempt := s.Tasks[id].Attempt + 1
				workerArgs := []string{"_worker", root, id, "--operation", s.Tasks[id].OperationID, "--timeout", opts.Timeout.String(), "--budget", strconv.FormatFloat(opts.Budget, 'f', -1, 64)}
				phasetrace.Emit("ctl", "dispatch", id)
				cmd, process, release, e := executor.Start(binary, root, s.RunID, id, attempt, workerArgs)
				if e != nil {
					return 1, e
				}
				phasetrace.Emit("ctl", "spawned", id)
				child := &controllerChild{process: process, done: make(chan struct{}), attempt: attempt}
				children[id] = child
				ownedChildren[id] = child
				commandflags.GoLabeled(func() {
					child.err = cmd.Wait()
					phasetrace.Emit("ctl", "reaped", id)
					release()
					close(child.done)
					select {
					case wakeup <- struct{}{}:
					default:
					}
				}, "irrigator.role", "worker-wait", "run.id", s.RunID, "task.id", id, "attempt", strconv.Itoa(attempt))
			}
			// Nothing running and nothing startable is "blocked", unless work is
			// waiting only because the environment is holding admission: that is
			// transient, so the run stays alive and resumes when the signal clears.
			// A permanent hold is not.
			held := len(dispatchable) > 0 && len(ready) == 0 && admissionHold != admission.HoldPermanent
			if len(busy) == 0 && len(dispatchable) == 0 || len(busy) == 0 && len(ready) == 0 && !held {
				complete := true
				for _, row := range s.Tasks {
					complete = complete && row.Status == "verified"
				}
				control, code := "blocked", 1
				if complete {
					control, code = "complete", 0
				}
				if err = checkpoint.Update(root, func(s *model.State) error {
					s.Control = control
					s.Event(control, "", nil)
					if checkpoint.ManagedRun(s) && control == "blocked" {
						canBegin := managed.SnapshotAdmissionCheck(s)
						for id, row := range s.Tasks {
							if row.Status == "pending" {
								if err := canBegin(row); err != nil {
									s.Event("budget_blocked", id, err.Error())
								}
							}
						}
					}
					graph.RecordAdaptiveOutcome(s, control, clock.ActiveClock.Now().UTC())
					return nil
				}); err != nil {
					return 1, err
				}
				s, err = checkpoint.ReadState(root)
				if err != nil {
					return 1, err
				}
				notifier.Observe(s)
				if ui != nil {
					ui.Render(s, clock.ActiveClock.Now())
				} else {
					dashboard.Display(s, root)
				}
				return code, nil
			}
		}
		// Local completions wake the scheduler immediately. Polling remains a
		// recovery fallback for adopted workers and external control requests.
		phasetrace.Emit("ctl", "wait_start", "")
		watch.Refresh = controllerIdleRefresh
		if minPoll > watch.Refresh {
			// A sensor asked for slower polling, but polling is also how an external
			// pause or cancel is noticed, and the control plane is never gated, so
			// the request is honored only up to a bound.
			watch.Refresh = min(minPoll, maxAdmissionPoll)
		}
		if waitForWork(clock.ActiveClock, &watch, wakeup, signals, func(now time.Time) {
			if ui != nil {
				ui.RenderIdle(s, now)
			}
		}) {
			if err := checkpoint.SetControl(root, "pause"); err != nil {
				return 1, err
			}
		}
		phasetrace.Emit("ctl", "wait_end", "")
	}
}

// diagnoseLimit adapts provider.DiagnoseLimit for the admission rate-limit
// sensor, which must not import the provider package.
func diagnoseLimit(root, task string, attempt int, now time.Time) (admission.LimitEvidence, error) {
	advisory, err := provider.DiagnoseLimit(root, task, attempt, now)
	if err != nil {
		return admission.LimitEvidence{}, err
	}
	return admission.LimitEvidence{Limited: advisory.Status != "no_limit_evidence", ResetAt: advisory.ResetAt}, nil
}

// markHeldLeases marks in busy every task whose cell lease is held by any
// process, including workers this controller did not start. The recovery-
// authority check is one walk for the whole run: repeating it inside every lease
// probe cost about a second per pass at 10,000 tasks. Workers still make their
// own full check when they take their lease.
func markHeldLeases(root string, tasks []model.Task, busy map[string]bool) error {
	if err := checkpoint.RejectRecoveryRun(root); err != nil {
		return err
	}
	for _, spec := range tasks {
		held, err := checkpoint.ProbeLease(filepath.Join(root, "cells", spec.ID, "lease"))
		if err != nil {
			return err
		}
		if held {
			busy[spec.ID] = true
		}
	}
	return nil
}

// controllerIdleRefresh bounds how long an idle controller goes without a full
// scheduling pass when nothing wakes it.
const controllerIdleRefresh = time.Second

// maxAdmissionPoll is the longest an admission sensor can stretch the idle poll.
const maxAdmissionPoll = 5 * time.Second

// waitForWork blocks between scheduling passes and reports whether a signal
// ended the wait. A local child exit or a signal ends it at once. Otherwise it
// polls every 50ms but ends the wait only when watch is due: state.json was
// replaced (control requests, mailbox messages, revision proposals and adopted
// workers' commits are all checkpoint publications) or the refresh interval has
// passed (a lease released without a publication). A scheduling pass decodes
// the checkpoint several times and probes every cell lease, which on a large
// run costs far more than the stat that lets an idle tick skip it. idle runs on
// every skipped tick, so a terminal dashboard keeps its clock moving.
func waitForWork(c clock.Clock, watch *checkpoint.StateWatch, wakeup <-chan struct{}, signals <-chan os.Signal, idle func(time.Time)) (signalled bool) {
	for {
		select {
		case <-wakeup:
			return false
		case <-signals:
			return true
		case <-c.After(50 * time.Millisecond):
			now := c.Now()
			if watch.Due(now) {
				return false
			}
			idle(now)
		}
	}
}

// A controller only signals process handles it created. Persisted worker and
// provider PIDs remain diagnostic evidence, never cleanup targets.
type controllerChild struct {
	process executor.ChildProcess
	attempt int
	done    chan struct{}
	err     error // published by closing done; never read before completion
}

func controllerFailureDown(root string) error {
	return (checkpoint.FileCheckpointStore{Root: root}).Update(context.Background(), checkpoint.CheckpointUpdateOptions{Nonblocking: true}, func(s *model.State) error {
		if s.Control == "down" {
			return checkpoint.ErrUnchanged
		}
		s.Control = "down"
		s.Event("controller_failed", "", map[string]string{"action": "drain_owned_workers"})
		return nil
	})
}

func drainControllerChildren(root string, children map[string]*controllerChild, grace, limit time.Duration) error {
	return drainControllerChildrenWithClock(clock.ActiveClock, root, children, grace, limit)
}

// drainControllerChildrenWithClock measures the grace and limit deadlines and
// paces its polling with the same clock, so neither can drift from the other.
// Nothing here blocks except clock.Sleep, which returns after one 20ms step; the
// loop always ends once every child is confirmed gone or limit has elapsed.
func drainControllerChildrenWithClock(clock clock.Clock, root string, children map[string]*controllerChild, grace, limit time.Duration) error {
	started := clock.Now()
	var cleanupErrors []error
	if err := controllerFailureDown(root); err != nil {
		cleanupErrors = append(cleanupErrors, fmt.Errorf("cannot persist controller shutdown: %w", err))
	}
	for _, child := range children {
		select {
		case <-child.done:
			continue
		default:
		}
		if err := child.process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("signal owned worker: %w", err))
		}
	}
	escalated := false
	for {
		pending := []string{}
		escalateNow := !escalated && clock.Now().Sub(started) >= grace
		for id, child := range children {
			select {
			case <-child.done:
			default:
				pending = append(pending, id)
				if escalateNow {
					if err := child.process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
						cleanupErrors = append(cleanupErrors, fmt.Errorf("stop owned worker: %w", err))
					}
				}
				continue
			}
			// The supervisor retains the same cell lease after a worker dies, until
			// its own provider group has drained. Do not return merely after Wait.
			lease, err := checkpoint.FileLock(filepath.Join(root, "cells", id, "lease"), true)
			if err != nil {
				pending = append(pending, id)
				continue
			}
			unresolved, markerErr := launch.UnresolvedProcess(filepath.Join(root, "cells", id), child.attempt)
			checkpoint.Unlock(lease)
			if unresolved || markerErr != nil {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("provider cleanup unconfirmed for %s; inspect process evidence before resuming", id))
			}
		}
		if escalateNow {
			escalated = true
		}
		if len(pending) == 0 {
			return errors.Join(cleanupErrors...)
		}
		if clock.Now().Sub(started) >= limit {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("owned worker cleanup unconfirmed for %s; inspect the run before resuming", strings.Join(pending, ",")))
			return errors.Join(cleanupErrors...)
		}
		clock.Sleep(20 * time.Millisecond)
	}
}

// unqualifiedSizeNote labels a graph larger than the size that has been measured
// end to end. It is a note and not a refusal: such a run proceeds with every
// safety feature on.
func unqualifiedSizeNote(tasks int) string {
	if tasks <= model.QualifiedGraphTasks {
		return ""
	}
	return fmt.Sprintf("note: this run has %d tasks, above the %d that we have tested. It runs with the same safety features, but throughput, memory and restore time at this size are untested and are expected to degrade, because each commit still touches the whole task table (docs/scale-checks.md).", tasks, model.QualifiedGraphTasks)
}
