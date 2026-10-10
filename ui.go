package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/clip"
	"gitlab.com/koushamad/tuikit/cmdline"
	"gitlab.com/koushamad/tuikit/ui"
)

// The window: Contacts' three columns (groups, names, the card) over the
// local cache, kept by the keyboard as well as the mouse: vim's keys, a
// filter as you type, and the command line. It reads the cache without its
// lock, redraws when it changes, and syncs every minute.

type pane int

const (
	paneGroups pane = iota
	paneList
	paneCard
)

type popupKind int

const (
	popNone popupKind = iota
	popForm
	popConfirm
	popHelp
	popCmdline
	popOutput
)

// sideItem is a line of the left column: a heading (an account's name),
// all contacts (of every account, or of one), or a group.
type sideItem struct {
	label   string
	heading bool
	account string // "" for every account
	group   string // a group's name
}

type model struct {
	cfg   Config
	now   func() time.Time
	mode  ui.ColorMode
	theme ui.Theme
	w, h  int

	store    *Store
	loadedAt time.Time
	people   []Contact
	groups   []Group

	side    []sideItem
	sideSel int
	list    []Contact // what the middle column shows
	sel     int
	top     int // the first row of the list shown
	field   int // the selected line of the card
	focus   pane
	filter  string
	editing bool // typing the filter

	popup   popupKind
	cmd     *cmdline.Line
	form    *contactForm
	confirm *confirmState
	output  *outputState
	helpTop int

	loggedIn bool
	syncing  bool
	offline  bool
	status   string
	bad      bool

	pendingG    bool // g was pressed: g again is the top
	pendingMark bool // ' was pressed: a letter jumps to it
	loginKind   string
	hits        *[]hit
	lastClick   click
}

type click struct {
	at  time.Time
	key string
}

type tickMsg time.Time
type syncDoneMsg struct {
	rep  SyncReport
	err  error
	note string
}
type loginDoneMsg struct{}
type cmdDoneMsg struct {
	line, out string
	err       error
}

func newModel(cfg Config, now func() time.Time, mode ui.ColorMode, dark bool) *model {
	m := &model{cfg: cfg, now: now, mode: mode, theme: ui.Theme{Dark: dark}, focus: paneList,
		hits: &[]hit{}, loggedIn: len(cfg.Accounts) > 0}
	m.reload()
	return m
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	if m.loggedIn {
		cmds = append(cmds, m.startSync(""))
	}
	return tea.Batch(cmds...)
}

