package protocol

// Kind is the sort of caller that runs a command.
type Kind string

// The kinds of caller.
const (
	KindOperator Kind = ""
	KindLead     Kind = Lead
	KindWorker   Kind = "worker"
	KindReviewer Kind = "reviewer"
)

// Form describes the command line of a command.
type Form struct {
	// Words is the number of words in the command name.
	Words int
	// IDs is the number of fixed arguments after the command name.
	IDs int
	// File is true when the last fixed argument is a file that becomes the Body.
	File bool
	// Flags lists the flags that may follow the fixed arguments.
	Flags []string
	// JSON is true when the command takes --json among its flags. The flag becomes Request.JSON and stays out of Args.
	JSON bool
	// Option is a flag that takes one value and may come before the fixed arguments. It is empty for a command with no such flag.
	Option string
	// Text is true when the rest of the line is free text.
	Text bool
	// Verdict is true when the rest of the line is the Body text and "-" reads it from standard input.
	Verdict bool
	// Paths is true when the words after the fixed arguments are file paths, at least one.
	Paths bool
	// Stdin is true when a last word "-" reads the Body from standard input.
	Stdin bool
}

// Command is one command that the sfy process takes on its socket.
type Command struct {
	// Name is the Command of a Request, such as "task new".
	Name string
	// Form is nil for a command that only sfy itself sends.
	Form *Form
	// Kinds lists who may run the command. It is nil for a relay, because the sfy process checks a relay's token against the factory that sent it.
	Kinds []Kind
}

var anyone = []Kind{KindOperator, KindLead, KindWorker, KindReviewer}
var agents = []Kind{KindLead, KindWorker, KindReviewer}

// Commands lists every socket command.
var Commands = []Command{
	{"task new", &Form{Words: 2, IDs: 1, File: true, Option: "--factory"}, []Kind{KindOperator, KindLead}},
	{"task list", &Form{Words: 2, Flags: []string{"--archived"}, JSON: true}, anyone},
	{"task show", &Form{Words: 2, IDs: 1, JSON: true}, anyone},
	{"task edit", &Form{Words: 2, IDs: 2, File: true}, []Kind{KindLead}},
	{"task share", &Form{Words: 2, IDs: 1, Paths: true}, []Kind{KindLead}},
	{"task queue", &Form{Words: 2, IDs: 1}, []Kind{KindLead}},
	{"task cancel", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task resume", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task feedback", &Form{Words: 2, IDs: 1, Text: true}, []Kind{KindOperator, KindLead}},
	{"task complete", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task integrate", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task release", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task push", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task archive", &Form{Words: 2, IDs: 1}, []Kind{KindOperator, KindLead}},
	{"task remote", &Form{Words: 2, IDs: 2}, []Kind{KindOperator, KindLead}},
	{"claim take", &Form{Words: 2, IDs: 2}, []Kind{KindOperator}},
	{"claim report", &Form{Words: 2, IDs: 4, Text: true, Stdin: true}, []Kind{KindOperator}},
	{"claim return", &Form{Words: 2, IDs: 2}, []Kind{KindOperator, KindLead}},
	{"down", &Form{Words: 1}, []Kind{KindOperator}},
	{"send", &Form{Words: 1, IDs: 1, Text: true}, []Kind{KindOperator, KindLead}},
	{"lead command", &Form{Words: 2, Text: true, Flags: []string{"--cancel"}}, []Kind{KindOperator}},
	{"lead type", &Form{Words: 2, Text: true}, []Kind{KindOperator}},
	{"lead interrupt", &Form{Words: 2}, []Kind{KindOperator}},
	{"unstick", &Form{Words: 1, IDs: 1}, []Kind{KindLead}},
	{"report done", &Form{Words: 2, Text: true}, []Kind{KindWorker}},
	{"report blocked", &Form{Words: 2, Text: true}, []Kind{KindWorker, KindReviewer}},
	{"report progress", &Form{Words: 2, Text: true}, []Kind{KindWorker}},
	{"report pushed", &Form{Words: 2, Text: true}, []Kind{KindWorker}},
	{"verdict pass", &Form{Words: 2, Verdict: true}, []Kind{KindReviewer}},
	{"verdict fail", &Form{Words: 2, Verdict: true}, []Kind{KindReviewer}},
	{"inbox", &Form{Words: 1}, agents},
	{"escalate", &Form{Words: 1, IDs: 1, Text: true}, []Kind{KindLead}},
	{"status", &Form{Words: 1}, anyone},
	{"hook turn-ended", nil, agents},
	{"hook permission", nil, agents},
	{"hook idle", nil, agents},
	{"hook busy", nil, agents},
	{"hook took", nil, agents},
	{"hook tool-done", nil, agents},
	{"hook working", nil, agents},
	{"restarted", nil, []Kind{KindOperator, KindLead}},
	{"starting", nil, []Kind{KindOperator, KindLead}},
	{RelayCommand, nil, nil},
	{RelayTaskCommand, nil, nil},
}

// Lookup returns the command of the name, and false when no command has it.
func Lookup(name string) (Command, bool) {
	for _, c := range Commands {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}
