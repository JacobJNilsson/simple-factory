package workspace

import "fmt"

// NoPushURLError reports a task that has no recorded push URL, so sfy does not know where its branch goes.
type NoPushURLError struct {
	Task string
}

func (e *NoPushURLError) Error() string {
	return fmt.Sprintf("task %s has no recorded push URL", e.Task)
}
