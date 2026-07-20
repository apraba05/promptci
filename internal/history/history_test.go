package history_test

import (
	"context"
	"math"
	"path/filepath"
	"sync"
	"testing"

	"github.com/apraba05/promptci/internal/history"
)

func intPointer(value int) *int           { return &value }
func floatPointer(value float64) *float64 { return &value }

func TestStoreRoundTripsRunWithoutSensitivePayloads(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	want := history.Run{
		Name: "capital", Model: "gpt-test", Passed: true, LatencyMS: 42,
		CostUSD: floatPointer(0.001),
		Assertions: []history.Assertion{
			{Position: 0, Type: "contains", Passed: true},
			{Position: 1, Type: "judge", Passed: true, Score: intPointer(5)},
		},
	}
	id, err := store.Save(context.Background(), want)
	if err != nil || id <= 0 {
		t.Fatalf("Save() id = %d, error = %v", id, err)
	}
	got, err := store.Load(context.Background(), id)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.ID != id || got.Name != want.Name || got.Model != want.Model || !got.Passed || got.LatencyMS != 42 || got.CostUSD == nil || *got.CostUSD != 0.001 || len(got.Assertions) != 2 || got.Assertions[1].Score == nil || *got.Assertions[1].Score != 5 || got.CreatedAt.IsZero() {
		t.Fatalf("Load() = %#v", got)
	}
}

func TestStorePreservesUnavailableCost(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id, err := store.Save(context.Background(), history.Run{Name: "x", Model: "m", Passed: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(context.Background(), id)
	if err != nil || got.CostUSD != nil {
		t.Fatalf("run = %#v, error = %v", got, err)
	}
}

func TestStoreRejectsInvalidRunAndMissingID(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Save(context.Background(), history.Run{Name: "", Model: "m"}); err == nil {
		t.Fatal("Save() expected validation error")
	}
	if _, err := store.Load(context.Background(), 999); err == nil {
		t.Fatal("Load() expected missing-run error")
	}
}

func TestStoreSupportsConcurrentProcessStyleWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.db")
	const writers = 8
	stores := make([]*history.Store, writers)
	for index := range stores {
		store, err := history.Open(path)
		if err != nil {
			t.Fatalf("Open(%d) error = %v", index, err)
		}
		stores[index] = store
		defer store.Close()
	}
	var wait sync.WaitGroup
	errors := make(chan error, writers)
	for index, store := range stores {
		wait.Add(1)
		go func(index int, store *history.Store) {
			defer wait.Done()
			_, err := store.Save(context.Background(), history.Run{Name: "concurrent", Model: "m", Passed: true, LatencyMS: int64(index)})
			errors <- err
		}(index, store)
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent Save() error = %v", err)
		}
	}
}

func TestCompareReportsRegressionsAndMetricDeltas(t *testing.T) {
	baseline := history.Run{ID: 1, Name: "capital", Model: "m", Passed: true, LatencyMS: 100, CostUSD: floatPointer(0.01), Assertions: []history.Assertion{{Position: 0, Type: "contains", Passed: true}, {Position: 1, Type: "judge", Passed: true, Score: intPointer(5)}}}
	current := history.Run{ID: 2, Name: "capital", Model: "m", Passed: false, LatencyMS: 130, CostUSD: floatPointer(0.015), Assertions: []history.Assertion{{Position: 0, Type: "contains", Passed: false}, {Position: 1, Type: "judge", Passed: true, Score: intPointer(4)}}}
	diff, err := history.Compare(baseline, current)
	if err != nil {
		t.Fatalf("Compare() error = %v", err)
	}
	if !diff.Regression || len(diff.NewFailures) != 1 || diff.NewFailures[0] != "contains #1" || diff.ScoreDelta == nil || *diff.ScoreDelta != -1 || diff.LatencyDeltaMS != 30 || diff.CostDeltaUSD == nil || math.Abs(*diff.CostDeltaUSD-0.005) > 1e-12 {
		t.Fatalf("Compare() = %#v", diff)
	}
}

func TestCompareRejectsIncompatibleOrIdenticalRuns(t *testing.T) {
	base := history.Run{ID: 1, Name: "a", Model: "m"}
	for _, current := range []history.Run{{ID: 1, Name: "a", Model: "m"}, {ID: 2, Name: "b", Model: "m"}, {ID: 2, Name: "a", Model: "other"}} {
		if _, err := history.Compare(base, current); err == nil {
			t.Fatalf("Compare(%#v) expected error", current)
		}
	}
}
