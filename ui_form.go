package main

import (
	"errors"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/ui"
)

// The new and edit form, as Contacts' card in edit mode: names, company,
// each phone and email on a line of its own with its label, a line to add
// another, birthday and notes. Tab and the arrows move, space or ← → change
// a label, enter saves (on "+ add": a new line), esc cancels.

type fkind int

const (
	fText   fkind = iota
	fLabel        // the label of a phone or email (a choice)
	fAdd          // "+ add phone"
	fChoice       // the account of a new contact
)

type ffield struct {
	kind    fkind
	name    string // what the row says on the left
	section string // "phone" or "email" for their lines
	input   textinput.Model
	choices []string
	choice  int
}

type contactForm struct {
	editing *Contact
	fields  []*ffield
	focus   int
	err     string
	accts   []Account
}

var phoneLabels = []string{"mobile", "home", "work", "iPhone", "main", "other"}
var emailLabels = []string{"home", "work", "other"}

func textF(name, value, placeholder string) *ffield {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	in.CharLimit = 500
	in.SetValue(value)
	in.CursorEnd()
	return &ffield{kind: fText, name: name, input: in}
}

func labelF(section string, choices []string, current string) *ffield {
	f := &ffield{kind: fLabel, section: section, choices: append([]string{}, choices...)}
	for i, c := range f.choices {
		if strings.EqualFold(c, current) {
			f.choice = i
			return f
		}
	}
	if current != "" { // the person's own label stays one of the choices
		f.choices = append(f.choices, current)
		f.choice = len(f.choices) - 1
	}
	return f
}

func newContactForm(m *model, c *Contact) *contactForm {
	f := &contactForm{editing: c}
	var cc Contact
	if c != nil {
		cc = *c
	}
	f.fields = []*ffield{
		textF("first", cc.First, "First"),
		textF("last", cc.Last, "Last"),
		textF("company", cc.Company, "Company"),
		textF("job title", cc.Title, "Job Title"),
	}
	for _, p := range cc.Phones {
		f.fields = append(f.fields, labelF("phone", phoneLabels, p.Label), textF("", p.Value, "Phone"))
		f.fields[len(f.fields)-1].section = "phone"
	}
	f.fields = append(f.fields, &ffield{kind: fAdd, name: "+ add phone", section: "phone"})
	for _, e := range cc.Emails {
		f.fields = append(f.fields, labelF("email", emailLabels, e.Label), textF("", e.Value, "Email"))
		f.fields[len(f.fields)-1].section = "email"
	}
	f.fields = append(f.fields, &ffield{kind: fAdd, name: "+ add email", section: "email"},
		textF("birthday", cc.Birthday, "1990-03-12, or --03-12"),
		textF("notes", cc.Notes, "Notes"))
	if c == nil && len(m.cfg.Accounts) > 1 {
		acc := &ffield{kind: fChoice, name: "account"}
		list := account.List(m.cfg.Accounts)
		for _, a := range m.cfg.Accounts {
			acc.choices = append(acc.choices, list.Label(a.ID()))
			f.accts = append(f.accts, a)
			if m.cfg.DefaultAccount != "" {
				if d, err := list.Find(m.cfg.DefaultAccount); err == nil && d.ID() == a.ID() {
					acc.choice = len(acc.choices) - 1
				}
			}
		}
		f.fields = append(f.fields, acc)
	}
	f.focusField(0)
	return f
}

func (f *contactForm) focusField(i int) {
	for _, fl := range f.fields {
		if fl.kind == fText {
			fl.input.Blur()
		}
	}
	f.focus = (i + len(f.fields)) % len(f.fields)
	if fl := f.fields[f.focus]; fl.kind == fText {
		fl.input.Focus()
	}
}

