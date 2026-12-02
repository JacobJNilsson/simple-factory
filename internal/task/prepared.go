package task

// Prepared is what a worker start fixes for a task: its folder, its branch, its lease and its push URL.
type Prepared struct {
	Dir     string
	Branch  string
	Lease   string
	PushURL string
}
