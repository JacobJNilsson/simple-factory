package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Tick does the periodic work. A step that fails does not stop the later steps, and Tick returns every error.
func (e *Engine) Tick() error {
	e.lock()
	defer e.mu.Unlock()
	if e.down.Load() {
		return nil
	}
	e.inTick = true
	defer func() { e.inTick, e.tickList = false, nil }()
	var errs []error
	for _, step := range []func() error{e.applyPause, e.pickUpDrops, e.sendKeptRestartNote, e.sendLeadTexts, e.wakeSessions, e.startQueued, e.noteBlocks, e.resendNotes, e.retryCleanup, e.checkWorkers, e.archiveDone} {
		// A step can be slow, so a report that arrived during it takes effect before the next one.
		e.applyHooks()
		errs = append(errs, step())
	}
	return errors.Join(errs...)
}

// tickTasks returns the tasks, and in a tick it loads them at most once between two task writes.
// Callers must not change the returned slice in place.
func (e *Engine) tickTasks() ([]task.Task, error) {
	if e.tickList != nil {
		return e.tickList, nil
	}
	tasks, err := e.st.Tasks()
	if e.inTick && err == nil {
		e.tickList = tasks
	}
	return tasks, err
}

// archiveDone archives the done and cancelled tasks that ended their archive time ago or earlier. A zero Updated counts as old enough.
func (e *Engine) archiveDone() error {
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	now := e.c.Now()
	applied := map[string]time.Duration{}
	ids, err := e.archive(tasks, func(t task.Task) bool {
		after := e.archiveTime(t.State)
		applied[t.ID] = after
		return after != 0 && now.Sub(t.Updated) >= after
	})
	for _, id := range ids {
		e.logf("archived task %s after %s", id, applied[id])
	}
	return err
}

// archiveTime returns how long a task that ended in state stays in the task list, and 0 when sfy keeps it there.
// A cancelled task takes the shorter of the two settings, unless one of them is 0.
func (e *Engine) archiveTime(state task.State) time.Duration {
	done, cancelled := e.cfg.ArchiveAfter, e.cfg.ArchiveCancelledAfter
	switch {
	case state != task.Cancelled:
		return done
	case done == 0 || cancelled == 0:
		return cancelled
	}
	return min(done, cancelled)
}

// startQueued gives the free slots under max_workers and max_workers_machine to the tasks that wait for a slot, oldest wait first.
// It then starts workers for the oldest ready queued tasks while a slot stays free.
// A free machine slot that another waiting factory with fewer active tasks gets first counts as no free slot.
// A task that the start hook holds back does not start and does not wait for a slot.
// It counts the machine only when a task could go on or start. When it cannot count, it starts nothing and keeps the slot waits as they are.
// During a pause it gives no slot, starts no worker and shows no slot wait.
func (e *Engine) startQueued() error {
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	running, ready := slots.Count(tasks)
	waiters := slots.Waiters(tasks)
	// notWaiting names the ready tasks that wait for no slot: first those that the start hook holds back, later also those that started.
	notWaiting := e.heldByHook(ready)
	queued := stillWaiting(nil, ready, notWaiting)
	errs := []error{e.noteCancelledDeps(tasks)}
	_, paused := e.paused()
	if paused != e.pausedShown {
		e.pausedShown = paused
		errs = append(errs, e.refreshStatus())
	}
	if paused {
		// A wait of a queued task starts again after the pause.
		clear(e.slotWait)
		return errors.Join(append(errs, e.showWait(nil))...)
	}
	claim, ok, err := e.claimMachine(len(waiters)+len(queued) > 0 && running < e.cfg.MaxWorkers)
	if !ok {
		if err == nil {
			// Another factory holds the lock, so the machine holds the queued tasks back.
			now := e.c.Now()
			for _, t := range queued {
				if _, ok := e.slotWait[t.ID]; !ok {
					e.slotWait[t.ID] = now
				}
			}
			err = e.showWait(slices.Concat(waiters, queued))
		}
		return errors.Join(append(errs, err)...)
	}
	if claim != nil {
		defer claim.Release()
	}
	running, waiters, err = e.grantSlots(waiters, queued, claim, running)
	errs = append(errs, err)
	budget := hookBudget
	for _, t := range queued {
		if running >= e.cfg.MaxWorkers || e.machineHolds(claim, running, e.waitedSince(stillWaiting(waiters, ready, notWaiting))) != nil {
			break
		}
		if !e.askStart(t, running, claim, &budget) {
			notWaiting[t.ID] = true
			continue
		}
		if err := e.startWorker(t); err != nil {
			errs = append(errs, err)
			continue
		}
		notWaiting[t.ID] = true
		running++
	}
	localFull := running >= e.cfg.MaxWorkers
	var machine *slots.Load
	if !localFull {
		machine = e.machineHolds(claim, running, e.waitedSince(stillWaiting(waiters, ready, notWaiting)))
	}
	errs = append(errs, e.noteSlotWaits(tasks, waiters, notWaiting, localFull, machine))
	var held []task.Task
	if machine != nil {
		held = stillWaiting(waiters, ready, notWaiting)
	}
	errs = append(errs, e.showWait(held))
	return errors.Join(errs...)
}