func tick() tea.Cmd { return tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

// reload reads the cache again when it changed, keeping the selection.
func (m *model) reload() {
	s, mod, err := loadSnapshot()
	if err != nil {
		m.setStatus("The cache cannot be read: "+err.Error(), true)
		return
	}
	if m.store != nil && mod.Equal(m.loadedAt) {
		return
	}
	keep := m.selectedID()
	m.store, m.loadedAt = s, mod
	m.people = contacts(s, m.cfg.SortByLast)
	m.groups = groupsOf(s)
	m.buildSide()
	m.applyFilter(keep)
}

func (m *model) selectedID() string {
	if m.sel >= 0 && m.sel < len(m.list) {
		return m.list[m.sel].ID
	}
	return ""
}

// buildSide is the left column: All Contacts, then each account with its
// own and its groups, as Contacts lists them.
func (m *model) buildSide() {
	list := account.List(m.cfg.Accounts)
	side := []sideItem{{label: "All Contacts"}}
	for _, a := range list {
		side = append(side, sideItem{label: list.Label(a.ID()), heading: true, account: a.ID()},
			sideItem{label: "All " + list.Label(a.ID()), account: a.ID()})
		for _, g := range m.groups {
			if b := m.store.Collection(g.Book); b != nil && b.Account == a.ID() {
				side = append(side, sideItem{label: g.Name, account: a.ID(), group: g.Name})
			}
		}
	}
	m.side = side
	if m.sideSel >= len(side) || side[m.sideSel].heading {
		m.sideSel = 0
	}
}

// applyFilter is the middle column: the chosen group's contacts, narrowed
// by the filter; the selection stays on keep when it is still there.
func (m *model) applyFilter(keep string) {
	it := m.side[m.sideSel]
	var in []Contact
	for _, c := range m.people {
		if it.account != "" {
			if b := m.store.Collection(c.Book); b == nil || b.Account != it.account {
				continue
			}
		}
		if it.group != "" && !hasString(c.Groups, it.group) {
			continue
		}
		in = append(in, c)
	}
	if strings.TrimSpace(m.filter) != "" {
		in = search(in, m.filter)
	}
	m.list = in
	m.sel = min(m.sel, max(0, len(in)-1))
	for i, c := range in {
		if c.ID == keep {
			m.sel = i
		}
	}
	m.field = 0
}

func hasString(ss []string, s string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func (m *model) selected() (Contact, bool) {
	if m.sel >= 0 && m.sel < len(m.list) {
		return m.list[m.sel], true
	}
	return Contact{}, false
}

func (m *model) setStatus(s string, bad bool) { m.status, m.bad = s, bad }

// --- syncing and writing ---------------------------------------------------------

func (m *model) startSync(note string) tea.Cmd {
	if m.syncing && note == "" {
		return nil
	}
	m.syncing = true
	cfg := m.cfg
	return func() tea.Msg {
		rep, err := syncOnce(cfg, nil)
		return syncDoneMsg{rep: rep, err: err, note: note}
	}
}

// syncOnce opens the cache, applies change (if any), syncs and saves.
func syncOnce(cfg Config, change func(*Store) error) (SyncReport, error) {
	s, err := openStore()
	if err != nil {
		return SyncReport{}, err
	}
	defer s.Close()
	if change != nil {
		if err := change(s); err != nil {
			return SyncReport{}, err
		}
		if err := s.Save(); err != nil {
			return SyncReport{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rep, err := syncStore(ctx, s, cfg.Accounts)
	if err != nil {
		return rep, err
	}
	return rep, s.Save()
}

func (m *model) write(note string, change func(*Store) error) tea.Cmd {
	m.syncing = true
	m.setStatus("Saving…", false)
	cfg := m.cfg
	return func() tea.Msg {
		rep, err := syncOnce(cfg, change)
		return syncDoneMsg{rep: rep, err: err, note: note}
	}
}

func (m *model) afterSync(msg syncDoneMsg) {
	list := account.List(m.cfg.Accounts)
	switch {
	case msg.err != nil:
		m.setStatus(msg.err.Error(), true)
	case len(msg.rep.Failed) > 0:
		for id, err := range msg.rep.Failed {
			m.setStatus(list.Label(id)+": "+err.Error(), true)
			break
		}
	case len(msg.rep.Conflicts) > 0:
		m.setStatus(fmt.Sprintf("%q was changed elsewhere, so your change was not saved", msg.rep.Conflicts[0]), true)
	case msg.rep.Offline:
		m.offline = true
		m.setStatus(msg.note, false)
	default:
		m.offline = false
		m.setStatus(msg.note, false)
	}
}

// --- update ------------------------------------------------------------------------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		m.reload()
		var cmd tea.Cmd
		if m.loggedIn && !m.syncing && m.store != nil && m.now().Sub(m.store.Synced) > time.Minute {
			cmd = m.startSync("")
		}
		return m, tea.Batch(tick(), cmd)
	case syncDoneMsg:
		m.syncing = false
		m.reload()
		m.afterSync(msg)
	case cmdDoneMsg:
		m.syncing = false
		m.reload()
		switch {
		case msg.err != nil:
			m.setStatus(msg.err.Error(), true)
		case !strings.Contains(msg.out, "\n"):
			m.setStatus(msg.out, false)
		default:
			m.showOutput(":"+msg.line, msg.out)
		}
	case loginDoneMsg:
		if cfg, err := loadConfig(); err == nil {
			m.cfg = cfg
		}
		m.loggedIn = len(m.cfg.Accounts) > 0
		m.store, m.loadedAt = nil, time.Time{}
		m.reload()
		if m.loggedIn {
			return m, m.startSync("")
		}
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return tea.Quit
	}
	if !m.loggedIn {
		switch s {
		case "i":
			m.loginKind = account.ICloud
			return m.runLogin()
		case "g":
			m.loginKind = account.Google
			return m.runLogin()
		case "q", "esc":
			return tea.Quit
		}
		return nil
	}
	switch m.popup {
	case popCmdline:
		switch res, line := m.cmd.Key(k, m); res {
		case cmdline.Run:
			m.popup = popNone
			return m.execute(line)
		case cmdline.Closed:
			m.popup = popNone
		}
		return nil
	case popForm:
		return m.formKey(k)
	case popConfirm:
		return m.confirmKey(s)
	case popHelp:
		return m.scrollKey(s, &m.helpTop, len(helpLines()))
	case popOutput:
		return m.scrollKey(s, &m.output.top, len(m.output.lines))
	}
	if m.editing {
		return m.filterKey(k)
	}

	// Two-key motions, as in vim: gg, and ' with a letter.
	if m.pendingG {
		m.pendingG = false
		if s == "g" {
			m.moveTo(0)
			return nil
		}
	}
	if m.pendingMark {
		m.pendingMark = false
		if len(k.Runes) == 1 {
			m.jumpToLetter(k.Runes[0])
		}
		return nil
	}

	switch s {
	case "q":
		return tea.Quit
	case "?":
		m.popup, m.helpTop = popHelp, 0
	case ":":
		m.openCmdline("")
	case "/":
		m.editing, m.focus = true, paneList
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.applyFilter(m.selectedID())
		}
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "ctrl+d", "pgdown":
		m.move(max(1, m.listRows()/2))
	case "ctrl+u", "pgup":
		m.move(-max(1, m.listRows()/2))
	case "g":
		m.pendingG = true
	case "G":
		m.moveTo(len(m.list) - 1)
	case "'":
		m.pendingMark = true
	case "h", "left", "shift+tab":
		m.focus = max(paneGroups, m.focus-1)
		if m.focus == paneGroups && !m.sidebarShown() {
			m.focus = paneList
		}
	case "l", "right", "tab":
		m.focus = min(paneCard, m.focus+1)
	case "enter":
		switch m.focus {
		case paneGroups:
			m.focus = paneList
		case paneList:
			m.focus = paneCard
		case paneCard:
			return m.copyField()
		}
	case "c", "y":
		return m.copyField()
	case "n":
		m.form = newContactForm(m, nil)
		m.popup = popForm
	case "e":
		if c, ok := m.selected(); ok {
			m.form = newContactForm(m, &c)
			m.popup = popForm
		}
	case "x", "delete":
		if c, ok := m.selected(); ok {
			m.askDelete(c)
		}
	case "r":
		m.setStatus("", false)
		return m.startSync("Synced")
	}
	return nil
}

// move is j and k in the focused column.
func (m *model) move(n int) {
	switch m.focus {
	case paneGroups:
		i := m.sideSel
		for {
			i += sign(n)
			if i < 0 || i >= len(m.side) {
				return
			}
			if !m.side[i].heading {
				break
			}
		}
		m.sideSel = i
		m.applyFilter("")
		m.sel, m.top = 0, 0
	case paneCard:
		m.field = min(max(0, m.field+n), max(0, len(m.cardRows())-1))
	default:
		m.moveTo(m.sel + n)
	}
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

func (m *model) moveTo(i int) {
	if len(m.list) == 0 {
		return
	}
	m.sel = min(max(0, i), len(m.list)-1)
	m.field = 0
}

// jumpToLetter selects the first contact under a letter ('a, 'm ...).
func (m *model) jumpToLetter(r rune) {
	want := strings.ToUpper(string(r))
	for i, c := range m.list {
		if letterOf(c, m.cfg.SortByLast) == want {
			m.moveTo(i)
			m.focus = paneList
			return
		}
	}
	m.setStatus("No contacts under "+want, false)
}

// letterOf is the heading a contact is listed under: its first letter
// (in any script), or "#".
func letterOf(c Contact, byLast bool) string {
	for _, r := range c.sortKey(byLast) {
		if unicode.IsLetter(r) {
			return strings.ToUpper(string(r))
		}
		return "#"
	}
	return "#"
}

func (m *model) filterKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.editing, m.filter = false, ""
	case "enter":
		m.editing = false
		return nil
	case "backspace":
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		} else {
			m.editing = false
		}
	case "ctrl+u":
		m.filter = ""
	case "down", "ctrl+n":
		m.move(1)
		return nil
	case "up", "ctrl+p":
		m.move(-1)
		return nil
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			if k.Type == tea.KeySpace {
				m.filter += " "
			} else {
				m.filter += string(k.Runes)
			}
		}
	}
	m.applyFilter(m.selectedID())
	return nil
}

