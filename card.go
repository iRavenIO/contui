package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-vcard"
)

// Contacts as vCards. A contact is read into what the card shows; a change
// rewrites only the fields contui edits, and every other line (Apple's X-
// fields, photos, labels contui does not show) goes back as it was.

// Labeled is a phone, an email, a URL or a related name with its label.
type Labeled struct {
	Label string `json:"label,omitempty"` // mobile, home, work, iPhone, main, other, or the person's own
	Value string `json:"value"`
}

// Address is a postal address.
type Address struct {
	Label    string `json:"label,omitempty"`
	Street   string `json:"street,omitempty"`
	City     string `json:"city,omitempty"`
	Region   string `json:"region,omitempty"`
	Postcode string `json:"postcode,omitempty"`
	Country  string `json:"country,omitempty"`
}

// Contact is a card as the window and the commands see it.
type Contact struct {
	ID         string    `json:"id"` // stable: address book and UID
	UID        string    `json:"uid"`
	Book       string    `json:"book"` // address book href
	Href       string    `json:"-"`
	ETag       string    `json:"-"`
	Name       string    `json:"name"` // as it is shown
	First      string    `json:"first,omitempty"`
	Last       string    `json:"last,omitempty"`
	Middle     string    `json:"middle,omitempty"`
	Prefix     string    `json:"prefix,omitempty"`
	Suffix     string    `json:"suffix,omitempty"`
	Nickname   string    `json:"nickname,omitempty"`
	Company    string    `json:"company,omitempty"`
	Department string    `json:"department,omitempty"`
	Title      string    `json:"title,omitempty"`
	Phones     []Labeled `json:"phones,omitempty"`
	Emails     []Labeled `json:"emails,omitempty"`
	Addresses  []Address `json:"addresses,omitempty"`
	URLs       []Labeled `json:"urls,omitempty"`
	Related    []Labeled `json:"related,omitempty"`
	Birthday   string    `json:"birthday,omitempty"` // 2006-01-02, or --01-02 without the year
	Notes      string    `json:"notes,omitempty"`
	HasPhoto   bool      `json:"has_photo,omitempty"`
	IsCompany  bool      `json:"is_company,omitempty"`
	Groups     []string  `json:"groups,omitempty"` // names of the groups it is in

	group   bool     // an iCloud group card, not a person
	members []string // a group's member UIDs
}

// parseCard reads one vCard.
func parseCard(data string) (vcard.Card, error) {
	card, err := vcard.NewDecoder(strings.NewReader(data)).Decode()
	if err != nil {
		return nil, fmt.Errorf("unreadable contact: %v", err)
	}
	return card, nil
}

// readContact turns a vCard into a Contact.
func readContact(card vcard.Card, book, href, etag string) Contact {
	c := Contact{UID: card.Value(vcard.FieldUID), Book: book, Href: href, ETag: etag}
	c.ID = shortID(book + "#" + c.UID)
	if n := card.Name(); n != nil {
		c.First, c.Last, c.Middle = n.GivenName, n.FamilyName, n.AdditionalName
		c.Prefix, c.Suffix = n.HonorificPrefix, n.HonorificSuffix
	}
	c.Nickname = card.Value(vcard.FieldNickname)
	if org := card.Get(vcard.FieldOrganization); org != nil {
		parts := splitList(org.Value)
		c.Company = parts[0]
		if len(parts) > 1 {
			c.Department = parts[1]
		}
	}
	c.Title = card.Value(vcard.FieldTitle)
	c.Notes = card.Value(vcard.FieldNote)
	c.Birthday = normBirthday(card.Value(vcard.FieldBirthday))
	c.HasPhoto = card.Get(vcard.FieldPhoto) != nil
	for _, f := range card[vcard.FieldTelephone] {
		c.Phones = append(c.Phones, Labeled{Label: labelOf(card, f, "phone"), Value: f.Value})
	}
	for _, f := range card[vcard.FieldEmail] {
		c.Emails = append(c.Emails, Labeled{Label: labelOf(card, f, "email"), Value: f.Value})
	}
	for _, f := range card[vcard.FieldURL] {
		c.URLs = append(c.URLs, Labeled{Label: labelOf(card, f, "url"), Value: f.Value})
	}
	for _, f := range card["X-ABRELATEDNAMES"] {
		c.Related = append(c.Related, Labeled{Label: labelOf(card, f, "related"), Value: f.Value})
	}
	for _, f := range card[vcard.FieldAddress] {
		p := splitList(f.Value)
		get := func(i int) string {
			if i < len(p) {
				return p[i]
			}
			return ""
		}
		c.Addresses = append(c.Addresses, Address{Label: labelOf(card, f, "address"), Street: strings.TrimSpace(get(1) + " " + get(2)),
			City: get(3), Region: get(4), Postcode: get(5), Country: get(6)})
	}
	if strings.EqualFold(card.Value("X-ABSHOWAS"), "COMPANY") {
		c.IsCompany = true
	}
	if strings.EqualFold(card.Value("X-ADDRESSBOOKSERVER-KIND"), "group") || card.Kind() == vcard.KindGroup {
		c.group = true
		for _, m := range append(card.Values("X-ADDRESSBOOKSERVER-MEMBER"), card.Values(vcard.FieldMember)...) {
			c.members = append(c.members, strings.TrimPrefix(strings.TrimPrefix(m, "urn:uuid:"), "urn:UUID:"))
		}
	}
	c.Name = displayName(card, c)
	return c
}

