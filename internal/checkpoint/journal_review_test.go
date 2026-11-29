package checkpoint

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"

	"github.com/grainulation/irrigator/internal/model"
)

func TestReviewJournalPointerFieldAllocationAndClearing(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(map[bool]string{false: "allocate_usage", true: "clear_usage"}[initial], func(t *testing.T) {
			root := fixture(t, task("a", 0))
			if initial {
				if err := Update(root, func(s *model.State) error { s.Tasks["a"].Usage = &model.TaskUsage{OutputTokens: 2}; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if err := EnableJournal(root); err != nil {
				t.Fatal(err)
			}
			if err := Update(root, func(s *model.State) error {
				if initial {
					s.Tasks["a"].Usage = nil
				} else {
					s.Tasks["a"].Usage = &model.TaskUsage{OutputTokens: 3}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			s, err := ReadState(root)
			if err != nil {
				t.Fatal("acknowledged usage mutation cannot be replayed:", err)
			}
			if initial && s.Tasks["a"].Usage != nil {
				t.Fatal("cleared pointer remained allocated after replay")
			}
			if !initial && (s.Tasks["a"].Usage == nil || s.Tasks["a"].Usage.OutputTokens != 3) {
				t.Fatal("allocated usage missing after replay")
			}
		})
	}
}

func TestReviewJournalWarmCacheIsDetachedAndChecksSourceBytes(t *testing.T) {
	root := journalFixture(t)
	if err := Update(root, func(s *model.State) error {
		s.Tasks["a"].Notes = map[string]string{"source": "kept"}
		s.Control = "pause"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s, err := ReadState(root)
	if err != nil {
		t.Fatal(err)
	}
	s.Tasks["a"].Notes["source"] = "poisoned by reader"
	s.Plan.Tasks[0].Prompt = "poisoned plan"
	next, err := ReadState(root)
	if err != nil || next.Tasks["a"].Notes["source"] != "kept" || next.Plan.Tasks[0].Prompt == "poisoned plan" {
		t.Fatalf("reader mutated cached authority: %+v %v", next, err)
	}
	h, _ := journalMarker(t, root)
	path := filepath.Join(root, h.Storage.Journal)
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		t.Fatal("missing committed journal", err)
	}
	raw[0] = '!'
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(root); err == nil {
		t.Fatal("warm cache concealed committed log corruption")
	}
}

func TestReviewJournalWarmCacheDoesNotConcealSnapshotCorruption(t *testing.T) {
	root := journalFixture(t)
	if _, err := ReadState(root); err != nil {
		t.Fatal(err)
	}
	h, _ := journalMarker(t, root)
	path := filepath.Join(root, h.Storage.Snapshot)
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		t.Fatal("missing snapshot", err)
	}
	raw[0] = '!'
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(root); err == nil {
		t.Fatal("warm cache concealed snapshot corruption")
	}
}

// A warm cache reuses a prefix only when it still describes the same snapshot. A
// marker whose snapshot_sequence changed must go through the cold path, which
// rejects it, instead of being accepted because the cached chain matches.
func TestReviewJournalWarmCacheComparesSnapshotSequence(t *testing.T) {
	root := journalFixture(t)
	if err := (FileCheckpointStore{Root: root}).Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
		s.Event("note", "", map[string]string{"k": "v"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(root); err != nil {
		t.Fatal(err)
	}
	h, raw := journalMarker(t, root)
	if h.Storage.Sequence != 1 || h.Storage.SnapshotSequence != 0 {
		t.Fatalf("unexpected fixture sequences %d/%d", h.Storage.Sequence, h.Storage.SnapshotSequence)
	}
	edited := regexp.MustCompile(`"snapshot_sequence":\s*0`).ReplaceAll(raw, []byte(`"snapshot_sequence": 1`))
	if bytes.Equal(edited, raw) {
		t.Fatal("marker has no snapshot_sequence to edit", string(raw))
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), edited, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(root); err == nil {
		t.Fatal("warm cache accepted a marker whose snapshot_sequence changed")
	}
}

func withDefaultVerifyMode(t *testing.T) {
	t.Helper()
	prior := journalVerifyMode
	journalVerifyMode = ""
	t.Cleanup(func() { journalVerifyMode = prior })
}

func lastEventDetail(t *testing.T, s *model.State) map[string]any {
	t.Helper()
	d, ok := s.Events[len(s.Events)-1].Detail.(map[string]any)
	if !ok {
		t.Fatalf("last event detail is %T", s.Events[len(s.Events)-1].Detail)
	}
	return d
}

// A callback that writes through an event detail it shares with the commit cache
// and then fails must not leave the write in the cache, even without the deep
// guard of the dual verify mode.
func TestReviewFailedCallbackCannotPoisonTheCommitCache(t *testing.T) {
	withDefaultVerifyMode(t)
	root := journalFixture(t)
	store := FileCheckpointStore{Root: root}
	if err := store.Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
		s.Event("note", "", map[string]any{"k": "v"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := store.Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
		lastEventDetail(t, s)["k"] = "poisoned"
		return boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	s, err := ReadState(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastEventDetail(t, s)["k"]; got != "v" {
		t.Fatalf("an aborted callback's write reached later readers: %v", got)
	}
}

func TestReviewPanickingCallbackCannotPoisonTheCommitCache(t *testing.T) {
	withDefaultVerifyMode(t)
	root := journalFixture(t)
	store := FileCheckpointStore{Root: root}
	if err := store.Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
		s.Event("note", "", map[string]any{"k": "v"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		_ = store.Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
			lastEventDetail(t, s)["k"] = "poisoned"
			panic("boom")
		})
	}()
	s, err := ReadState(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastEventDetail(t, s)["k"]; got != "v" {
		t.Fatalf("a panicking callback's write reached later readers: %v", got)
	}
}

// A non-blocking transaction must not wait for another goroutine that holds the
// commit cache while it replays.
func TestReviewNonblockingUpdateDoesNotWaitOnTheCommitCache(t *testing.T) {
	root := journalFixture(t)
	store := FileCheckpointStore{Root: root}
	committedCache.Lock()
	done := make(chan error, 1)
	go func() {
		done <- store.Update(context.Background(), CheckpointUpdateOptions{Nonblocking: true}, func(*model.State) error { return nil })
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		committedCache.Unlock()
		t.Fatal("a non-blocking update waited on the commit cache")
	}
	committedCache.Unlock()
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("want EWOULDBLOCK, got %v", err)
	}
}

// A reader that took the marker just before compaction replaced the journal
// files must read the marker again instead of reporting a healthy run broken.
func TestDecodeStateFromReadsAgainWhenTheMarkerFilesWereReplaced(t *testing.T) {
	root := journalFixture(t)
	_, stale := journalMarker(t, root)
	store := FileCheckpointStore{Root: root}
	for i := 0; i < 300; i++ {
		if err := store.Update(context.Background(), CheckpointUpdateOptions{}, func(s *model.State) error {
			s.Event("note", "", map[string]any{"i": i})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := DecodeState(root, stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the aged marker should name replaced files, got %v", err)
	}
	reads := 0
	s, err := DecodeStateFrom(root, func() ([]byte, error) {
		reads++
		if reads == 1 {
			return stale, nil
		}
		return os.ReadFile(filepath.Join(root, "state.json"))
	})
	if err != nil || s == nil || reads != 2 {
		t.Fatalf("state=%v err=%v reads=%d, want a second read to succeed", s != nil, err, reads)
	}
}
