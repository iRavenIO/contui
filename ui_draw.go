package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/tuikit/account"
	"gitlab.com/koushamad/tuikit/ui"
)

// Drawing the window, as Contacts lays it out: groups, names, the card.
// Every clickable thing leaves a hit area for the mouse.

const sidebarW = 24

type hitKind int

const (
	hitSide hitKind = iota
	hitRow
	hitLetter
	hitField
	hitPopup
)

type hit struct {
	x, y, w, h int
	kind       hitKind
	index      int
	letter     string
}

func (m *model) addHit(h hit) { *m.hits = append(*m.hits, h) }

func (m *model) sidebarShown() bool { return m.w >= 100 }

// columns are where the three columns are; a narrow window drops the
// groups, then shows the list or the card.
func (m *model) columns() (sideW, listX, listW, cardX, cardW int) {
	if m.sidebarShown() {
		sideW = sidebarW
	}
	listX = sideW
	if sideW > 0 {
		listX++
	}
	listW = min(36, max(26, (m.w-listX)/3))
	cardX = listX + listW + 1
	cardW = m.w - cardX
	if m.w < 70 { // one column: the list, or the card when it has the focus
		listW, cardX, cardW = m.w, 0, m.w
		listX = 0
	}
	return
}

func (m *model) listRows() int { return max(1, m.h-4) }

func (m *model) View() string {
	*m.hits = (*m.hits)[:0]
	if m.w == 0 || m.h == 0 {
		return ""
	}
	cv := ui.NewCanvas(m.w, m.h)
	if m.w < 40 || m.h < 12 {
		cv.Text(0, 0, "contui needs a window of at least 40x12.", ui.Style{}, m.w)
		return cv.Render(m.mode)
	}
	if !m.loggedIn {
		m.drawSignIn(cv)
		return cv.Render(m.mode)
	}
	line := ui.Style{FG: m.theme.Line()}
	sideW, listX, listW, cardX, cardW := m.columns()
	m.drawToolbar(cv)
	if sideW > 0 {
		m.drawSidebar(cv, 0, 2, sideW, m.h-3)
		for y := 2; y < m.h-1; y++ {
			cv.Set(sideW, y, '│', line)
		}
	}
	narrow := m.w < 70
	if !narrow || m.focus != paneCard {
		m.drawList(cv, listX, 2, listW, m.h-3)
	}
	if !narrow {
		for y := 2; y < m.h-1; y++ {
			cv.Set(cardX-1, y, '│', line)
		}
	}
	if !narrow || m.focus == paneCard {
		m.drawCard(cv, cardX, 2, cardW, m.h-3)
	}
	m.drawStatus(cv)
	switch m.popup {
	case popForm:
		m.drawForm(cv)
	case popConfirm:
		m.drawConfirm(cv)
	case popHelp:
		m.drawHelp(cv)
	case popOutput:
		m.drawOutput(cv)
	case popCmdline:
		m.cmd.Draw(cv, m.theme.Pop(), m.theme.Sel())
	}
	return cv.Render(m.mode)
}

func (m *model) drawSignIn(cv *ui.Canvas) {
	lines := []string{"contui", "Apple's Contacts in the terminal", "", "No account yet.", "",
		"i  iCloud: caltui's and contui's app-specific password", "g  Google: the sign-in in your browser", "",
		"Signed in to caltui already? Then contui has the account too.", "", "i iCloud    g Google    q quit"}
	y := max(0, (m.h-len(lines))/2)
	bw := 0
	for _, l := range lines[2:] {
		bw = max(bw, runewidth.StringWidth(l))
	}
	for i, l := range lines {
		x := max(0, (m.w-bw)/2)
		st := ui.Style{}
		if i < 2 {
			x = max(0, (m.w-runewidth.StringWidth(l))/2)
			st.Bold = i == 0
			st.Faint = i == 1
		}
		if i == len(lines)-1 || i == 8 {
			st.Faint = true
		}
		cv.Text(x, y+i, l, st, m.w-x)
	}
}

