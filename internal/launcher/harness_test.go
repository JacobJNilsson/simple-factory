package launcher

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// testBin is the sfy binary that the test sessions run. No test starts it.
const testBin = "/opt/sfy/sfy"

// testOptions returns the Options of a Launcher with a temporary factory folder, whose only adapter is p, under the name claude.
func testOptions(t *testing.T, p provider.Provider, log io.Writer) Options {
	t.Helper()
	return Options{
		Adapters: map[string]provider.Provider{"claude": p}, Fallback: "claude", LeadWait: config.DefaultLeadStartTimeout, Log: log,
		Home: t.TempDir(), Bin: testBin,
	}
}

// testLauncher returns a Launcher over m with the Options of testOptions.
func testLauncher(t *testing.T, m mux.Mux, p provider.Provider, log io.Writer) Launcher {
	t.Helper()
	return WithAdapters(m, testOptions(t, p, log))
}

func TestReadyAndDeliverReachTheFallbackAdapter(t *testing.T) {
	claude := &fakeProvider{deliverable: true}
	// The lead script of this adapter already ran its start hook, so only this adapter answers ready.
	other := &fakeProvider{deliverable: true, lead: &leadScript{runs: []leadRun{provedRun}, started: 1}}
	o := testOptions(t, claude, nil)
	o.Adapters["other"], o.Fallback = other, "other"
	l := WithAdapters(&fakeMux{}, o)

	ready := l.Ready("lead")
	delivered, err := l.Deliver("lead", "hello", "")
	if err != nil {
		t.Fatalf("Deliver: %s", err)
	}

	if !ready || !delivered {
		t.Errorf("ready %v, delivered %v, want both from the fallback", ready, delivered)
	}
	if want := []string{"lead:hello"}; !slices.Equal(other.delivered, want) {
		t.Errorf("fallback took %q, want %q", other.delivered, want)
	}
}

func TestStartPicksTheAdapterOfTheHarness(t *testing.T) {
	m, claude, other := &fakeMux{}, &fakeProvider{}, &fakeProvider{}
	o := testOptions(t, claude, nil)
	o.Adapters["other"] = other
	l := WithAdapters(m, o)

	if err := l.Start(session.Spec{Name: "worker-t1", Kind: "worker", Harness: "other"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Start(session.Spec{Name: "review-t1-1", Kind: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	if len(other.specs) != 1 || other.specs[0].Name != "worker-t1" || len(claude.specs) != 1 || claude.specs[0].Name != "review-t1-1" {
		t.Fatalf("other started %v and claude started %v", other.specs, claude.specs)
	}
}

func TestRefusedCommandAsksTheLeadAdapter(t *testing.T) {
	lead, other := &fakeProvider{refused: []string{"/clear"}}, &fakeProvider{refused: []string{"/stop"}}
	o := testOptions(t, lead, nil)
	o.Adapters["other"] = other
	l := WithAdapters(&fakeMux{}, o)

	if !l.RefusedCommand("/clear") || l.RefusedCommand("/stop") {
		t.Fatalf("/clear refused %v, /stop refused %v", l.RefusedCommand("/clear"), l.RefusedCommand("/stop"))
	}
}

func TestStartRefusesAHarnessWithNoAdapter(t *testing.T) {
	m := &fakeMux{}
	err := testLauncher(t, m, &fakeProvider{}, nil).Start(session.Spec{Name: "worker-t1", Kind: "worker", Harness: "other"})

	var unknown *UnknownHarnessError
	if !errors.As(err, &unknown) || unknown.Harness != "other" || len(m.starts) != 0 {
		t.Fatalf("err %v, starts %v", err, m.starts)
	}
}
