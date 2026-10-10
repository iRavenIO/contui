package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/auth"
	"gitlab.com/koushamad/tuikit/dav"
	"gitlab.com/koushamad/tuikit/davcache"
)

// The cache and the sync are tuikit's davcache (as caltui's): every
// address book with its cards as the server has them, an outbox, and a
// sync per account. What is here is contui's part: where the servers and
// the cache are, the address book lists, and the contacts in them.

type (
	Store      = davcache.Cache
	Book       = davcache.Collection
	Change     = davcache.Change
	SyncReport = davcache.Report
	Client     = dav.Client
	Account    = account.Account
)

var (
	iCloudCardDAV = "https://contacts.icloud.com/"
	googleCardDAV = "https://www.googleapis.com/carddav/v1/"
)

func dataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "contui")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "contui")
}

func openStore() (*Store, error)               { return davcache.Open(dataDir()) }
func loadSnapshot() (*Store, time.Time, error) { return davcache.Snapshot(dataDir()) }
func storePath() string                        { return davcache.Path(dataDir()) }

// accountClient is a CardDAV client signed in to one account.
func accountClient(a Account) (*Client, error) {
	var c *Client
	switch a.Kind {
	case account.ICloud:
		pw, _, err := auth.Password(a.User)
		if err != nil {
			return nil, fmt.Errorf("%v: contui login icloud", err)
		}
		c = dav.NewClient(iCloudCardDAV, a.User, pw)
	case account.Google:
		tok, err := auth.GoogleToken(a.User, auth.ScopeContacts)
		var need *auth.NeedScopeError
		if errors.As(err, &need) {
			return nil, fmt.Errorf("Google has not given contui the contacts of %s yet: run contui login google and tick %q",
				a.User, auth.ScopeName(auth.ScopeContacts))
		}
		if err != nil {
			return nil, fmt.Errorf("%v: contui login google", err)
		}
		c = dav.NewTokenClient(googleCardDAV, tok)
	default:
		return nil, errors.New("unknown kind of account " + a.Kind)
	}
	if os.Getenv("CONTUI_DEBUG") != "" {
		c.Debug = os.Stderr
	}
	return c, nil
}

// listBooks lists an account's address books: iCloud's from its home,
// Google's one ("default", Google's CardDAV has no other).
func listBooks(ctx context.Context, a Account, c *Client, s *Store) ([]Book, error) {
	if a.Kind == account.Google {
		href := googleBook(a.User)
		b := Book{Href: href, Name: "Contacts"}
		ms, err := c.Propfind(ctx, href, "0", "<cs:getctag/><d:sync-token/>")
		if err != nil {
			return nil, err
		}
		for _, r := range ms.Responses {
			if p, ok := r.OK(); ok {
				b.CTag = p.CTag
			}
		}
		return []Book{b}, nil
	}
	if s.Homes == nil {
		s.Homes = map[string]string{}
	}
	home := s.Homes[a.ID()]
	if home == "" {
		var err error
		if home, err = c.Discover(ctx, dav.Addressbooks); err != nil {
			return nil, err
		}
		s.Homes[a.ID()] = home
	}
	ms, err := c.Propfind(ctx, home, "1", "<d:displayname/><d:resourcetype/><cs:getctag/><d:sync-token/>")
	if err != nil {
		if errors.Is(err, dav.ErrAuth) || davcache.IsOffline(err) {
			return nil, err
		}
		delete(s.Homes, a.ID()) // it may have moved: found again next time
		return nil, err
	}
	var out []Book
	for _, r := range ms.Responses {
		p, ok := r.OK()
		if !ok || p.ResourceType.Addressbook == nil {
			continue
		}
		href, _ := dav.ResolveAgainst(home, r.Href)
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = "Contacts"
		}
		out = append(out, Book{Href: href, Name: name, CTag: p.CTag})
	}
	return out, nil
}

// googleBook is a Google account's address book (tests point it at a fake).
var googleBook = func(user string) string {
	return googleCardDAV + "principals/" + url.PathEscape(strings.ToLower(user)) + "/lists/default/"
}

// syncStore syncs every account's address books.
func syncStore(ctx context.Context, s *Store, accounts []Account) (SyncReport, error) {
	return s.Sync(ctx, dav.Addressbooks, accounts, accountClient, listBooks)
}

// --- the contacts ----------------------------------------------------------------

// contacts are the people (and companies) of every shown address book, in
// list order, with the names of the groups each is in.
func contacts(s *Store, byLast bool) []Contact {
	var people, groups []Contact
	for _, b := range s.Collections {
		if b.Hidden {
			continue
		}
		for _, o := range b.Objects {
			card, err := parseCard(o.Data)
			if err != nil {
				continue // one unreadable card must not hide the others
			}
			c := readContact(card, b.Href, o.Href, o.ETag)
			if c.group {
				groups = append(groups, c)
			} else {
				people = append(people, c)
			}
		}
	}
	member := map[string][]string{}
	for _, g := range groups {
		for _, uid := range g.members {
			member[g.Book+"#"+uid] = append(member[g.Book+"#"+uid], g.Name)
		}
	}
	for i := range people {
		people[i].Groups = member[people[i].Book+"#"+people[i].UID]
		sort.Strings(people[i].Groups)
	}
	sort.SliceStable(people, func(i, j int) bool {
		ki, kj := people[i].sortKey(byLast), people[j].sortKey(byLast)
		if bi, bj := bucket(ki), bucket(kj); bi != bj {
			return bi < bj
		}
		return ki < kj
	})
	return people
}

// Group is a group of contacts (iCloud's group cards).
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Book    string   `json:"book"`
	Members []string `json:"members"` // UIDs
	Href    string   `json:"-"`
	ETag    string   `json:"-"`
}

func groupsOf(s *Store) []Group {
	var out []Group
	for _, b := range s.Collections {
		for _, o := range b.Objects {
			card, err := parseCard(o.Data)
			if err != nil {
				continue
			}
			if c := readContact(card, b.Href, o.Href, o.ETag); c.group {
				out = append(out, Group{ID: c.ID, Name: c.Name, Book: b.Href, Members: c.members, Href: o.Href, ETag: o.ETag})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}
