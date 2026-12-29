package engine

import (
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// statusTasks returns the unarchived tasks of all as status.json lists them, in the order of status.md.
func (e *Engine) statusTasks(all []task.Task) []store.StatusTask {
	var out []store.StatusTask
	for _, t := range store.StatusOrder(all) {
		out = append(out, e.statusTask(t, all))
	}
	return out
}

// statusTask returns t as status.json lists it. The task list shares its fields.
func (e *Engine) statusTask(t task.Task, all []task.Task) store.StatusTask {
	return store.StatusTask{
		ID: t.ID, Title: t.ShownTitle(), State: string(t.State), Label: e.label(t, all), Round: t.Round,
		Agents: store.Agents(t), Updated: t.Updated, QueuedAt: t.QueuedAt, Wait: e.waitOf(t, all), Note: t.Note, Pushed: t.Pushed,
	}
}

// waitOf returns why a task does not move on, by the first rule that matches. It is zero for a task that does not wait.
// A block counts only while its agent runs, and a running shell agent shows in the label instead.
func (e *Engine) waitOf(t task.Task, all []task.Task) store.StatusWait {
	if t.State == task.Escalated {
		return store.StatusWait{Kind: "escalated", Text: t.Reason}
	}
	if e.slotWaits(t) {
		return store.StatusWait{Kind: "slot"}
	}
	if b, ok := e.openBlock(t); ok {
		return store.StatusWait{Kind: "blocked", Text: b.Text}
	}
	switch t.State {
	case task.Held:
		return store.StatusWait{Kind: "held"}
	case task.Queued:
		return e.queuedWait(t, all)
	case task.Review:
		return e.reviewWait(t)
	}
	return store.StatusWait{}
}

// openBlock returns the blocked report of t whose agent still runs.
// A block of an agent that no longer runs, as a reviewer of an earlier round, counts as none.
func (e *Engine) openBlock(t task.Task) (task.Block, bool) {
	if t.Blocked == (task.Block{}) || e.live(t.Blocked.Agent) != nil {
		return task.Block{}, false
	}
	return t.Blocked, true
}

// queuedWait returns the wait of a queued task: the tasks that it waits on, else a full slot under max_workers.
func (e *Engine) queuedWait(t task.Task, all []task.Task) store.StatusWait {
	if waiting := t.WaitingOn(all); len(waiting) > 0 {
		return store.StatusWait{Kind: "after", Tasks: waiting}
	}
	_, paused := e.paused()
	if holders, _ := slots.Count(all); !paused && holders >= e.cfg.MaxWorkers {
		return store.StatusWait{Kind: "slot"}
	}
	return store.StatusWait{}
}

// reviewWait returns the wait of a task in review. A passed review waits for the push.
func (e *Engine) reviewWait(t task.Task) store.StatusWait {
	if t.AwaitsPush() {
		return store.StatusWait{Kind: "push"}
	}
	if _, shell := e.checking[t.ID]; shell {
		return store.StatusWait{}
	}
	return store.StatusWait{Kind: "review"}
}