func (m *model) scrollKey(s string, top *int, n int) tea.Cmd {
	switch s {
	case "j", "down":
		*top = min(*top+1, max(0, n-1))
	case "k", "up":
		*top = max(0, *top-1)
	case "ctrl+d", "pgdown", " ":
		*top = min(*top+10, max(0, n-1))
	case "ctrl+u", "pgup":
		*top = max(0, *top-10)
	case ":":
		m.openCmdline("")
	default:
		m.popup = popNone
	}
	return nil
}

// --- the card's lines ----------------------------------------------------------------

type cardRow struct {
	label, value string
	copyable     bool
}

func (m *model) cardRows() []cardRow {
	c, ok := m.selected()
	if !ok {
		return nil
	}
	var rows []cardRow
	for _, p := range c.Phones {
		rows = append(rows, cardRow{orDefault(p.Label, "phone"), p.Value, true})
	}
	for _, e := range c.Emails {
		rows = append(rows, cardRow{orDefault(e.Label, "email"), e.Value, true})
	}
	for _, a := range c.Addresses {
		rows = append(rows, cardRow{orDefault(a.Label, "address"),
			strings.Join(nonEmpty(a.Street, strings.TrimSpace(a.Postcode+" "+a.City), a.Region, a.Country), ", "), true})
	}
	for _, u := range c.URLs {
		rows = append(rows, cardRow{orDefault(u.Label, "url"), u.Value, true})
	}
	if c.Birthday != "" {
		rows = append(rows, cardRow{"birthday", birthdayText(c.Birthday), false})
	}
	for _, r := range c.Related {
		rows = append(rows, cardRow{orDefault(r.Label, "related"), r.Value, true})
	}
	if c.Nickname != "" {
		rows = append(rows, cardRow{"nickname", c.Nickname, true})
	}
	if len(c.Groups) > 0 {
		rows = append(rows, cardRow{"groups", strings.Join(c.Groups, ", "), false})
	}
	if c.Notes != "" {
		rows = append(rows, cardRow{"notes", c.Notes, true})
	}
	return rows
}

