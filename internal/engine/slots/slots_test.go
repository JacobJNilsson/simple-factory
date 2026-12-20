package slots_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

var start = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

func ids(tasks []task.Task) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.ID)
	}
	return out
}

func TestCountSeparatesHoldersFromReadyTasks(t *testing.T) {
	tasks := []task.Task{
		{ID: "t1", State: task.Working},
		{ID: "t2", State: task.Working, SlotWait: start},
		{ID: "t3", State: task.Queued},
		{ID: "t4", State: task.Queued, After: []string{"t3"}},
		{ID: "t5", State: task.Queued, After: []string{"t6"}},
		{ID: "t6", State: task.Done},
	}

	holders, ready := slots.Count(tasks)

	if holders != 1 {
		t.Fatalf("holders = %d, want 1", holders)
	}
	want := []string{"t3", "t5"}
	if got := ids(ready); !slices.Equal(want, got) {
		t.Fatalf("ready = %q, want %q", got, want)
	}
}

func TestWaitersGoOldestWaitFirstThenByNumber(t *testing.T) {
	tasks := []task.Task{
		{ID: "t1", State: task.Working},
		{ID: "t2", State: task.Working, SlotWait: start.Add(time.Minute)},
		{ID: "t3", State: task.Working, SlotWait: start},
		{ID: "t4", State: task.Working, SlotWait: start.Add(time.Minute)},
	}

	got := slots.Waiters(tasks)

	want := []string{"t3", "t2", "t4"}
	if names := ids(got); !slices.Equal(want, names) {
		t.Fatalf("waiters = %q, want %q", names, want)
	}
}

func TestHeldReportsTheLoadAtTheCapWithoutAFirstFactory(t *testing.T) {
	others := map[string]int{"web": 2}

	if got := slots.Held(others, nil, 1, start, 4); got != nil {
		t.Fatalf("Held below the cap = %+v, want nil", got)
	}

	got := slots.Held(others, nil, 2, start, 4)
	want := &slots.Load{Local: 2, Others: others}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("Held at the cap = %+v, want %+v", got, want)
	}
}

func TestHeldLeavesTheFreeSlotToTheWaitingFactoryWithTheFewestTasks(t *testing.T) {
	tests := []struct {
		name   string
		others map[string]int
		waits  map[string]slots.Wait
		local  int
		since  time.Time
		want   string
	}{
		{
			name:   "a waiting factory with fewer tasks",
			others: map[string]int{"web": 2},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6}},
			local:  3,
			want:   "web",
		},
		{
			name:  "a waiting factory with no tasks",
			waits: map[string]slots.Wait{"web": {MachineCap: 6}},
			local: 1,
			want:  "web",
		},
		{
			name:   "the waiting factory with the fewest of several",
			others: map[string]int{"api": 2},
			waits:  map[string]slots.Wait{"api": {MachineCap: 6}, "web": {MachineCap: 6}},
			local:  3,
			want:   "web",
		},
		{
			name:   "as many tasks as this factory",
			others: map[string]int{"web": 2},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6}},
			local:  2,
		},
		{
			name:   "fewer tasks and no wait",
			others: map[string]int{"web": 1},
			local:  3,
		},
		{
			name:   "fewer tasks and a wait with a cap that the machine reaches",
			others: map[string]int{"web": 1},
			waits:  map[string]slots.Wait{"web": {MachineCap: 4}},
			local:  3,
		},
		{
			name:   "as many tasks and an earlier wait",
			others: map[string]int{"web": 2},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6, Since: start.Add(-time.Minute)}},
			local:  2,
			since:  start,
			want:   "web",
		},
		{
			name:   "as many tasks and a later wait",
			others: map[string]int{"web": 2},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6, Since: start.Add(time.Minute)}},
			local:  2,
			since:  start,
		},
		{
			name:   "as many tasks and an equal wait",
			others: map[string]int{"web": 2},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6, Since: start}},
			local:  2,
			since:  start,
		},
		{
			name:   "fewer tasks and a later wait",
			others: map[string]int{"web": 1},
			waits:  map[string]slots.Wait{"web": {MachineCap: 6, Since: start.Add(time.Minute)}},
			local:  2,
			since:  start,
			want:   "web",
		},
		{
			name:   "as many tasks as the waiting factory with fewer than this one and a later wait",
			others: map[string]int{"api": 1, "web": 1},
			waits:  map[string]slots.Wait{"api": {MachineCap: 6, Since: start.Add(time.Minute)}, "web": {MachineCap: 6, Since: start.Add(-time.Minute)}},
			local:  2,
			since:  start,
			want:   "web",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slots.Held(tt.others, tt.waits, tt.local, tt.since, 6)

			switch {
			case tt.want == "" && got != nil:
				t.Fatalf("Held = %+v, want nil", got)
			case tt.want != "" && (got == nil || got.First != tt.want):
				t.Fatalf("Held = %+v, want First %q", got, tt.want)
			}
		})
	}
}

func TestSentencesNameEachFactoryThatHasTasks(t *testing.T) {
	tests := []struct {
		name string
		load slots.Load
		want string
	}{
		{
			name: "one task",
			load: slots.Load{Local: 1},
			want: "This machine has 1 active task and max_workers_machine is 3. This factory has 1.",
		},
		{
			name: "one other factory",
			load: slots.Load{Local: 1, Others: map[string]int{"web": 2}},
			want: "This machine has 3 active tasks and max_workers_machine is 3. This factory has 1, and web has 2.",
		},
		{
			name: "other factories in name order, skipping one with none",
			load: slots.Load{Local: 1, Others: map[string]int{"web": 1, "api": 1, "idle": 0}},
			want: "This machine has 3 active tasks and max_workers_machine is 3. This factory has 1, api has 1, and web has 1.",
		},
		{
			name: "a factory that gets the free slot first",
			load: slots.Load{Local: 3, Others: map[string]int{"web": 2}, First: "web"},
			want: "This machine has 5 active tasks and max_workers_machine is 3. This factory has 3, and web has 2. The free slot goes to web first.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.load.Sentences(3)
			if got != tt.want {
				t.Fatalf("Sentences = %q, want %q", got, tt.want)
			}
		})
	}
}