func (m *model) drawToolbar(cv *ui.Canvas) {
	title := "All Contacts"
	if m.sideSel < len(m.side) {
		title = m.side[m.sideSel].label
	}
	n := cv.Text(1, 0, title, ui.Style{Bold: true}, m.w/2)
	cv.Text(n+3, 0, fmt.Sprintf("%d", len(m.list)), ui.Style{Faint: true}, 8)
	search := "⌕ Search  /"
	st := ui.Style{Faint: true}
	if m.editing || m.filter != "" {
		search = "⌕ " + m.filter
		if m.editing {
			search += "▏"
		}
		st = ui.Style{BG: m.theme.Sel()}
	}
	w := min(36, m.w/2)
	cv.Fill(m.w-w-1, 0, w, 1, st)
	cv.Text(m.w-w, 0, search, st, w-1)
}

func (m *model) drawSidebar(cv *ui.Canvas, x, y, w, h int) {
	for i, it := range m.side {
		ly := y + i
		if ly >= y+h {
			break
		}
		if it.heading {
			cv.Text(x+1, ly, it.label, ui.Style{Faint: true, Bold: true}, w-2)
			continue
		}
		st := ui.Style{}
		if i == m.sideSel {
			st.BG = m.theme.Sel()
			if m.focus == paneGroups {
				st = ui.Style{BG: m.theme.Accent(), FG: "#FFFFFF"}
			}
			cv.Fill(x, ly, w, 1, st)
		}
		indent := 1
		if it.account != "" {
			indent = 3
		}
		cv.Text(x+indent, ly, it.label, st, w-indent-1)
		m.addHit(hit{x: x, y: ly, w: w, h: 1, kind: hitSide, index: i})
	}
}

type listRow struct {
	letter string // a heading
	index  int    // else the contact
}

func (m *model) rows() []listRow {
	var out []listRow
	last := ""
	for i, c := range m.list {
		if l := letterOf(c, m.cfg.SortByLast); l != last {
			out = append(out, listRow{letter: l})
			last = l
		}
		out = append(out, listRow{index: i})
	}
	return out
}

func (m *model) drawList(cv *ui.Canvas, x, y, w, h int) {
	rows := m.rows()
	// Keep the selection in view.
	selRow := 0
	for i, r := range rows {
		if r.letter == "" && r.index == m.sel {
			selRow = i
		}
	}
	if selRow < m.top {
		m.top = max(0, selRow-1)
	}
	if selRow >= m.top+h {
		m.top = selRow - h + 1
	}
	m.top = min(m.top, max(0, len(rows)-h))
	iw := w - 2 // the letter index takes the right edge
	for i := 0; i < h && m.top+i < len(rows); i++ {
		r := rows[m.top+i]
		ly := y + i
		if r.letter != "" {
			cv.Text(x+1, ly, r.letter, ui.Style{Bold: true, FG: m.theme.Accent()}, iw-1)
			continue
		}
		c := m.list[r.index]
		st := ui.Style{}
		if r.index == m.sel {
			st.BG = m.theme.Sel()
			if m.focus == paneList {
				st = ui.Style{BG: m.theme.Accent(), FG: "#FFFFFF"}
			}
			cv.Fill(x, ly, iw, 1, st)
		}
		n := m.nameParts(cv, x+2, ly, c, st, iw-3)
		if c.Company != "" && c.Company != c.Name && iw-3-n > 8 {
			cv.Text(x+2+n+2, ly, c.Company, ui.Style{Faint: st.BG == "", FG: st.FG, BG: st.BG}, iw-5-n)
		}
		m.addHit(hit{x: x, y: ly, w: iw, h: 1, kind: hitRow, index: r.index})
	}
	if len(m.list) == 0 {
		msg := "No contacts"
		if m.filter != "" {
			msg = "No matches for " + m.filter
		}
		cv.Text(x+2, y+1, msg, ui.Style{Faint: true}, iw-2)
	}
	// The letter index, as Contacts has on its right edge.
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZ#"
	cur := ""
	if c, ok := m.selected(); ok {
		cur = letterOf(c, m.cfg.SortByLast)
	}
	step := max(1, (len(letters)+h-1)/h)
	for i := 0; i*step < len(letters) && i < h; i++ {
		l := string(letters[i*step])
		st := ui.Style{Faint: true}
		if l == cur {
			st = ui.Style{Bold: true, FG: m.theme.Accent()}
		}
		cv.Text(x+w-1, y+i, l, st, 1)
		m.addHit(hit{x: x + w - 1, y: y + i, w: 1, h: 1, kind: hitLetter, letter: l})
	}
}

