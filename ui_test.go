package main

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/ui"
)

func uiWorld(t *testing.T, w, h int) (*model, *world) {
	wd := newWorld(t)
	wd.icloud.Put("card", "ali.vcf", icloudCard)
	wd.icloud.Put("card", "family.vcf", groupCard)
	wd.icloud.Put("card", "bas.vcf", strings.Replace(strings.Replace(googleCard, "de Vries;Anna", "Jansen;Bas", 1), "FN:Anna de Vries", "FN:Bas Jansen", 1))
	wd.google.Put("default", "anna.vcf", googleCard)
	cfg, _ := loadConfig()
	s, _ := openStore()
	syncStore(context.Background(), s, cfg.Accounts)
	s.Save()
	s.Close()
	m := newModel(cfg, func() time.Time { return time.Date(2026, 10, 10, 11, 20, 0, 0, time.UTC) }, ui.ColorsOff, true)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m, wd
}

func keys(m *model, ks ...string) {
	for _, k := range ks {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "backspace":
			msg = tea.KeyMsg{Type: tea.KeyBackspace}
		case "ctrl+u":
			msg = tea.KeyMsg{Type: tea.KeyCtrlU}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		run(m, msg)
	}
}

func typeIn(m *model, s string) {
	for _, r := range s {
		keys(m, string(r))
	}
}

func run(m *model, msg tea.Msg) {
	_, cmd := m.Update(msg)
	runCmd(m, cmd)
}

func runCmd(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			runCmd(m, c)
		}
	case tickMsg, nil:
	default:
		run(m, msg)
	}
}

func TestWindowLayout(t *testing.T) {
	m, _ := uiWorld(t, 130, 30)
	s := m.View()
	for _, want := range []string{"All Contacts", "iCloud", "Family", "Google", "Ahmadi", "Jansen", "de Vries", "AA", "Ali Ahmadi", "iRaven · Engineer", "mobile", "Tehran office", "Synced"} {
		if !strings.Contains(s, want) {
			t.Errorf("the window lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log("\n" + s)
	}
	for _, size := range [][2]int{{40, 12}, {80, 24}, {69, 20}, {200, 50}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
	}
}

func TestWindowKeys(t *testing.T) {
	m, _ := uiWorld(t, 130, 30)
	if c, _ := m.selected(); c.Name != "Ali Ahmadi" {
		t.Fatalf("first: %q", c.Name)
	}
	keys(m, "G") // by last name: Ahmadi, de Vries, Jansen
	if c, _ := m.selected(); c.Name != "Bas Jansen" {
		t.Fatalf("G: %q", c.Name)
	}
	keys(m, "g", "g")
	if c, _ := m.selected(); c.Name != "Ali Ahmadi" {
		t.Fatalf("gg: %q", c.Name)
	}
	keys(m, "'", "d")
	if c, _ := m.selected(); c.Name != "Anna de Vries" {
		t.Fatalf("'d: %q", c.Name)
	}
	keys(m, "/")
	typeIn(m, "vries")
	if len(m.list) != 1 || m.list[0].Name != "Anna de Vries" {
		t.Fatalf("filter: %+v", m.list)
	}
	keys(m, "esc")
	if len(m.list) != 3 {
		t.Fatalf("esc clears: %d", len(m.list))
	}
	keys(m, "h", "j") // groups: down to "All iCloud"
	keys(m, "j")      // Family
	if it := m.side[m.sideSel]; it.label != "Family" || len(m.list) != 1 {
		t.Fatalf("group: %+v %d", it, len(m.list))
	}
	keys(m, "l", "l", "j") // the card, its second line
	if m.focus != paneCard || m.field != 1 {
		t.Fatalf("card focus: %v %d", m.focus, m.field)
	}
	keys(m, "?")
	if !strings.Contains(m.View(), "contui keys and commands") {
		t.Fatal("help")
	}
	keys(m, "esc")
}

func TestWindowFormAndCommands(t *testing.T) {
	m, wd := uiWorld(t, 130, 34)
	keys(m, "n")
	typeIn(m, "Sara")
	keys(m, "tab")
	typeIn(m, "Karimi")
	keys(m, "tab", "tab", "tab", "enter") // to "+ add phone", enter adds a line
	typeIn(m, "+31 6 5555 0000")
	keys(m, "enter")
	if m.popup != popNone || !strings.Contains(m.status, "Added Sara Karimi") {
		t.Fatalf("after save: %v %q %v", m.popup, m.status, m.form)
	}
	found := false
	for _, d := range wd.icloud.Objects("card") {
		found = found || strings.Contains(d, "FN:Sara Karimi") && strings.Contains(d, "+31 6 5555 0000")
	}
	if !found {
		t.Fatal("Sara did not reach iCloud")
	}
	// :show with the menu, then :edit, then x.
	keys(m, ":")
	typeIn(m, "show sa")
	if len(m.cmd.Menu) != 1 || m.cmd.Menu[0].Label != "Sara Karimi" {
		t.Fatalf("menu: %+v", m.cmd.Menu)
	}
	keys(m, "tab", "enter")
	if c, _ := m.selected(); c.Name != "Sara Karimi" || m.focus != paneCard {
		t.Fatalf("show: %q", c.Name)
	}
	keys(m, ":")
	typeIn(m, "edit --title Designer")
	keys(m, "enter")
	if c, _ := m.selected(); c.Title != "Designer" {
		t.Fatalf(":edit: %+v %q", c, m.status)
	}
	keys(m, "x", "y")
	for _, c := range m.people {
		if c.Name == "Sara Karimi" {
			t.Fatal("Sara should be gone")
		}
	}
	keys(m, ":")
	typeIn(m, "birthdays --days 365")
	keys(m, "enter")
	if m.popup != popOutput || !strings.Contains(strings.Join(m.output.lines, "\n"), "Ali Ahmadi") {
		t.Fatalf(":birthdays: %v %q", m.popup, m.status)
	}
}