// copyField puts the selected line of the card (in the list: the first
// number, else the first email) on the clipboard.
func (m *model) copyField() tea.Cmd {
	c, ok := m.selected()
	if !ok {
		return nil
	}
	value := ""
	if m.focus == paneCard {
		if rows := m.cardRows(); m.field < len(rows) && rows[m.field].copyable {
			value = rows[m.field].value
		}
	} else if len(c.Phones) > 0 {
		value = c.Phones[0].Value
	} else if len(c.Emails) > 0 {
		value = c.Emails[0].Value
	}
	if value == "" {
		m.setStatus("Nothing to copy here", false)
		return nil
	}
	if err := clip.Copy(value); err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	m.setStatus("Copied "+value, false)
	return nil
}

// --- delete ----------------------------------------------------------------------

type confirmState struct {
	text string
	yes  func() tea.Cmd
}

func (m *model) askDelete(c Contact) {
	m.confirm = &confirmState{text: fmt.Sprintf("Delete %s?", c.Name), yes: func() tea.Cmd {
		return m.write("Deleted "+c.Name, func(s *Store) error {
			b := s.Collection(c.Book)
			if b == nil {
				return errors.New("its address book is gone")
			}
			obj, ok := b.Objects[c.Href]
			if !ok {
				return errors.New("the contact is gone")
			}
			s.Queue(Change{Op: "delete", Collection: b.Href, Href: c.Href, ETag: obj.ETag, Title: c.Name})
			return nil
		})
	}}
	m.popup = popConfirm
}

func (m *model) confirmKey(s string) tea.Cmd {
	c := m.confirm
	m.popup, m.confirm = popNone, nil
	if s == "y" || s == "enter" {
		return c.yes()
	}
	return nil
}

