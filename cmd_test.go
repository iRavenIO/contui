package main

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type testApp struct {
	*app
	out, errb *strings.Builder
	t         *testing.T
}

func newTestApp(t *testing.T) (*testApp, *world) {
	w := newWorld(t)
	w.icloud.Put("card", "ali.vcf", icloudCard)
	w.icloud.Put("card", "family.vcf", groupCard)
	w.google.Put("default", "anna.vcf", googleCard)
	out, errb := &strings.Builder{}, &strings.Builder{}
	a := &app{out: out, err: errb, in: bufio.NewReader(strings.NewReader("")),
		now: func() time.Time { return time.Date(2026, 10, 10, 11, 20, 0, 0, time.UTC) }}
	return &testApp{app: a, out: out, errb: errb, t: t}, w
}

func (ta *testApp) cmd(line ...string) (string, error) {
	ta.out.Reset()
	ok, err := ta.run(line[0], line[1:])
	if !ok {
		ta.t.Fatalf("no command %q", line[0])
	}
	return ta.out.String(), err
}

func (ta *testApp) must(line ...string) string {
	ta.t.Helper()
	out, err := ta.cmd(line...)
	if err != nil {
		ta.t.Fatalf("%v: %v\n%s", line, err, out)
	}
	return out
}

func TestContactCommands(t *testing.T) {
	ta, w := newTestApp(t)
	out := ta.must("list")
	if !strings.Contains(out, "Ali Ahmadi  (iRaven)  +31 6 1234 5678  ali@iraven.io") || !strings.Contains(out, "Anna de Vries") {
		t.Fatalf("list:\n%s", out)
	}
	if out := ta.must("list", "--group", "family"); strings.Contains(out, "Anna") || !strings.Contains(out, "Ali") {
		t.Fatalf("group:\n%s", out)
	}
	if out := ta.must("search", "0612"); !strings.Contains(out, "Ali") {
		t.Fatalf("search by digits:\n%s", out)
	}
	card := ta.must("show", "ali")
	for _, want := range []string{"Ali Ahmadi", "iRaven · Engineer", "mobile       +31 6 1234 5678", "Tehran office", "birthday     12 March", "groups       Family", "account      iCloud"} {
		if !strings.Contains(card, want) {
			t.Errorf("card lacks %q:\n%s", want, card)
		}
	}
	var c jsonContact
	json.Unmarshal([]byte(ta.must("show", "Anna", "--json")), &c)
	if c.Account != "Google" || c.Emails[0].Value != "anna@gmail.com" {
		t.Fatalf("json: %+v", c)
	}
	if out := ta.must("birthdays", "--days", "365"); !strings.Contains(out, "Ali Ahmadi") || !strings.Contains(out, "Anna de Vries (37)") {
		t.Fatalf("birthdays:\n%s", out)
	}

	// Add to Google, edit, delete.
	ta.must("add", "Bas", "Jansen", "--phone", "+31 20 000 1111", "--email", "work=bas@studio.nl", "--account", "google")
	found := false
	for _, d := range w.google.Objects("default") {
		found = found || strings.Contains(d, "FN:Bas Jansen")
	}
	if !found {
		t.Fatal("Bas did not reach Google")
	}
	ta.must("edit", "bas", "--add-phone", "Studio=+31 20 222 3333", "--remove-phone", "+31200001111", "--title", "Designer")
	card = ta.must("show", "Bas")
	if !strings.Contains(card, "Studio       +31 20 222 3333") || strings.Contains(card, "000 1111") || !strings.Contains(card, "Designer") {
		t.Fatalf("after edit:\n%s", card)
	}
	if _, err := ta.cmd("delete", "Bas"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("delete must ask: %v", err)
	}
	ta.must("delete", "Bas", "--yes")
	if _, err := ta.cmd("show", "Bas"); err == nil {
		t.Fatal("Bas should be gone")
	}
	// Two that match are listed.
	ta.must("add", "Ali", "Rezaei", "--account", "icloud")
	if _, err := ta.cmd("show", "ali"); err == nil || !strings.Contains(err.Error(), "could be 2 contacts") {
		t.Fatalf("ambiguous: %v", err)
	}
	if out := ta.must("export", "Ali Ahmadi"); !strings.Contains(out, "BEGIN:VCARD") || !strings.Contains(out, "PHOTO") {
		t.Fatalf("export:\n%s", out)
	}
}