// nameParts writes a name as Contacts does: the sorted-by part in bold.
func (m *model) nameParts(cv *ui.Canvas, x, y int, c Contact, st ui.Style, max int) int {
	if c.IsCompany || c.First == "" || c.Last == "" {
		b := st
		b.Bold = true
		return cv.Text(x, y, c.Name, b, max)
	}
	first, last := st, st
	if m.cfg.SortByLast {
		last.Bold = true
	} else {
		first.Bold = true
	}
	n := cv.Text(x, y, c.First+" ", first, max)
	return n + cv.Text(x+n, y, c.Last, last, max-n)
}

func (m *model) drawCard(cv *ui.Canvas, x, y, w, h int) {
	c, ok := m.selected()
	if !ok {
		cv.Text(x+2, y+1, "No contact selected", ui.Style{Faint: true}, w-2)
		return
	}
	// The initials in a circle (photos: in a later version).
	ini := c.Initials()
	cw := max(6, runewidth.StringWidth(ini)+4)
	cx := x + (w-cw)/2
	circle := ui.Style{FG: m.theme.Line()}
	cv.Text(cx, y, "╭"+strings.Repeat("─", cw-2)+"╮", circle, cw)
	cv.Text(cx, y+1, "│", circle, 1)
	cv.Text(cx+cw-1, y+1, "│", circle, 1)
	cv.Text(cx+(cw-runewidth.StringWidth(ini))/2, y+1, ini, ui.Style{Bold: true}, cw-2)
	cv.Text(cx, y+2, "╰"+strings.Repeat("─", cw-2)+"╯", circle, cw)
	center := func(ly int, s string, st ui.Style) {
		sw := min(runewidth.StringWidth(s), w-2)
		cv.Text(x+(w-sw)/2, ly, s, st, w-2)
	}
	center(y+4, c.Name, ui.Style{Bold: true})
	sub := strings.Join(nonEmpty(c.Company, c.Title), " · ")
	if c.Company == c.Name {
		sub = c.Title
	}
	center(y+5, sub, ui.Style{Faint: true})

	// The labels' column fits the longest label (Apple's own and the
	// person's), up to a third of the card.
	rows := m.cardRows()
	lw := 8
	for _, r := range rows {
		lw = max(lw, runewidth.StringWidth(r.label))
	}
	lw = min(lw, max(8, w/3))
	ly := y + 7
	for i, r := range rows {
		if ly >= y+h-1 {
			break
		}
		lines := []string{r.value}
		if r.label == "notes" {
			lines = ui.Wrap(r.value, max(10, w-lw-4))
		}
		st := ui.Style{}
		if i == m.field && m.focus == paneCard {
			st.BG = m.theme.Sel()
			cv.Fill(x+1, ly, w-2, len(lines), st)
		}
		cv.TextRight(x+1, ly, lw, r.label, ui.Style{Faint: true, BG: st.BG})
		for j, l := range lines {
			if ly+j >= y+h-1 {
				break
			}
			cv.Text(x+lw+3, ly+j, l, st, w-lw-4)
		}
		m.addHit(hit{x: x, y: ly, w: w, h: len(lines), kind: hitField, index: i})
		ly += len(lines)
	}
	if b := m.store.Collection(c.Book); b != nil && ly < y+h-1 {
		ly++
		cv.TextRight(x+1, ly, lw, "account", ui.Style{Faint: true})
		cv.Text(x+lw+3, ly, account.List(m.cfg.Accounts).Label(b.Account), ui.Style{Faint: true}, w-lw-4)
	}
}

func (m *model) hints() string {
	switch {
	case m.editing:
		return "type to filter  ↑↓ choose  enter keep  esc clear"
	case m.focus == paneCard:
		return "jk line  c copy  e edit  h back  : command  ? keys"
	case m.focus == paneGroups:
		return "jk group  l names  : command  ? keys"
	}
	return "jk move  'a letter  / filter  n new  e edit  : command  ? keys"
}

