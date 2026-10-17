package main

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/tuikit/approve"
)

func init() { changeFromAgent = func() bool { return false } }

var askRe = regexp.MustCompile(`--yesno (".*")\)`)

// question is the question an agent is told to put to Kousha.
func question(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal")
	}
	m := askRe.FindStringSubmatch(err.Error())
	if m == nil {
		t.Fatalf("no question in the refusal: %v", err)
	}
	q, uerr := strconv.Unquote(m[1])
	if uerr != nil {
		t.Fatal(uerr)
	}
	return q
}

// A change to the contacts for an agent needs Kousha's yes to that exact
// change; his own shell is not held up.
func TestAgentContactChangesNeedKoushasYes(t *testing.T) {
	t.Setenv("SUSU_HOME", t.TempDir())
	ta, _ := newTestApp(t)
	ta.must("add", "Bas", "Jansen", "--account", "google") // Kousha's shell

	changeFromAgent = func() bool { return true }
	t.Cleanup(func() { changeFromAgent = func() bool { return false } })

	_, err := ta.cmd("add", "Cor", "Visser", "--phone", "+31 20 000 1111", "--account", "google")
	q := question(t, err)
	if !strings.HasPrefix(q, "Add contact 'Cor Visser' to Google") {
		t.Fatal(q)
	}
	approve.Add(q)
	if _, err := ta.cmd("add", "Cor", "Visser", "--phone", "+31 20 999 9999", "--account", "google"); err == nil {
		t.Fatal("another number went through on that yes")
	}
	if _, err := ta.cmd("add", "Cor", "Visser", "--phone", "+31 20 000 1111", "--account", "google"); err != nil {
		t.Fatalf("with his yes it goes: %v", err)
	}
	if _, err := ta.cmd("add", "Cor", "Visser", "--phone", "+31 20 000 1111", "--account", "google"); err == nil {
		t.Fatal("one yes, one contact")
	}

	_, err = ta.cmd("edit", "bas", "--title", "Designer")
	eq := question(t, err)
	if !strings.HasPrefix(eq, "Change contact 'Bas Jansen': title [") {
		t.Fatal(eq)
	}
	approve.Add(eq)
	if _, err := ta.cmd("edit", "bas", "--title", "Boss"); err == nil {
		t.Fatal("another change went through on that yes")
	}
	ta.must("edit", "bas", "--title", "Designer")

	_, err = ta.cmd("delete", "Bas", "--yes")
	dq := question(t, err)
	if !strings.HasPrefix(dq, "Delete contact 'Bas Jansen' [") {
		t.Fatal(dq)
	}
	if _, err := ta.cmd("show", "Bas"); err != nil {
		t.Fatalf("refused means kept: %v", err)
	}
	approve.Add(dq)
	ta.must("delete", "Bas", "--yes")
	if _, err := ta.cmd("show", "Bas"); err == nil {
		t.Fatal("Bas should be gone")
	}
}