func (m *model) formKey(k tea.KeyMsg) tea.Cmd {
	f := m.form
	fl := f.fields[f.focus]
	switch k.String() {
	case "esc":
		m.popup, m.form = popNone, nil
		return nil
	case "tab", "down":
		f.focusField(f.focus + 1)
		return nil
	case "shift+tab", "up":
		f.focusField(f.focus - 1)
		return nil
	case "enter":
		if fl.kind == fAdd {
			f.addLine(f.focus)
			return nil
		}
		return m.saveForm()
	case "ctrl+s":
		return m.saveForm()
	}
	switch fl.kind {
	case fLabel, fChoice:
		switch k.String() {
		case " ", "right", "l":
			fl.choice = (fl.choice + 1) % len(fl.choices)
		case "left", "h":
			fl.choice = (fl.choice - 1 + len(fl.choices)) % len(fl.choices)
		}
		return nil
	case fAdd:
		return nil
	}
	var cmd tea.Cmd
	fl.input, cmd = fl.input.Update(k)
	f.err = ""
	return cmd
}

// addLine puts a new phone or email line before "+ add", and goes to it.
func (f *contactForm) addLine(at int) {
	sec := f.fields[at].section
	labels, ph := phoneLabels, "Phone"
	if sec == "email" {
		labels, ph = emailLabels, "Email"
	}
	val := textF("", "", ph)
	val.section = sec
	line := []*ffield{labelF(sec, labels, ""), val}
	f.fields = append(f.fields[:at], append(line, f.fields[at:]...)...)
	f.focusField(at + 1)
}

func (f *contactForm) value(name string) string {
	for _, fl := range f.fields {
		if fl.kind == fText && fl.name == name {
			return strings.TrimSpace(fl.input.Value())
		}
	}
	return ""
}

// lines are the phones or emails the form holds, with their labels.
func (f *contactForm) lines(section string) []Labeled {
	out := []Labeled{}
	for i, fl := range f.fields {
		if fl.kind == fText && fl.section == section && i > 0 && f.fields[i-1].kind == fLabel {
			if v := strings.TrimSpace(fl.input.Value()); v != "" {
				lb := f.fields[i-1]
				out = append(out, Labeled{Label: lb.choices[lb.choice], Value: v})
			}
		}
	}
	return out
}

func (f *contactForm) draft() (Draft, error) {
	first, last, company := f.value("first"), f.value("last"), f.value("company")
	if first == "" && last == "" && company == "" {
		return Draft{}, errors.New("a contact needs a name or a company")
	}
	bday := f.value("birthday")
	if bday != "" && normBirthday(bday) == "" {
		return Draft{}, errors.New("a birthday is like 1990-03-12, or --03-12 without the year")
	}
	title, notes := f.value("job title"), f.value("notes")
	return Draft{First: &first, Last: &last, Company: &company, Title: &title, Notes: &notes, Birthday: &bday,
		Phones: f.lines("phone"), SetPhones: true, Emails: f.lines("email"), SetEmails: true}, nil
}

func (m *model) saveForm() tea.Cmd {
	f := m.form
	d, err := f.draft()
	if err != nil {
		f.err = err.Error()
		return nil
	}
	name := strings.TrimSpace(*d.First + " " + *d.Last)
	if name == "" {
		name = *d.Company
	}
	if f.editing != nil {
		c := *f.editing
		m.popup, m.form = popNone, nil
		return m.write("Saved "+name, func(s *Store) error {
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
			s.Queue(Change{Op: "put", Collection: b.Href, Href: c.Href, ETag: obj.ETag, Data: data, Title: name})
			return nil
		})
	}
	acct := ""
	for _, fl := range f.fields {
		if fl.kind == fChoice {
			acct = f.accts[fl.choice].ID()
		}
	}
	uid, data, err := newCardData(d)
	if err != nil {
		f.err = err.Error()
		return nil
	}
	m.popup, m.form = popNone, nil
	return m.write("Added "+name, func(s *Store) error {
		var book *Book
		for _, b := range s.Collections {
			if (acct == "" || b.Account == acct) && !b.ReadOnly {
				book = b
				break
			}
		}
		if book == nil {
			return errors.New("no address book to add to yet; wait for the sync")
		}
		s.Queue(Change{Op: "put", Collection: book.Href, Href: strings.TrimSuffix(book.Href, "/") + "/" + uid + ".vcf", Data: data, Title: name})
		return nil
	})
}