func (m *model) drawStatus(cv *ui.Canvas) {
	y := m.h - 1
	left, st := "", ui.Style{Faint: true}
	switch {
	case m.status != "":
		left, st = m.status, ui.Style{}
		if m.bad {
			st = ui.Style{FG: ui.AppleRed}
		}
	case m.syncing:
		left = "Syncing…"
	case m.offline && m.store != nil:
		left = "Offline · as of " + m.store.Synced.In(m.now().Location()).Format("15:04")
	case m.store != nil && !m.store.Synced.IsZero():
		left = "Synced " + m.store.Synced.In(m.now().Location()).Format("15:04")
	}
	if m.store != nil && len(m.store.Outbox) > 0 {
		left += fmt.Sprintf(" · %d waiting to be sent", len(m.store.Outbox))
	}
	hints := m.hints()
	hw := runewidth.StringWidth(hints)
	cv.Text(1, y, left, st, max(0, m.w-hw-4))
	if m.w-hw-1 > runewidth.StringWidth(left)+3 {
		cv.Text(m.w-hw-1, y, hints, ui.Style{Faint: true}, hw)
	}
}

// --- popovers ----------------------------------------------------------------------

func (m *model) popupBox(cv *ui.Canvas, w, h int) (x, y, iw, ih int) {
	w, h = min(w, m.w-2), min(h, m.h-2)
	x, y = (m.w-w)/2, max(1, (m.h-h)/2)
	cv.Box(x, y, w, h, ui.Style{FG: m.theme.Line(), BG: m.theme.Pop()}, ui.Style{BG: m.theme.Pop()})
	m.addHit(hit{x: x, y: y, w: w, h: h, kind: hitPopup})
	return x + 2, y + 1, w - 4, h - 2
}

func (m *model) drawConfirm(cv *ui.Canvas) {
	x, y, iw, _ := m.popupBox(cv, 50, 5)
	bg := m.theme.Pop()
	cv.Text(x, y, m.confirm.text, ui.Style{Bold: true, BG: bg}, iw)
	cv.Text(x, y+2, "y delete    esc cancel", ui.Style{Faint: true, BG: bg}, iw)
}

func helpLines() [][2]string {
	return [][2]string{
		{"#", "Moving (as in vim)"},
		{"j k  ↓ ↑", "the next / previous contact (in the card: line; on the left: group)"},
		{"h l  ← →  tab", "between groups, names and the card"},
		{"gg  G", "the first / the last contact"},
		{"'a  ... 'z", "the first contact under a letter (or click the index)"},
		{"ctrl-d  ctrl-u", "half a page down / up"},
		{"enter", "groups → names → card; on a line of the card: copy it"},
		{"", ""},
		{"#", "Contacts"},
		{"/", "filter as you type: names, numbers (any form), emails, companies"},
		{"esc", "clear the filter"},
		{"c  y", "copy the selected number, email or address"},
		{"n", "a new contact"},
		{"e", "edit the contact"},
		{"x  delete", "delete it (asks first)"},
		{"r", "sync now (it also syncs every minute)"},
		{"", ""},
		{"#", "In the form"},
		{"tab ↓  /  ↑", "the next / previous field"},
		{"space ← →", "on a label: mobile, home, work, iPhone, main, other"},
		{"enter", "save; on \"+ add\" a new line; esc cancels"},
		{"", ""},
		{"#", "Commands (: as in vim; tab or ↑↓ choose, enter takes)"},
		{":show NAME", "go to a contact (the menu lists them)"},
		{":group NAME", "one group or account; :all for every contact"},
		{":add NAME --phone N", "add a contact (--email, --company, --birthday ...)"},
		{":edit [NAME] ...", "change one: --add-phone, --title ...; no options: the form"},
		{":delete [NAME]", "delete one (asks)"},
		{":search TEXT", "filter (as /)"},
		{":birthdays", "the coming birthdays (also :list, :groups)"},
		{":login google", "add an account; :accounts lists them"},
		{":set sort first", "sort by first name (last is the default)"},
		{":help COMMAND", "one command's options"},
		{":q", "quit"},
		{"?", "this help"},
		{"", ""},
		{"#", "Mouse"},
		{"click", "select; double-click opens the card; the index jumps"},
		{"", ""},
		{"#", "In the terminal"},
		{"contui help", "every command; contui help add for one"},
	}
}