// --- the command line ------------------------------------------------------------

type outputState struct {
	title string
	lines []string
	top   int
}

func (m *model) showOutput(title, text string) {
	m.output = &outputState{title: title, lines: strings.Split(text, "\n")}
	m.popup = popOutput
}

func (m *model) openCmdline(text string) {
	if m.cmd == nil {
		m.cmd = cmdline.New(historyPath())
	}
	m.popup = popCmdline
	m.cmd.Open(text, m)
}

func historyPath() string { return dataDir() + "/history" }

// windowCommands are the window's own commands, with what they do.
var windowCommands = [][2]string{
	{"show NAME", "go to a contact (its card)"},
	{"group NAME", "show one group (or an account); :all for every contact"},
	{"new [NAME]", "a new contact, in the form (also n)"},
	{"copy", "the selected number or address to the clipboard (also c)"},
	{"login [icloud|google]", "add an account (shared with caltui and mailtui)"},
	{"accounts", "the accounts"},
	{"set KEY VALUE", "a setting: sort last|first, default_account"},
	{"help [COMMAND]", "every key and command, or one command's options (also ?)"},
	{"q", "quit"},
}

var cliCommands = []string{"list", "search", "add", "edit", "delete", "groups", "birthdays", "export", "sync"}

var contactCommands = map[string]bool{"show": true, "edit": true, "delete": true, "export": true, "goto": true}

var commandFlags = map[string][][2]string{
	"add": {{"--phone", "[LABEL=]NUMBER (again for more)"}, {"--email", "[LABEL=]ADDRESS"}, {"--company", "the company"},
		{"--title", "the job title"}, {"--birthday", "1990-03-12, or --03-12"}, {"--note", "notes"}, {"--account", "icloud, google ..."}},
	"edit": {{"--name", "a new name"}, {"--add-phone", "[LABEL=]NUMBER"}, {"--remove-phone", "a number"}, {"--add-email", "[LABEL=]ADDRESS"},
		{"--remove-email", "an address"}, {"--company", "the company"}, {"--title", "the job title"}, {"--birthday", "a date"},
		{"--note", "notes"}, {"--nickname", "a nickname"}},
	"delete":    {{"--yes", "without asking"}},
	"list":      {{"--group", "one group"}},
	"birthdays": {{"--days", "how many days ahead"}},
}

func allCommandNames() []string {
	names := append([]string{}, cliCommands...)
	names = append(names, "show", "group", "all", "new", "copy", "login", "accounts", "set", "help", "q")
	sort.Strings(names)
	return names
}

// Suggest is contui's side of the command line: commands, options,
// contacts and groups by name, accounts.
func (m *model) Suggest(l *cmdline.Line) ([]cmdline.Suggestion, int) {
	word, from, prev, fields := l.Word()
	if len(fields) == 0 || len(fields) == 1 && word != "" {
		var opts []cmdline.Suggestion
		for _, n := range allCommandNames() {
			opts = append(opts, cmdline.Suggestion{Insert: n, Label: n, Detail: commandSummary(n)})
		}
		return cmdline.Match(opts, word), from
	}
	name := strings.ToLower(fields[0])
	switch prev {
	case "--group":
		return cmdline.Match(m.groupSuggestions(), word), from
	case "--account":
		return cmdline.Match(m.accountSuggestions(), word), from
	}
	before := l.Before()
	if strings.HasPrefix(word, "-") {
		var opts []cmdline.Suggestion
		for _, f := range commandFlags[name] {
			opts = append(opts, cmdline.Suggestion{Insert: f[0], Label: f[0], Detail: f[1]})
		}
		return cmdline.Match(opts, word), from
	}
	start := len([]rune(fields[0])) + 1
	rest := strings.Trim(strings.TrimSpace(string([]rune(before)[min(start, len([]rune(before))):])), `"`)
	switch {
	case contactCommands[name]:
		for _, f := range fields[1:] {
			if strings.HasPrefix(f, "-") {
				return nil, from
			}
		}
		if _, taken := l.Picked[rest]; taken && strings.HasSuffix(before, " ") {
			return nil, from
		}
		return m.contactSuggestions(rest), start
	case name == "group":
		return cmdline.Match(m.groupSuggestions(), rest), start
	case name == "login":
		return cmdline.Match([]cmdline.Suggestion{{Insert: "icloud", Label: "icloud"}, {Insert: "google", Label: "google"}}, word), from
	case name == "set" && len(fields) <= 2:
		var opts []cmdline.Suggestion
		for k, d := range configKeys {
			opts = append(opts, cmdline.Suggestion{Insert: k, Label: k, Detail: d})
		}
		return cmdline.Match(opts, word), from
	case name == "help" && len(fields) <= 2:
		var opts []cmdline.Suggestion
		for _, n := range allCommandNames() {
			opts = append(opts, cmdline.Suggestion{Insert: n, Label: n, Detail: commandSummary(n)})
		}
		return cmdline.Match(opts, word), from
	}
	return nil, from
}