// noteSlotWaits sends the lead one note for the ready queued tasks without a slot, and again when another blocked agent holds a slot.
// While every slot holds running work and no task waits to go on, only a max_workers_machine hold gets a note.
func (e *Engine) noteSlotWaits(tasks, waiters []task.Task, notWaiting map[string]bool, localFull bool, machine *slots.Load) error {
	now := e.c.Now()
	e.trackQueue(tasks, notWaiting, localFull || machine != nil, now)
	if !e.queueChecked {
		e.queueChecked = true
		e.loadQueueNote()
	}
	if len(e.slotWait) == 0 {
		if len(waiters) == 0 {
			e.keepQueueNote(store.QueueNote{})
		}
		return nil
	}
	if e.cfg.QueueWaitNote == 0 {
		return nil
	}
	blocked := e.blockedInSlots(tasks)
	first := e.firstInQueue(tasks)
	waited := now.Sub(e.slotWait[first])
	gained := slices.ContainsFunc(blocked, func(id string) bool { return !slices.Contains(e.queueNote.Blocked, id) })
	switch {
	case e.queueNote.Sent && !gained:
		// A task that left the list counts as new when it comes back.
		e.keepQueueNote(store.QueueNote{Sent: true, First: first, Blocked: blocked})
		return nil
	case !e.queueNote.Sent && waited < e.cfg.QueueWaitNote:
		return nil
	case len(waiters) == 0 && len(blocked) == 0 && machine == nil:
		return nil
	}
	if err := e.message("lead", "sfy", e.slotWaitNote(first, waited, machine, waiters, blocked, now)); err != nil {
		return err
	}
	e.keepQueueNote(store.QueueNote{Sent: true, First: first, Blocked: blocked})
	return nil
}

// loadQueueNote takes over the stored queue note while the task that it names still waits.
// Otherwise the queue is a new one, and the stored note goes too, so that no later restart takes it over.
func (e *Engine) loadQueueNote() {
	note, err := e.st.QueueNote()
	if err != nil {
		e.logf("cannot read the queue note, so the queue counts as new: %v", err)
		return
	}
	e.queueNote = note
	if _, waits := e.slotWait[note.First]; !waits {
		e.keepQueueNote(store.QueueNote{})
	}
}

// keepQueueNote makes note the queue note and stores it when it differs, so a later sfy process knows it.
// A failed save goes to the log, and this process still goes by note.
func (e *Engine) keepQueueNote(note store.QueueNote) {
	old := e.queueNote
	if note.Sent == old.Sent && note.First == old.First && slices.Equal(note.Blocked, old.Blocked) {
		return
	}
	e.queueNote = note
	if err := e.st.SaveQueueNote(note); err != nil {
		e.logf("cannot save the queue note, so a restart may send it again: %v", err)
	}
}

// trackQueue keeps in slotWait when each task of the queue began to wait. full is true when no queued task can take a slot.
func (e *Engine) trackQueue(tasks []task.Task, notWaiting map[string]bool, full bool, now time.Time) {
	ready := map[string]bool{}
	for _, t := range tasks {
		if full && t.State == task.Queued && len(t.WaitingOn(tasks)) == 0 && !notWaiting[t.ID] {
			ready[t.ID] = true
		}
	}
	for id := range ready {
		if _, ok := e.slotWait[id]; !ok {
			e.slotWait[id] = now
		}
	}
	maps.DeleteFunc(e.slotWait, func(id string, _ time.Time) bool { return !ready[id] })
}