func (m *model) drawForm(cv *ui.Canvas) {
	f := m.form
	title := "New Contact"
	if f.editing != nil {
		title = "Edit " + f.editing.Name
	}
	// A phone or email line is two fields on one row.
	rows := 0
	for i, fl := range f.fields {
		if !(fl.kind == fText && fl.section != "" && i > 0 && f.fields[i-1].kind == fLabel) {
			rows++
		}
	}
	x, y, iw, ih := m.popupBox(cv, 68, rows+6)
	bg := m.theme.Pop()
	cv.Text(x, y, title, ui.Style{Bold: true, BG: bg}, iw)
	const lw = 12
	ly := y + 2
	for i := 0; i < len(f.fields) && ly < y+ih-2; i++ {
		fl := f.fields[i]
		focused := i == f.focus
		cell := func(cx, w int, active bool) ui.Style {
			st := ui.Style{BG: bg}
			if active {
				st.BG = m.theme.Sel()
				cv.Fill(cx, ly, w, 1, st)
			}
			return st
		}
		switch fl.kind {
		case fText:
			cv.Text(x, ly, fl.name, ui.Style{Faint: !focused, Bold: focused, BG: bg}, lw)
			m.drawInput(cv, x+lw+1, ly, iw-lw-1, fl, focused, cell(x+lw+1, iw-lw-1, focused))
		case fLabel:
			val := f.fields[i+1]
			lst := cell(x, lw, focused)
			lab := fl.choices[fl.choice]
			if focused {
				lab = "‹" + lab + "›"
			}
			cv.TextRight(x, ly, lw, lab, ui.Style{Faint: !focused, Bold: focused, BG: lst.BG})
			vf := f.focus == i+1
			m.drawInput(cv, x+lw+1, ly, iw-lw-1, val, vf, cell(x+lw+1, iw-lw-1, vf))
			i++
		case fAdd:
			st := cell(x, iw, focused)
			cv.Text(x+lw+1, ly, fl.name, ui.Style{FG: m.theme.Accent(), Bold: focused, BG: st.BG}, iw-lw-1)
		case fChoice:
			cv.Text(x, ly, fl.name, ui.Style{Faint: !focused, Bold: focused, BG: bg}, lw)
			st := cell(x+lw+1, iw-lw-1, focused)
			n := cv.Text(x+lw+1, ly, fl.choices[fl.choice], st, iw-lw-1)
			if focused {
				cv.Text(x+lw+1+n+2, ly, "‹ space ›", ui.Style{Faint: true, BG: st.BG}, iw-lw-n-3)
			}
		}
		ly++
	}
	foot := "enter save   tab next   space label   esc cancel"
	st := ui.Style{Faint: true, BG: bg}
	if f.err != "" {
		foot, st = f.err, ui.Style{FG: ui.AppleRed, BG: bg}
	}
	cv.Text(x, y+ih-1, foot, st, iw)
}

func (m *model) drawInput(cv *ui.Canvas, x, y, w int, fl *ffield, focused bool, st ui.Style) {
	val := fl.input.Value()
	if val == "" && !focused {
		cv.Text(x, y, fl.input.Placeholder, ui.Style{Faint: true, BG: st.BG}, w)
		return
	}
	if runewidth.StringWidth(val) > w-1 {
		val = runewidth.TruncateLeft(val, runewidth.StringWidth(val)-(w-2), "…")
	}
	n := cv.Text(x, y, val, st, w-1)
	if focused {
		cv.Set(x+n, y, '▏', st)
	}
}