func (m *model) contactSuggestions(q string) []cmdline.Suggestion {
	var out []cmdline.Suggestion
	people := m.people
	if q != "" {
		people = search(people, q)
	}
	for i, c := range people {
		if i == 200 {
			break
		}
		ins := c.Name
		if strings.ContainsAny(ins, ` "'`) {
			ins = `"` + strings.ReplaceAll(ins, `"`, `\"`) + `"`
		}
		detail := ""
		if len(c.Phones) > 0 {
			detail = c.Phones[0].Value
		} else if len(c.Emails) > 0 {
			detail = c.Emails[0].Value
		}
		out = append(out, cmdline.Suggestion{Insert: ins, Label: c.Name, Detail: detail, ID: c.ID})
	}
	return out
}

func (m *model) groupSuggestions() []cmdline.Suggestion {
	var out []cmdline.Suggestion
	for _, it := range m.side {
		if it.heading {
			continue
		}
		ins := it.label
		if strings.Contains(ins, " ") {
			ins = `"` + ins + `"`
		}
		out = append(out, cmdline.Suggestion{Insert: ins, Label: it.label})
	}
	return out
}

func (m *model) accountSuggestions() []cmdline.Suggestion {
	var out []cmdline.Suggestion
	for _, a := range m.cfg.Accounts {
		out = append(out, cmdline.Suggestion{Insert: a.User, Label: a.User, Detail: account.KindName(a.Kind)})
	}
	return out
}

func commandSummary(n string) string {
	return map[string]string{
		"list": "the contacts as a list", "search": "find contacts", "add": "a new contact", "edit": "change a contact",
		"delete": "delete a contact", "groups": "the groups", "birthdays": "the coming birthdays", "export": "a contact as a vCard",
		"sync": "sync now", "show": "go to a contact", "group": "show one group", "all": "every contact", "new": "the form for a new contact",
		"copy": "copy the selected line", "login": "add an account", "accounts": "the accounts", "set": "a setting",
		"help": "keys and commands", "q": "quit",
	}[n]
}

// Hint is what the typed command takes.
func (m *model) Hint(text string) string {
	f := strings.Fields(text)
	if len(f) == 0 {
		return "a command: show, group, add, edit, search, birthdays, help ...  (tab or ↑↓ choose, enter takes)"
	}
	for _, w := range windowCommands {
		if strings.Fields(w[0])[0] == f[0] {
			return w[0] + ": " + w[1]
		}
	}
	if h, ok := commandHelp[f[0]]; ok {
		first := strings.SplitN(h, "\n", 2)[0]
		if f[0] == "edit" || f[0] == "delete" {
			first += "   (no NAME: the selected contact)"
		}
		return first
	}
	return ""
}

