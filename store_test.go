package main

import (
	"context"
	"encoding/json"
	"gitlab.com/koushamad/tuikit/approve"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/auth"
	"gitlab.com/koushamad/tuikit/davtest"
)

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "contui-test-")
	os.Setenv("HOME", dir)
	os.Setenv("XDG_CONFIG_HOME", dir+"/config")
	os.Setenv("XDG_DATA_HOME", dir+"/data")
	os.Setenv("TUI_PASSWORD", "")
	// Claude Code runs the tests: as an agent the approvals would be read
	// from the real home; the tests keep them in their own folder
	approve.CallerIsAgent = func(int) bool { return false }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// world is an iCloud and a Google account, each a fake server, signed in.
type world struct {
	icloud, google *davtest.Server
}

func newWorld(t *testing.T) *world {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	keyring.MockInit()
	w := &world{icloud: davtest.New(t, "me@icloud.com", "abcd-efgh-ijkl-mnop"), google: davtest.New(t, "", "")}
	w.icloud.AddCollection("card", "Card", "", true)
	w.google.Token = "access-1"
	w.google.AddCollection("default", "Contacts", "", true)

	old := iCloudCardDAV
	iCloudCardDAV = w.icloud.URL + "/"
	oldBook := googleBook
	googleBook = func(string) string { return w.google.Href("default") }
	t.Cleanup(func() { iCloudCardDAV, googleBook = old, oldBook })

	// Google's token endpoint, and a sign-in that carries the contacts.
	tokens := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		json.NewEncoder(rw).Encode(map[string]any{"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(tokens.Close)
	oldTok := auth.GoogleTokenURL
	auth.GoogleTokenURL = tokens.URL
	t.Cleanup(func() { auth.GoogleTokenURL = oldTok })
	t.Setenv("TUI_GOOGLE_CLIENT_ID", "id")
	t.Setenv("TUI_GOOGLE_CLIENT_SECRET", "secret")

	keyring.Set(auth.Service, "me@icloud.com", "abcd-efgh-ijkl-mnop")
	account.Add(account.Account{Kind: account.ICloud, User: "me@icloud.com"})
	keyring.Set("old", "google:me@gmail.com", "refresh-1")
	auth.Adopt("old", account.Account{Kind: account.Google, User: "me@gmail.com"}, []string{auth.ScopeContacts})
	return w
}

func accounts(t *testing.T) []Account {
	l, _, err := account.Load()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestSyncTwoAccounts(t *testing.T) {
	w := newWorld(t)
	w.icloud.Put("card", "ali.vcf", icloudCard)
	w.icloud.Put("card", "family.vcf", groupCard)
	w.google.Put("default", "anna.vcf", googleCard)
	ctx := context.Background()
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rep, err := syncStore(ctx, s, accounts(t))
	if err != nil || rep.Fetched != 3 || len(rep.Failed) != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	people := contacts(s, true)
	if len(people) != 2 || people[0].Name != "Ali Ahmadi" || people[1].Name != "Anna de Vries" {
		t.Fatalf("people by last name: %+v", people)
	}
	if g := people[0].Groups; len(g) != 1 || g[0] != "Family" {
		t.Fatalf("Ali is in Family: %v", g)
	}
	if gs := groupsOf(s); len(gs) != 1 || gs[0].Name != "Family" {
		t.Fatalf("groups: %+v", gs)
	}

	// A new card goes to Google through the outbox.
	uid, data, _ := newCardData(Draft{First: ptr("Bas"), Last: ptr("Jansen")})
	book := s.Collections[1]
	s.Queue(Change{Op: "put", Collection: book.Href, Href: book.Href + uid + ".vcf", Data: data, Title: "Bas Jansen"})
	if rep, err := syncStore(ctx, s, accounts(t)); err != nil || rep.Sent != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	found := false
	for _, d := range w.google.Objects("default") {
		found = found || strings.Contains(d, "FN:Bas Jansen")
	}
	if !found {
		t.Fatal("Bas did not reach Google")
	}
	// Google without the contacts permission: iCloud still syncs, and it says what to do.
	keyring.Delete(auth.Service, "google:me@gmail.com")
	keyring.Set("old", "google:me@gmail.com", "refresh-1")
	auth.Adopt("old", account.Account{Kind: account.Google, User: "me@gmail.com"}, []string{auth.ScopeCalendar})
	rep, err = syncStore(ctx, s, accounts(t))
	if err != nil || len(rep.Failed) != 1 || !strings.Contains(rep.Failed["google:me@gmail.com"].Error(), "contui login google") {
		t.Fatalf("%+v %v", rep, err)
	}
}