// displayName is the name a list shows: the formatted name, else the
// parts, else the company, else the first email or number.
func displayName(card vcard.Card, c Contact) string {
	if c.IsCompany && c.Company != "" {
		return c.Company
	}
	if fn := strings.TrimSpace(card.Value(vcard.FieldFormattedName)); fn != "" {
		return fn
	}
	if n := strings.Join(strings.Fields(strings.Join([]string{c.Prefix, c.First, c.Middle, c.Last, c.Suffix}, " ")), " "); n != "" {
		return n
	}
	switch {
	case c.Company != "":
		return c.Company
	case len(c.Emails) > 0:
		return c.Emails[0].Value
	case len(c.Phones) > 0:
		return c.Phones[0].Value
	}
	return "No Name"
}

// labelOf is a field's label: Apple's own (item1.X-ABLabel), else the
// type (cell is "mobile"), leaving out the types that are no label.
func labelOf(card vcard.Card, f *vcard.Field, kind string) string {
	if f.Group != "" {
		for _, l := range card["X-ABLABEL"] {
			if strings.EqualFold(l.Group, f.Group) {
				return cleanLabel(l.Value)
			}
		}
	}
	for _, t := range f.Params.Types() {
		switch t {
		case "cell", "mobile":
			return "mobile"
		case "home", "work", "main", "iphone", "fax", "pager", "school", "other":
			if t == "iphone" {
				return "iPhone"
			}
			return t
		}
	}
	return ""
}

// cleanLabel turns Apple's "_$!<Mobile>!$_" into "mobile"; a label the
// person wrote stays as written.
func cleanLabel(s string) string {
	if strings.HasPrefix(s, "_$!<") && strings.HasSuffix(s, ">!$_") {
		s = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(s, "_$!<"), ">!$_"))
		switch s {
		case "homepage":
			return "home page"
		case "iphone":
			return "iPhone"
		}
	}
	// A known label written another way (Google's "Mobile") reads as the type.
	switch l := strings.ToLower(strings.TrimSpace(s)); l {
	case "mobile", "home", "work", "main", "other", "fax", "pager", "school":
		return l
	case "iphone":
		return "iPhone"
	}
	return s
}

// splitList splits a structured value (N, ORG, ADR) at unescaped ";".
func splitList(v string) []string {
	var out []string
	var cur strings.Builder
	esc := false
	for _, r := range v {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\':
			esc = true
		case r == ';':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}

// normBirthday reads the birthday forms vCards carry (1990-03-12,
// 19900312, --0312, --03-12, 1604-03-12 for "no year" from Apple) into
// 2006-01-02 or --01-02.
func normBirthday(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexAny(v, "T"); i > 0 {
		v = v[:i]
	}
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "--") {
		d := strings.ReplaceAll(v[2:], "-", "")
		if len(d) == 4 {
			return "--" + d[:2] + "-" + d[2:]
		}
		return ""
	}
	d := strings.ReplaceAll(v, "-", "")
	if len(d) != 8 {
		return ""
	}
	if d[:4] == "1604" { // Apple writes a birthday without a year in 1604
		return "--" + d[4:6] + "-" + d[6:]
	}
	return d[:4] + "-" + d[4:6] + "-" + d[6:]
}

// NextBirthday is the next date (from day) the birthday falls on, and the
// age then (0 when the year is not known).
func (c Contact) NextBirthday(day time.Time) (time.Time, int, bool) {
	b := c.Birthday
	if b == "" {
		return time.Time{}, 0, false
	}
	year := 0
	if !strings.HasPrefix(b, "--") {
		year, _ = strconv.Atoi(b[:4])
		b = "--" + b[5:]
	}
	m, _ := strconv.Atoi(b[2:4])
	d, _ := strconv.Atoi(b[5:7])
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	next := time.Date(day.Year(), time.Month(m), d, 0, 0, 0, 0, day.Location())
	if next.Before(day) {
		next = next.AddDate(1, 0, 0)
	}
	age := 0
	if year > 0 {
		age = next.Year() - year
	}
	return next, age, true
}

