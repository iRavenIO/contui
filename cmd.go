package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/cli"
)

// The commands, for people, scripts and assistants. Each reads the cache
// and syncs first when it is more than a minute old; add, edit and delete
// send their change at once (or leave it in the outbox when offline).
// --json prints what a program can read.

type app struct {
	out, err io.Writer
	in       *bufio.Reader
	now      func() time.Time
	cfg      Config
	isTTY    bool
}

func newApp() *app {
	fi, _ := os.Stdin.Stat()
	return &app{out: os.Stdout, err: os.Stderr, in: bufio.NewReader(os.Stdin), now: time.Now,
		isTTY: fi != nil && fi.Mode()&os.ModeCharDevice != 0}
}

func (a *app) run(name string, args []string) (bool, error) {
	cmds := map[string]func([]string) error{
		"list": a.cmdList, "search": a.cmdSearch, "show": a.cmdShow, "add": a.cmdAdd, "edit": a.cmdEdit,
		"delete": a.cmdDelete, "groups": a.cmdGroups, "birthdays": a.cmdBirthdays, "export": a.cmdExport,
		"sync": a.cmdSync,
	}
	f, ok := cmds[name]
	if !ok {
		return false, nil
	}
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true, printCommandHelp(a.out, name)
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		return true, err
	}
	a.cfg = cfg
	return true, f(args)
}

var errNotSignedIn = errors.New("not signed in: run contui login")