// blockedInSlots returns the ids of the tasks whose running blocked agent holds a slot.
func (e *Engine) blockedInSlots(tasks []task.Task) []string {
	var ids []string
	for _, t := range tasks {
		if _, open := e.openBlock(t); open && t.HoldsSlot() {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// firstInQueue returns the id of the queued task that has waited longest, and of two that waited as long the lower number.
func (e *Engine) firstInQueue(tasks []task.Task) string {
	first := ""
	for _, t := range tasks {
		since, queued := e.slotWait[t.ID]
		if queued && (first == "" || since.Before(e.slotWait[first])) {
			first = t.ID
		}
	}
	return first
}

// slotWaitNote builds the note that tells the lead why the queue waits for a slot. first is the queued task that has waited longest.
// It counts the machine's active tasks when machine is set, and names the slot waiters that go on first.
// blocked holds the tasks whose blocked agent holds a slot.
func (e *Engine) slotWaitNote(first string, waited time.Duration, machine *slots.Load, waiters []task.Task, blocked []string, now time.Time) string {
	head := fmt.Sprintf("Task %s has waited %s for a worker slot.", first, minutes(waited))
	if n := len(e.slotWait); n > 1 {
		head = fmt.Sprintf("%d tasks wait for a worker slot. Task %s is first and has waited %s.", n, first, minutes(waited))
	}
	parts := []string{head}
	if machine != nil {
		parts = append(parts, machine.Sentences(e.cfg.MaxWorkersMachine))
	}
	for _, w := range waiters {
		parts = append(parts, fmt.Sprintf("Task %s has waited %s for a slot to go on.", w.ID, minutes(now.Sub(w.SlotWait))))
	}
	switch {
	case len(blocked) == 1:
		parts = append(parts, fmt.Sprintf("A blocked agent holds a slot in task %s.", blocked[0]))
	case len(blocked) > 1:
		parts = append(parts, fmt.Sprintf("Blocked agents hold slots in tasks %s.", strings.Join(blocked, ", ")))
	}
	return strings.Join(parts, " ")
}

// minutes writes a duration in whole minutes, rounded down.
func minutes(d time.Duration) string {
	switch n := int(d / time.Minute); n {
	case 0:
		return "less than a minute"
	case 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", n)
	}
}

// noteCancelledDeps tells the lead once of each queued task that waits for a cancelled task, with one message for all new pairs.
// The waiting task stays queued, and the lead edits or cancels it.
func (e *Engine) noteCancelledDeps(tasks []task.Task) error {
	state := map[string]task.State{}
	for _, t := range tasks {
		state[t.ID] = t.State
	}
	// told keeps the sent pairs that still hold, so a pair that ends and comes back gets a new line.
	told := map[string]bool{}
	var keys, notes []string
	for _, t := range tasks {
		if t.State != task.Queued {
			continue
		}
		for _, dep := range t.After {
			if state[dep] != task.Cancelled {
				continue
			}
			key := t.ID + ">" + dep
			if e.depNoted[key] {
				told[key] = true
				continue
			}
			keys = append(keys, key)
			notes = append(notes, fmt.Sprintf("Task %s waits for %s, which is cancelled. Edit or cancel task %s.", t.ID, dep, t.ID))
		}
	}
	e.depNoted = told
	if len(notes) == 0 {
		return nil
	}
	if err := e.message("lead", "sfy", strings.Join(notes, "\n")); err != nil {
		return err
	}
	for _, key := range keys {
		e.depNoted[key] = true
	}
	return nil
}

// maxStartFailures is how many starts in a row may fail before the task moves to escalated.
const maxStartFailures = 3

// startWorker saves the task as working before it starts the session, so a crash leaves a record of the workspace.
// A failure puts the task back in queued. A workspace that Remove could not delete stays in Dir, and the next try reuses it.
// A reopened task has earlier work in its workspace, so a failed start keeps the workspace.
// The worker is the first agent of the task's start list, which Runnable and the List check make a claude agent that ends at done.
func (e *Engine) startWorker(t task.Task) error {
	first, err := e.proc.First(e.sess.startList(t))
	if err != nil {
		return e.startFailed(t, fmt.Errorf("task %s: %w", t.ID, err))
	}
	prompt, pending := workerPrompt(t), t.Pending
	if a := e.proc.Agents[first.Agent]; a.Message != "" {
		prompt += "\n" + a.Message + "\n"
	}
	// The folder of a reopened task holds earlier work, and so does the folder of a returned claim with no repo.
	keep := t.Reopened || t.Repo == "" && t.Dir != ""
	p, err := e.w.Prepare(t)
	t.Branch, t.Lease, t.PushURL = p.Branch, p.Lease, p.PushURL
	if err != nil {
		return e.startFailed(t, fmt.Errorf("task %s: %w", t.ID, err))
	}
	dir := p.Dir
	t.StartWork(dir)
	t.MoveTo(first)
	if err := e.save(t); err != nil {
		return errors.Join(err, e.discard(t, keep))
	}
	if err := e.sess.start(t, first.Agent, prompt); err != nil {
		rmErr := e.discard(t, keep)
		t.RequeueAfterFailedStart(pending, rmErr == nil && !keep)
		return e.startFailed(t, errors.Join(fmt.Errorf("task %s: start worker: %w", t.ID, err), rmErr, e.save(t)))
	}
	delete(e.startFails, t.ID)
	delete(e.checking, t.ID)
	return nil
}

// discard removes the workspace of a task whose start failed, unless keep says that it holds earlier work.
func (e *Engine) discard(t task.Task, keep bool) error {
	if keep {
		return nil
	}
	return e.w.Remove(t)
}

// workerPrompt returns the first message of a worker: the task file, then the feedback that no worker has read.
// A reopened task also gets a note about its earlier work.
func workerPrompt(t task.Task) string {
	prompt := "Do this task.\n\n" + t.Markdown()
	if t.Reopened {
		prompt = "Do this task again. It was finished, then feedback came in.\n\n" + t.Markdown()
	}
	for _, f := range t.Pending {
		prompt += "\nFeedback:\n\n" + f + "\n"
	}
	if t.Repo != "" {
		prompt += "\n" + holdPush + "\n"
	}
	if t.HoldsPush() {
		prompt += "\n" + operatorHold + "\n"
	}
	if t.Reopened {
		prompt += "\nThis workspace and its branch hold the earlier work. The branch may already be pushed or integrated into the default branch. Address the feedback on top of that work.\n"
	}
	return prompt
}

// startFailed counts a failed start. After maxStartFailures in a row the task moves to escalated and the lead hears of it.
func (e *Engine) startFailed(t task.Task, err error) error {
	e.startFails[t.ID]++
	var pre *session.PreflightError
	// A failed preflight check stays failed until the operator fixes the machine, so retries only lose time.
	if !errors.As(err, &pre) && e.startFails[t.ID] < maxStartFailures {
		return err
	}
	delete(e.startFails, t.ID)
	// Only the start of a reviewer fails while the task waits for a verdict.
	who := "worker"
	if t.AwaitsVerdict() {
		who = "reviewer"
	}
	why := fmt.Sprintf("Its %s failed to start %d times. Last error: %v", who, maxStartFailures, err)
	if pre != nil {
		why = fmt.Sprintf("Its %s cannot start. Fix this, then run sfy task resume %s: %v", who, t.ID, pre.Msg)
	}
	return errors.Join(err, e.escalateTask(t, why, true))
}

// resendNotes gives the late notes to the lead, the workers of active tasks and the reviewers whose verdict a task awaits.
func (e *Engine) resendNotes() error {
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	names := []string{"lead"}
	// A paused session gets no resend and no restart line, so its texts wait with their counts until the resume.
	if _, paused := e.paused(); paused {
		return e.notes.Tick(names)
	}
	for _, t := range tasks {
		if t.Claim.Ref != "" {
			continue
		}
		if t.State.Active() {
			names = append(names, e.workerOf(t))
		}
		if t.State == task.Review && e.waitsForVerdict(t) {
			names = append(names, e.reviewerOf(t))
		}
	}
	return errors.Join(e.notes.Tick(names), e.typeRestartLines(tasks))
}

// restartWaits opens the text that sfy types after a restart to an agent that its task waits for. It takes the task id.
const restartWaits = "sfy restarted. Your task %s waits for you."

// typeRestartLines types the restart text, once, after resend_minutes, to the agent of each task in feedback or review, and tries a failed send again.
// It skips a task that changed since sfy started, and Delivery skips an agent that reported a hook or that sfy started anew.
func (e *Engine) typeRestartLines(tasks []task.Task) error {
	if e.c.Now().Sub(e.started) < time.Duration(e.cfg.ResendMinutes)*time.Minute {
		return nil
	}
	var errs []error
	restart := func(agent, text string) {
		if e.restartTyped[agent] {
			return
		}
		err := e.notes.Restarted(agent, text)
		e.restartTyped[agent] = err == nil
		// A session that takes no input is no failure, and a later tick tries again.
		if !errors.Is(err, delivery.ErrNoInput) {
			errs = append(errs, err)
		}
	}
	for _, t := range tasks {
		switch {
		case t.Claim.Ref != "":
			// A claimed task has no session to type into.
		case t.Updated.After(e.started):
			// A task that changed since the restart has sent its agents a message of its own.
		case !t.SlotWait.IsZero():
			// The line waits for the slot, because sfy holds it until then.
		case t.State == task.Feedback:
			text, err := e.workerRestartText(t)
			errs = append(errs, err)
			restart(e.workerOf(t), text)
		case t.State == task.Review && e.waitsForVerdict(t):
			restart(e.reviewerOf(t), fmt.Sprintf(restartWaits+" Go on with the review.", t.ID))
		}
	}
	return errors.Join(errs...)
}

// workerRestartText returns the restart sentence, followed by the latest feedback or failed verdict of the task, as the worker first got it.
// The agent may have lost that text with the restart. A failed read leaves the sentence alone.
func (e *Engine) workerRestartText(t task.Task) (string, error) {
	text := fmt.Sprintf(restartWaits, t.ID)
	verdicts, err := e.st.Verdicts(t.ID)
	if err != nil || len(verdicts) == 0 {
		return text, err
	}
	switch latest := verdicts[len(verdicts)-1]; {
	case latest.Feedback:
		text += "\n\n" + feedbackNote(t, latest.Body)
	case !latest.Pass:
		text += "\n\n" + failedReviewNote(t.ID, latest.Round, latest.Body)
	}
	return text, nil
}

// retryCleanup repeats the cleanup of done and cancelled tasks that still have a workspace.
// It also ends the sessions of an approved task until they all ended once, in case the stop after the pass failed.
func (e *Engine) retryCleanup() error {
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	var errs []error
	retried, approved := map[string]bool{}, map[string]bool{}
	for _, t := range tasks {
		switch {
		case t.State == task.Approved:
			approved[t.ID] = true
			if !e.sess.ended[t.ID] {
				retried[t.ID] = true
				errs = append(errs, e.retryOne(t, e.endApproved))
			}
		case (t.State == task.Done || t.State == task.Cancelled) && t.Dir != "":
			retried[t.ID] = true
			errs = append(errs, e.retryOne(t, e.cleanup))
		}
	}
	for id := range e.cleanupRetries {
		if !retried[id] {
			delete(e.cleanupRetries, id)
		}
	}
	for id := range e.sess.ended {
		if !approved[id] {
			delete(e.sess.ended, id)
		}
	}
	return errors.Join(errs...)
}

// cleanupRetry is what the tick knows of the failed cleanups of one task.
type cleanupRetry struct {
	// updated is the Updated stamp of the task at the last failure.
	updated time.Time
	// fails counts the failed cleanups in a row.
	fails int
	// skip is the number of ticks left to skip before the next try.
	skip int
	// told is true after sfy told the lead that the cleanup of this task fails.
	told bool
}

// cleanupBackoff is how many ticks a cleanup retry skips after its first failure.
const cleanupBackoff = 10

// cleanupBackoffMax is the longest wait between cleanup retries, about 5 minutes at the 2-second tick.
const cleanupBackoffMax = 150

// cleanupTellAfter is how many cleanup retries in a row fail before sfy tells the lead.
const cleanupTellAfter = 3

// cleanupWaitAfter returns the number of ticks to skip after the given number of failures in a row.
func cleanupWaitAfter(fails int) int {
	wait := cleanupBackoff
	for i := 1; i < fails && wait < cleanupBackoffMax; i++ {
		wait *= 2
	}
	return min(wait, cleanupBackoffMax)
}

// retryOne runs the cleanup step run for one task. After a failure it skips a growing number of ticks, and a change to the task resets the wait.
func (e *Engine) retryOne(t task.Task, run func(task.Task) error) error {
	r := e.cleanupRetries[t.ID]
	if r != nil && !r.updated.Equal(t.Updated) {
		r.fails, r.skip = 0, 0
	}
	if r != nil && r.skip > 0 {
		r.skip--
		return nil
	}
	err := run(t)
	if err == nil {
		delete(e.cleanupRetries, t.ID)
		return nil
	}
	if r == nil {
		r = &cleanupRetry{}
		e.cleanupRetries[t.ID] = r
	}
	r.updated = t.Updated
	r.fails++
	r.skip = cleanupWaitAfter(r.fails)
	if r.fails >= cleanupTellAfter && !r.told {
		merr := e.message("lead", "sfy", fmt.Sprintf("sfy cannot clean up task %s: %v", t.ID, err))
		r.told = merr == nil
		err = errors.Join(err, merr)
	}
	return err
}