// execute runs a command line.
func (m *model) execute(line string) tea.Cmd {
	args, err := cmdline.SplitArgs(line)
	if err != nil || len(args) == 0 {
		if err != nil {
			m.setStatus(err.Error(), true)
		}
		return nil
	}
	name, rest := strings.ToLower(args[0]), args[1:]
	ref := func() (Contact, error) {
		n := 0
		for n < len(rest) && !strings.HasPrefix(rest[n], "-") {
			n++
		}
		r := strings.Join(rest[:n], " ")
		rest = rest[n:]
		if r == "" {
			if c, ok := m.selected(); ok {
				return c, nil
			}
			return Contact{}, errors.New("which contact? its name (tab lists them), or select one first")
		}
		if id, ok := m.cmd.Picked[r]; ok {
			r = id
		}
		return resolveContact(m.people, r)
	}
	switch name {
	case "q", "quit", "wq", "x", "exit":
		return tea.Quit
	case "show", "goto", "go":
		c, err := ref()
		if err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		m.selectContact(c.ID)
		m.focus = paneCard
		return nil
	case "all":
		m.sideSel, m.filter = 0, ""
		m.applyFilter(m.selectedID())
		return nil
	case "group":
		g := strings.Join(rest, " ")
		for i, it := range m.side {
			if !it.heading && strings.EqualFold(it.label, g) {
				m.sideSel = i
				m.applyFilter("")
				return nil
			}
		}
		m.setStatus("no group "+g, true)
		return nil
	case "new", "n":
		m.form = newContactForm(m, nil)
		if len(rest) > 0 {
			f, l := splitName(strings.Join(rest, " "))
			m.form.fields[0].input.SetValue(f)
			m.form.fields[1].input.SetValue(l)
		}
		m.popup = popForm
		return nil
	case "copy", "c":
		return m.copyField()
	case "search", "find", "/":
		m.filter = strings.Join(rest, " ")
		m.applyFilter("")
		return nil
	case "login":
		if len(rest) > 0 {
			m.loginKind = strings.ToLower(rest[0])
		}
		return m.runLogin()
	case "accounts":
		var b strings.Builder
		accountsCmd(&b)
		m.showOutput(":accounts", strings.TrimRight(b.String(), "\n"))
		return nil
	case "set":
		if len(rest) < 1 {
			m.setStatus("set KEY VALUE", true)
			return nil
		}
		if err := setConfigValue(rest[0], strings.Join(rest[1:], " ")); err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		if cfg, err := loadConfig(); err == nil {
			m.cfg = cfg
			m.people = contacts(m.store, cfg.SortByLast)
			m.applyFilter(m.selectedID())
		}
		m.setStatus("Set "+rest[0], false)
		return nil
	case "help", "h", "?":
		if len(rest) > 0 {
			if h, ok := commandHelp[rest[0]]; ok {
				m.showOutput(":help "+rest[0], h)
				return nil
			}
		}
		m.popup, m.helpTop = popHelp, 0
		return nil
	case "edit", "delete", "export":
		c, err := ref()
		if err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		if name == "delete" && !hasString(rest, "--yes") {
			m.askDelete(c)
			return nil
		}
		if name == "edit" && len(rest) == 0 {
			m.selectContact(c.ID)
			m.form = newContactForm(m, &c)
			m.popup = popForm
			return nil
		}
		rest = append([]string{c.ID}, rest...)
	}
	if !hasString(cliCommands, name) {
		m.setStatus(fmt.Sprintf("no command %q; :help lists them", name), true)
		return nil
	}
	if name == "sync" {
		return m.startSync("Synced")
	}
	m.syncing = true
	m.setStatus(":"+line+" …", false)
	now := m.now
	return func() tea.Msg {
		var out strings.Builder
		a := &app{out: &out, err: &out, in: bufio.NewReader(strings.NewReader("")), now: now}
		_, err := a.run(name, rest)
		return cmdDoneMsg{line: line, out: strings.TrimRight(out.String(), "\n"), err: err}
	}
}

func (m *model) selectContact(id string) {
	for i, c := range m.list {
		if c.ID == id {
			m.moveTo(i)
			return
		}
	}
	m.sideSel, m.filter = 0, "" // not in this group: show every contact
	m.applyFilter(id)
}

func (m *model) runLogin() tea.Cmd {
	self, err := os.Executable()
	if err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	args := []string{"login"}
	if m.loginKind != "" {
		args = append(args, m.loginKind)
	}
	m.loginKind = ""
	return tea.ExecProcess(exec.Command(self, args...), func(err error) tea.Msg {
		if err == nil {
			fmt.Print("\nPress enter to go back to the contacts.")
			fmt.Scanln()
		}
		return loginDoneMsg{}
	})
}