// store opens the cache and syncs it when older than maxAge (0: always,
// <0: never).
func (a *app) store(maxAge time.Duration) (*Store, error) {
	if len(a.cfg.Accounts) == 0 {
		return nil, errNotSignedIn
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	if maxAge >= 0 && (maxAge == 0 || a.now().Sub(s.Synced) > maxAge || len(s.Outbox) > 0) {
		if _, err := a.sync(s); err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

func (a *app) sync(s *Store) (SyncReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rep, err := syncStore(ctx, s, a.cfg.Accounts)
	if err != nil {
		return rep, err
	}
	if len(rep.Failed) == len(a.cfg.Accounts) {
		for _, err := range rep.Failed {
			return rep, err
		}
	}
	list := account.List(a.cfg.Accounts)
	for id, err := range rep.Failed {
		fmt.Fprintf(a.err, "contui: %s: %v\n", list.Label(id), err)
	}
	if rep.Offline {
		if s.Synced.IsZero() {
			return rep, errors.New("the contacts cannot be reached and nothing is cached yet")
		}
		fmt.Fprintf(a.err, "contui: offline; showing the contacts as of %s\n", s.Synced.In(a.now().Location()).Format("Mon 2 Jan 15:04"))
	}
	for _, t := range rep.Conflicts {
		fmt.Fprintf(a.err, "contui: %q was changed elsewhere, so your change to it was not saved\n", t)
	}
	return rep, s.Save()
}

// --- reading -------------------------------------------------------------------

func (a *app) cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	group := fs.String("group", "", "")
	asJSON := fs.Bool("json", false, "")
	if _, err := cli.ParseArgs(fs, args); err != nil {
		return err
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	people := contacts(s, a.cfg.SortByLast)
	if *group != "" {
		var in []Contact
		found := false
		for _, g := range groupsOf(s) {
			found = found || strings.EqualFold(g.Name, *group)
		}
		if !found {
			return fmt.Errorf("no group %q; contui groups lists them", *group)
		}
		for _, c := range people {
			for _, g := range c.Groups {
				if strings.EqualFold(g, *group) {
					in = append(in, c)
				}
			}
		}
		people = in
	}
	if *asJSON {
		return a.printJSON(s, people)
	}
	for _, c := range people {
		a.printLine(c)
	}
	if len(people) == 0 {
		fmt.Fprintln(a.out, "No contacts.")
	}
	return nil
}

func (a *app) cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	words, err := cli.ParseArgs(fs, args)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(strings.Join(words, " "))
	if q == "" {
		return errors.New("search for what?")
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	found := search(contacts(s, a.cfg.SortByLast), q)
	if *asJSON {
		return a.printJSON(s, found)
	}
	if len(found) == 0 {
		fmt.Fprintln(a.out, "Nothing found.")
	}
	for _, c := range found {
		a.printLine(c)
	}
	return nil
}

// search finds contacts whose name, company, nickname, notes, numbers or
// emails contain q (numbers compared by their digits).
func search(people []Contact, q string) []Contact {
	lq := strings.ToLower(q)
	dq := digits(q)
	var out []Contact
	for _, c := range people {
		text := strings.ToLower(strings.Join([]string{c.Name, c.Nickname, c.Company, c.Title, c.Notes}, "\n"))
		hit := strings.Contains(text, lq)
		for _, p := range c.Phones {
			if numberMatches(p.Value, dq) {
				hit = true
			}
		}
		for _, e := range c.Emails {
			if strings.Contains(strings.ToLower(e.Value), lq) {
				hit = true
			}
		}
		if hit {
			out = append(out, c)
		}
	}
	return out
}

// numberMatches is whether a number contains the digits q, however either
// is written: "0612..." (local, with the leading 0) or "0031 6 12..." finds
// "+31 6 12...".
func numberMatches(number, q string) bool {
	if len(q) < 3 {
		return false
	}
	n := digits(number)
	q = strings.TrimPrefix(q, "00")
	return strings.Contains(n, q) || strings.HasPrefix(q, "0") && len(q) >= 4 && strings.Contains(n, q[1:])
}

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (a *app) cmdShow(args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	words, err := cli.ParseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New("who? contui show Ali")
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := resolveContact(contacts(s, a.cfg.SortByLast), strings.Join(words, " "))
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(s, c)
	}
	a.printCard(s, c)
	return nil
}

// resolveContact finds the contact ref names: an ID, a whole name, or a
// part of one; two that match are listed.
func resolveContact(people []Contact, ref string) (Contact, error) {
	ref = strings.TrimSpace(ref)
	q := strings.ToLower(ref)
	var exact, part []Contact
	for _, c := range people {
		if c.ID == ref {
			return c, nil
		}
		n := strings.ToLower(c.Name)
		switch {
		case n == q || strings.ToLower(c.Nickname) == q:
			exact = append(exact, c)
		case strings.Contains(n, q) || strings.Contains(strings.ToLower(c.Nickname), q):
			part = append(part, c)
		}
	}
	hits := exact
	if len(hits) == 0 {
		hits = part
	}
	switch len(hits) {
	case 0:
		return Contact{}, fmt.Errorf("no contact %q", ref)
	case 1:
		return hits[0], nil
	}
	var names []string
	for i, c := range hits {
		if i == 6 {
			names = append(names, "…")
			break
		}
		names = append(names, fmt.Sprintf("%s [%s]", c.Name, c.ID))
	}
	return Contact{}, fmt.Errorf("%q could be %d contacts: %s", ref, len(hits), strings.Join(names, ", "))
}

func (a *app) cmdGroups(args []string) error {
	fs := flag.NewFlagSet("groups", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	if _, err := cli.ParseArgs(fs, args); err != nil {
		return err
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	gs := groupsOf(s)
	if *asJSON {
		return a.encode(gs)
	}
	if len(gs) == 0 {
		fmt.Fprintln(a.out, "No groups.")
	}
	for _, g := range gs {
		fmt.Fprintf(a.out, "%s  (%d)\n", g.Name, len(g.Members))
	}
	return nil
}

func (a *app) cmdBirthdays(args []string) error {
	fs := flag.NewFlagSet("birthdays", flag.ContinueOnError)
	days := fs.Int("days", 30, "")
	asJSON := fs.Bool("json", false, "")
	if _, err := cli.ParseArgs(fs, args); err != nil {
		return err
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	type bday struct {
		Contact
		On  string `json:"on"`
		Age int    `json:"age,omitempty"`
	}
	now := a.now()
	var out []bday
	for _, c := range contacts(s, a.cfg.SortByLast) {
		next, age, ok := c.NextBirthday(now)
		if ok && next.Before(startOfDay(now).AddDate(0, 0, *days)) {
			out = append(out, bday{c, next.Format("2006-01-02"), age})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].On < out[j].On })
	if *asJSON {
		if out == nil {
			out = []bday{}
		}
		return a.encode(out)
	}
	if len(out) == 0 {
		fmt.Fprintf(a.out, "No birthdays in the next %d days.\n", *days)
	}
	for _, b := range out {
		on, _ := time.ParseInLocation("2006-01-02", b.On, now.Location())
		when := on.Format("Mon 2 Jan")
		if on.Equal(startOfDay(now)) {
			when = "today"
		} else if on.Equal(startOfDay(now).AddDate(0, 0, 1)) {
			when = "tomorrow"
		}
		age := ""
		if b.Age > 0 {
			age = fmt.Sprintf(" (%d)", b.Age)
		}
		fmt.Fprintf(a.out, "%-12s %s%s\n", when, b.Name, age)
	}
	return nil
}

func (a *app) cmdExport(args []string) error {
	words, err := cli.ParseArgs(flag.NewFlagSet("export", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New("who? contui export Ali > ali.vcf")
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := resolveContact(contacts(s, a.cfg.SortByLast), strings.Join(words, " "))
	if err != nil {
		return err
	}
	fmt.Fprint(a.out, s.Collection(c.Book).Objects[c.Href].Data)
	return nil
}

func (a *app) cmdSync(args []string) error {
	if len(args) > 0 {
		return errors.New("sync takes no arguments")
	}
	s, err := a.store(-1)
	if err != nil {
		return err
	}
	defer s.Close()
	rep, err := a.sync(s)
	if err != nil {
		return err
	}
	if !rep.Offline {
		n := 0
		for _, b := range s.Collections {
			n += len(b.Objects)
		}
		fmt.Fprintf(a.out, "Synced: %d address books, %d cards, %d read, %d removed, %d changes sent.\n",
			len(s.Collections), n, rep.Fetched, rep.Removed, rep.Sent)
	}
	return nil
}

// --- writing -------------------------------------------------------------------

// labeled reads "LABEL=VALUE" (or just VALUE, with the default label).
func labeled(list []string, def string) []Labeled {
	var out []Labeled
	for _, v := range list {
		if l, val, ok := strings.Cut(v, "="); ok && !strings.ContainsAny(l, "@+0123456789") {
			out = append(out, Labeled{Label: strings.TrimSpace(l), Value: strings.TrimSpace(val)})
		} else {
			out = append(out, Labeled{Label: def, Value: strings.TrimSpace(v)})
		}
	}
	return out
}

// splitName takes "Ali Ahmadi" as first "Ali", last "Ahmadi".
func splitName(name string) (first, last string) {
	f := strings.Fields(name)
	switch len(f) {
	case 0:
		return "", ""
	case 1:
		return f[0], ""
	}
	return strings.Join(f[:len(f)-1], " "), f[len(f)-1]
}

func (a *app) cmdAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	var phones, emails cli.Strings
	fs.Var(&phones, "phone", "")
	fs.Var(&emails, "email", "")
	first := fs.String("first", "", "")
	last := fs.String("last", "", "")
	company := fs.String("company", "", "")
	title := fs.String("title", "", "")
	birthday := fs.String("birthday", "", "")
	note := fs.String("note", "", "")
	acct := fs.String("account", "", "")
	asJSON := fs.Bool("json", false, "")
	words, err := cli.ParseArgs(fs, args)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	d := Draft{Company: company, Title: title, Notes: note}
	fn, ln := splitName(strings.Join(words, " "))
	if set["first"] {
		fn = *first
	}
	if set["last"] {
		ln = *last
	}
	d.First, d.Last = &fn, &ln
	if set["birthday"] {
		d.Birthday = birthday
	}
	d.Phones, d.SetPhones = labeled(phones, "mobile"), len(phones) > 0
	d.Emails, d.SetEmails = labeled(emails, "home"), len(emails) > 0

	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	book, err := a.pickBook(s, *acct)
	if err != nil {
		return err
	}
	where := account.List(a.cfg.Accounts).Label(book.Account)
	if book.Name != "" {
		where += " (" + book.Name + ")"
	}
	if err := gate(addAction(d, strings.TrimSpace(fn+" "+ln), where, book.Href)); err != nil {
		return err
	}
	uid, data, err := newCardData(d)
	if err != nil {
		return err
	}
	href := strings.TrimSuffix(book.Href, "/") + "/" + uid + ".vcf"
	s.Queue(Change{Op: "put", Collection: book.Href, Href: href, Data: data, Title: strings.TrimSpace(fn + " " + ln)})
	if err := s.Save(); err != nil {
		return err
	}
	if _, err := a.sync(s); err != nil {
		return fmt.Errorf("saved here; it goes out with the next sync: %v", err)
	}
	c, err := resolveContact(contacts(s, a.cfg.SortByLast), shortID(book.Href+"#"+uid))
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(s, c)
	}
	fmt.Fprint(a.out, "Added: ")
	a.printLine(c)
	return nil
}

// pickBook is the address book new contacts go to: the account asked for,
// else default_account, else the first account's.
func (a *app) pickBook(s *Store, ref string) (*Book, error) {
	if ref == "" {
		ref = a.cfg.DefaultAccount
	}
	list := account.List(a.cfg.Accounts)
	want := ""
	if ref != "" {
		acc, err := list.Find(ref)
		if err != nil {
			return nil, err
		}
		want = acc.ID()
	} else if len(list) > 0 {
		want = list[0].ID()
	}
	for _, b := range s.Collections {
		if (want == "" || b.Account == want) && !b.ReadOnly {
			return b, nil
		}
	}
	return nil, errors.New("no address book to add to yet; run contui sync")
}

func (a *app) cmdEdit(args []string) error {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	var addPhone, rmPhone, addEmail, rmEmail cli.Strings
	fs.Var(&addPhone, "add-phone", "")
	fs.Var(&rmPhone, "remove-phone", "")
	fs.Var(&addEmail, "add-email", "")
	fs.Var(&rmEmail, "remove-email", "")
	name := fs.String("name", "", "")
	first := fs.String("first", "", "")
	last := fs.String("last", "", "")
	company := fs.String("company", "", "")
	title := fs.String("title", "", "")
	birthday := fs.String("birthday", "", "")
	note := fs.String("note", "", "")
	nickname := fs.String("nickname", "", "")
	asJSON := fs.Bool("json", false, "")
	words, err := cli.ParseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New("who? contui edit Ali --add-phone work=+31 20 ...")
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if len(set) == 0 || len(set) == 1 && set["json"] {
		return errors.New("nothing to change; see contui edit --help")
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := resolveContact(contacts(s, a.cfg.SortByLast), strings.Join(words, " "))
	if err != nil {
		return err
	}
	d := Draft{}
	if set["name"] {
		f, l := splitName(*name)
		d.First, d.Last = &f, &l
	}
	for k, p := range map[string]**string{"first": &d.First, "last": &d.Last} {
		if set[k] {
			v := map[string]string{"first": *first, "last": *last}[k]
			*p = &v
		}
	}
	if set["company"] {
		d.Company = company
	}
	if set["title"] {
		d.Title = title
	}
	if set["birthday"] {
		d.Birthday = birthday
	}
	if set["note"] {
		d.Notes = note
	}
	if set["nickname"] {
		d.Nickname = nickname
	}
	if len(addPhone) > 0 || len(rmPhone) > 0 {
		d.Phones, d.SetPhones = editList(c.Phones, labeled(addPhone, "mobile"), rmPhone, digits), true
	}
	if len(addEmail) > 0 || len(rmEmail) > 0 {
		d.Emails, d.SetEmails = editList(c.Emails, labeled(addEmail, "home"), rmEmail, strings.ToLower), true
	}
	if err := gate(editAction(c, d)); err != nil {
		return err
	}
	if err := a.queueEdit(s, c, d); err != nil {
		return err
	}
	if _, err := a.sync(s); err != nil {
		return fmt.Errorf("saved here; it goes out with the next sync: %v", err)
	}
	c, err = resolveContact(contacts(s, a.cfg.SortByLast), c.ID)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(s, c)
	}
	fmt.Fprint(a.out, "Saved: ")
	a.printLine(c)
	return nil
}

// editList is list without the values in remove (compared by norm), and
// with add.
func editList(list, add []Labeled, remove []string, norm func(string) string) []Labeled {
	var out []Labeled
	for _, l := range list {
		gone := false
		for _, r := range remove {
			gone = gone || norm(r) == norm(l.Value)
		}
		if !gone {
			out = append(out, l)
		}
	}
	if out == nil {
		out = []Labeled{}
	}
	return append(out, add...)
}

func (a *app) queueEdit(s *Store, c Contact, d Draft) error {
	b := s.Collection(c.Book)
	if b == nil {
		return errors.New("its address book is gone")
	}
	obj, ok := b.Objects[c.Href]
	if !ok {
		return errors.New("the contact is gone")
	}
	data, err := editCardData(obj.Data, d)
	if err != nil {
		return err
	}
	s.Queue(Change{Op: "put", Collection: b.Href, Href: c.Href, ETag: obj.ETag, Data: data, Title: c.Name})
	return s.Save()
}

func (a *app) cmdDelete(args []string) error {
	fs := flag.NewFlagSet("delete", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "")
	words, err := cli.ParseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New("who? contui delete Ali")
	}
	s, err := a.store(time.Minute)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := resolveContact(contacts(s, a.cfg.SortByLast), strings.Join(words, " "))
	if err != nil {
		return err
	}
	if !*yes {
		if !a.isTTY {
			return errors.New("add --yes to delete without asking")
		}
		fmt.Fprintf(a.out, "Delete %s? [y/N] ", c.Name)
		ans, _ := a.in.ReadString('\n')
		if v := strings.ToLower(strings.TrimSpace(ans)); v != "y" && v != "yes" {
			return errors.New("not deleted")
		}
	}
	if err := gate(deleteAction(c)); err != nil {
		return err
	}
	b := s.Collection(c.Book)
	s.Queue(Change{Op: "delete", Collection: b.Href, Href: c.Href, ETag: b.Objects[c.Href].ETag, Title: c.Name})
	if err := s.Save(); err != nil {
		return err
	}
	if _, err := a.sync(s); err != nil {
		return fmt.Errorf("deleted here; it goes out with the next sync: %v", err)
	}
	fmt.Fprintf(a.out, "Deleted %s.\n", c.Name)
	return nil
}

// --- printing ------------------------------------------------------------------

type jsonContact struct {
	Contact
	Account string `json:"account"`
}

func (a *app) printJSON(s *Store, v any) error {
	list := account.List(a.cfg.Accounts)
	conv := func(c Contact) jsonContact {
		jc := jsonContact{Contact: c}
		if b := s.Collection(c.Book); b != nil {
			jc.Account = list.Label(b.Account)
		}
		return jc
	}
	switch v := v.(type) {
	case Contact:
		return a.encode(conv(v))
	case []Contact:
		out := make([]jsonContact, 0, len(v))
		for _, c := range v {
			out = append(out, conv(c))
		}
		return a.encode(out)
	}
	return a.encode(v)
}

func (a *app) encode(v any) error {
	enc := json.NewEncoder(a.out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// printLine is one contact on one line: name, the first number and email.
func (a *app) printLine(c Contact) {
	line := c.Name
	if c.Company != "" && c.Company != c.Name {
		line += "  (" + c.Company + ")"
	}
	if len(c.Phones) > 0 {
		line += "  " + c.Phones[0].Value
	}
	if len(c.Emails) > 0 {
		line += "  " + c.Emails[0].Value
	}
	fmt.Fprintf(a.out, "%s  [%s]\n", line, c.ID)
}

// printCard prints a contact as the card shows it.
func (a *app) printCard(s *Store, c Contact) {
	fmt.Fprintln(a.out, c.Name)
	sub := strings.Join(nonEmpty(c.Company, c.Title), " · ")
	if c.Company == c.Name {
		sub = c.Title
	}
	if sub != "" {
		fmt.Fprintln(a.out, sub)
	}
	fmt.Fprintln(a.out)
	row := func(label, value string) { fmt.Fprintf(a.out, "  %-12s %s\n", label, value) }
	for _, p := range c.Phones {
		row(orDefault(p.Label, "phone"), p.Value)
	}
	for _, e := range c.Emails {
		row(orDefault(e.Label, "email"), e.Value)
	}
	for _, ad := range c.Addresses {
		row(orDefault(ad.Label, "address"), strings.Join(nonEmpty(ad.Street, strings.TrimSpace(ad.Postcode+" "+ad.City), ad.Region, ad.Country), ", "))
	}
	for _, u := range c.URLs {
		row(orDefault(u.Label, "url"), u.Value)
	}
	if c.Birthday != "" {
		row("birthday", birthdayText(c.Birthday))
	}
	for _, r := range c.Related {
		row(orDefault(r.Label, "related"), r.Value)
	}
	if c.Nickname != "" {
		row("nickname", c.Nickname)
	}
	if len(c.Groups) > 0 {
		row("groups", strings.Join(c.Groups, ", "))
	}
	if c.Notes != "" {
		row("notes", strings.ReplaceAll(c.Notes, "\n", "\n               "))
	}
	if b := s.Collection(c.Book); b != nil {
		row("account", account.List(a.cfg.Accounts).Label(b.Account))
	}
}

func birthdayText(b string) string {
	if strings.HasPrefix(b, "--") {
		t, err := time.Parse("01-02", b[2:])
		if err != nil {
			return b
		}
		return t.Format("2 January")
	}
	t, err := time.Parse("2006-01-02", b)
	if err != nil {
		return b
	}
	return t.Format("2 January 2006")
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