func (m *model) drawHelp(cv *ui.Canvas) {
	lines := helpLines()
	x, y, iw, ih := m.popupBox(cv, 86, min(len(lines)+4, m.h-2))
	bg := m.theme.Pop()
	cv.Text(x, y, "contui keys and commands", ui.Style{Bold: true, BG: bg}, iw)
	cv.TextRight(x, y, iw, "↑↓ scroll  esc close", ui.Style{Faint: true, BG: bg})
	room := ih - 2
	m.helpTop = max(0, min(m.helpTop, len(lines)-room))
	for i, l := range lines[m.helpTop:min(len(lines), m.helpTop+room)] {
		ly := y + 2 + i
		if l[0] == "#" {
			cv.Text(x, ly, l[1], ui.Style{Bold: true, FG: ui.AppleRed, BG: bg}, iw)
			continue
		}
		cv.Text(x, ly, l[0], ui.Style{Bold: true, BG: bg}, 22)
		cv.Text(x+23, ly, l[1], ui.Style{BG: bg}, iw-23)
	}
	if m.helpTop+room < len(lines) {
		cv.TextRight(x, y+ih-1, iw, "more ↓", ui.Style{Faint: true, BG: bg})
	}
}

func (m *model) drawOutput(cv *ui.Canvas) {
	o := m.output
	w := 24
	for _, l := range o.lines {
		w = max(w, runewidth.StringWidth(l)+4)
	}
	x, y, iw, ih := m.popupBox(cv, min(w, m.w-2), min(len(o.lines)+4, m.h-2))
	bg := m.theme.Pop()
	cv.Text(x, y, o.title, ui.Style{Bold: true, BG: bg}, iw)
	room := ih - 2
	o.top = max(0, min(o.top, len(o.lines)-room))
	for i, l := range o.lines[o.top:min(len(o.lines), o.top+room)] {
		cv.Text(x, y+2+i, l, ui.Style{BG: bg}, iw)
	}
	if o.top+room < len(o.lines) {
		cv.TextRight(x, y+ih-1, iw, "more ↓", ui.Style{Faint: true, BG: bg})
	}
}

// --- mouse -------------------------------------------------------------------------

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if !m.loggedIn || m.popup == popCmdline {
		return nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		if msg.Action == tea.MouseActionPress && m.popup == popNone {
			m.focus = paneList
			if msg.Button == tea.MouseButtonWheelUp {
				m.move(-3)
			} else {
				m.move(3)
			}
		}
		return nil
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return nil
		}
	default:
		return nil
	}
	var h *hit
	for i := len(*m.hits) - 1; i >= 0; i-- {
		c := &(*m.hits)[i]
		if msg.X >= c.x && msg.X < c.x+c.w && msg.Y >= c.y && msg.Y < c.y+c.h {
			h = c
			break
		}
	}
	if m.popup != popNone {
		if h == nil || h.kind != hitPopup {
			if m.popup != popForm {
				m.popup = popNone
			}
		}
		return nil
	}
	if h == nil {
		return nil
	}
	key := fmt.Sprintf("%d|%d|%s", h.kind, h.index, h.letter)
	double := m.lastClick.key == key && time.Since(m.lastClick.at) < 400*time.Millisecond
	m.lastClick = click{at: time.Now(), key: key}
	switch h.kind {
	case hitSide:
		m.sideSel, m.focus = h.index, paneGroups
		m.applyFilter("")
	case hitRow:
		m.moveTo(h.index)
		m.focus = paneList
		if double {
			m.focus = paneCard
		}
	case hitLetter:
		m.jumpToLetter(rune(h.letter[0]))
	case hitField:
		m.field, m.focus = h.index, paneCard
		if double {
			return m.copyField()
		}
	}
	return nil
}