// sortKey orders the list: by last name or first name, as Contacts does;
// a name part that does not start with a letter ("(Amir)") is not sorted by.
func (c Contact) sortKey(byLast bool) string {
	k := c.Name
	switch {
	case c.IsCompany:
	case byLast && startsWithLetter(c.Last):
		k = c.Last + " " + c.First
	case !byLast && startsWithLetter(c.First):
		k = c.First + " " + c.Last
	case startsWithLetter(c.First):
		k = c.First + " " + c.Last
	}
	return strings.ToLower(strings.TrimSpace(k))
}

func startsWithLetter(s string) bool {
	for _, r := range strings.TrimSpace(s) {
		return unicode.IsLetter(r)
	}
	return false
}

// bucket puts Latin letters first, then other scripts, then the rest (#),
// as Contacts lists them.
func bucket(key string) int {
	for _, r := range key {
		switch {
		case r < 0x250 && unicode.IsLetter(r):
			return 0
		case unicode.IsLetter(r):
			return 1
		}
		return 2
	}
	return 2
}

// Initials are what the card shows without a photo: the first letters.
func (c Contact) Initials() string {
	first := func(s string) string {
		for _, r := range s {
			if unicode.IsLetter(r) {
				return strings.ToUpper(string(r))
			}
		}
		return ""
	}
	if !c.IsCompany && (startsWithLetter(c.First) || startsWithLetter(c.Last)) {
		if i := first(c.First) + first(c.Last); i != "" {
			return i
		}
	}
	var out string
	for _, w := range strings.Fields(c.Name) {
		if l := first(w); l != "" {
			out += l
		}
	}
	switch r := []rune(out); {
	case len(r) == 0:
		return "#"
	case len(r) > 2:
		return string(r[0]) + string(r[len(r)-1])
	}
	return out
}

// --- writing ---------------------------------------------------------------------

// Draft is what a new or edited contact says. nil lists leave the card's
// own as they are; an empty (non-nil) list removes them.
type Draft struct {
	First, Last, Company, Title, Notes, Birthday, Nickname *string
	Phones, Emails                                         []Labeled
	SetPhones, SetEmails                                   bool
	Addresses                                              []Address
	SetAddresses                                           bool
}

func ptr(s string) *string { return &s }

// newCardData is a new contact's vCard (3.0, which both iCloud and Google
// take) and its UID.
func newCardData(d Draft) (string, string, error) {
	card := vcard.Card{}
	uid := strings.ToUpper(newUUID())
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, uid)
	card.SetValue(vcard.FieldProductID, "-//koushamad//contui//EN")
	if err := applyDraft(card, d); err != nil {
		return "", "", err
	}
	data, err := encodeCard(card)
	return uid, data, err
}

// editCardData changes a contact's vCard, keeping what is not edited.
func editCardData(data string, d Draft) (string, error) {
	card, err := parseCard(data)
	if err != nil {
		return "", err
	}
	if err := applyDraft(card, d); err != nil {
		return "", err
	}
	return encodeCard(card)
}

