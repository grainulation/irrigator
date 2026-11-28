package model

import "math"

// QualifiedGraphTasks is the largest graph size that has been measured end to
// end: complete runs, restart and backup/restore. It is a label, not a limit.
// Larger graphs are accepted and run with the same safety features (journal and
// snapshots, backup and restore, resume without re-dispatch); only their
// throughput, memory and restore time have not been measured, and the controller
// says so when one starts. Like cost reporting, the size note is advice.
const QualifiedGraphTasks = 10_000

// MaxGraphTasks is not a policy limit. It is the largest count that plan
// validation and shape arithmetic can represent without overflow, so a nonsense
// max_tasks (negative, or beyond an int32) is rejected. Real size is bounded by
// the machine and by the checkpoint byte limit, which fails with its own error.
const MaxGraphTasks = math.MaxInt32

// DefaultGraphTasks preserves the omitted max_tasks behavior of existing plans.
const DefaultGraphTasks = 128