func applyDraft(card vcard.Card, d Draft) error {
	n := card.Name()
	if n == nil {
		n = &vcard.Name{Field: &vcard.Field{}}
	}
	if d.First != nil {
		n.GivenName = strings.TrimSpace(*d.First)
	}
	if d.Last != nil {
		n.FamilyName = strings.TrimSpace(*d.Last)
	}
	set := func(key string, v *string) {
		if v == nil {
			return
		}
		if strings.TrimSpace(*v) == "" {
			delete(card, key)
			return
		}
		card.SetValue(key, strings.TrimSpace(*v))
	}
	set(vcard.FieldNickname, d.Nickname)
	set(vcard.FieldTitle, d.Title)
	set(vcard.FieldNote, d.Notes)
	if d.Company != nil {
		if strings.TrimSpace(*d.Company) == "" {
			delete(card, vcard.FieldOrganization)
		} else {
			card.Set(vcard.FieldOrganization, &vcard.Field{Value: part(strings.TrimSpace(*d.Company)), Params: vcard.Params{}})
		}
	}
	if d.Birthday != nil {
		b := strings.TrimSpace(*d.Birthday)
		switch {
		case b == "":
			delete(card, vcard.FieldBirthday)
		case normBirthday(b) == "":
			return fmt.Errorf("a birthday is a date like 1990-03-12, or --03-12 without the year")
		case strings.HasPrefix(normBirthday(b), "--"):
			// Apple's way of a birthday without a year, which iCloud and
			// Google both read.
			card.Set(vcard.FieldBirthday, &vcard.Field{Value: "1604" + strings.TrimPrefix(normBirthday(b), "-"),
				Params: vcard.Params{"X-APPLE-OMIT-YEAR": {"1604"}}})
		default:
			card.SetValue(vcard.FieldBirthday, normBirthday(b))
		}
	}
	if d.SetPhones {
		setLabeled(card, vcard.FieldTelephone, d.Phones)
	}
	if d.SetEmails {
		setLabeled(card, vcard.FieldEmail, d.Emails)
	}
	if d.SetAddresses {
		removeGrouped(card, vcard.FieldAddress)
		for _, a := range d.Addresses {
			f := &vcard.Field{Value: strings.Join([]string{"", "", part(a.Street), part(a.City), part(a.Region),
				part(a.Postcode), part(a.Country)}, ";"), Params: vcard.Params{}}
			labelField(card, f, a.Label)
			card.Add(vcard.FieldAddress, f)
		}
	}
	card.SetName(n)
	fn := strings.Join(strings.Fields(strings.Join([]string{n.HonorificPrefix, n.GivenName, n.AdditionalName, n.FamilyName, n.HonorificSuffix}, " ")), " ")
	if fn == "" {
		fn = card.Value(vcard.FieldOrganization)
		if fn != "" {
			fn = splitList(fn)[0]
			card.SetValue("X-ABSHOWAS", "COMPANY")
		}
	}
	if fn == "" {
		return errors.New("a contact needs a name or a company")
	}
	card.SetValue(vcard.FieldFormattedName, fn)
	card.SetRevision(time.Now().UTC())
	return nil
}

// setLabeled replaces the phones or emails, each with its label: one of
// vCard's types (mobile is CELL), else Apple's own label.
func setLabeled(card vcard.Card, key string, list []Labeled) {
	removeGrouped(card, key)
	for _, l := range list {
		if strings.TrimSpace(l.Value) == "" {
			continue
		}
		f := &vcard.Field{Value: strings.TrimSpace(l.Value), Params: vcard.Params{}}
		if key == vcard.FieldEmail {
			f.Params.Add(vcard.ParamType, "INTERNET")
		}
		labelField(card, f, l.Label)
		card.Add(key, f)
	}
}

func labelField(card vcard.Card, f *vcard.Field, label string) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "":
	case "mobile", "cell":
		f.Params.Add(vcard.ParamType, "CELL")
	case "home", "work", "main", "fax", "pager", "other":
		f.Params.Add(vcard.ParamType, strings.ToUpper(label))
	case "iphone":
		f.Params.Add(vcard.ParamType, "IPHONE")
	default: // the person's own label, as Apple writes it
		f.Group = nextItem(card)
		card.Add("X-ABLABEL", &vcard.Field{Group: f.Group, Value: label, Params: vcard.Params{}})
	}
}

// removeGrouped removes a key's fields and the X-ABLabel lines that name
// them.
func removeGrouped(card vcard.Card, key string) {
	groups := map[string]bool{}
	for _, f := range card[key] {
		if f.Group != "" {
			groups[strings.ToLower(f.Group)] = true
		}
	}
	delete(card, key)
	var keep []*vcard.Field
	for _, l := range card["X-ABLABEL"] {
		if !groups[strings.ToLower(l.Group)] {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		delete(card, "X-ABLABEL")
	} else {
		card["X-ABLABEL"] = keep
	}
}

// nextItem is a group name ("item7") not yet used in the card.
func nextItem(card vcard.Card) string {
	used := map[string]bool{}
	for _, fs := range card {
		for _, f := range fs {
			used[strings.ToLower(f.Group)] = true
		}
	}
	for i := 1; ; i++ {
		if g := "item" + strconv.Itoa(i); !used[g] {
			return g
		}
	}
}

// part is one part of a structured value (ORG, ADR): a ";" there would
// split it, and the encoder does not escape it, so it becomes ",".
func part(s string) string { return strings.ReplaceAll(s, ";", ",") }

// encodeCard writes a vCard; the encoder puts VERSION first and the rest
// in name order, so the same contact is always written the same.
func encodeCard(card vcard.Card) (string, error) {
	var b strings.Builder
	if err := vcard.NewEncoder(&b).Encode(card); err != nil {
		return "", err
	}
	return b.String(), nil
}

func shortID(s string) string {
	h := fnv.New64a()
	h.Write([]byte(s))
	return fmt.Sprintf("%012x", h.Sum64()&0xffffffffffff)
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
