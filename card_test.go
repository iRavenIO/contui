package main

import (
	"strings"
	"testing"
	"time"
)

// A card as iCloud keeps it: Apple's labels (item1.X-ABLabel), a photo, a
// birthday without the year, a field contui does not show.
const icloudCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nPRODID:-//Apple Inc.//iOS 18.0//EN\r\n" +
	"N:Ahmadi;Ali;;;\r\nFN:Ali Ahmadi\r\nORG:iRaven;Engineering;\r\nTITLE:Engineer\r\n" +
	"TEL;type=CELL;type=VOICE;type=pref:+31 6 1234 5678\r\n" +
	"item1.TEL:+98 21 555 0101\r\nitem1.X-ABLabel:Tehran office\r\n" +
	"EMAIL;type=INTERNET;type=WORK;type=pref:ali@iraven.io\r\n" +
	"item2.EMAIL;type=INTERNET:ali@example.com\r\nitem2.X-ABLabel:_$!<Other>!$_\r\n" +
	"item3.ADR;type=HOME:;;Keizersgracht 1;Amsterdam;;1015 CJ;Netherlands\r\n" +
	"BDAY;X-APPLE-OMIT-YEAR=1604:1604-03-12\r\n" +
	"PHOTO;ENCODING=b;TYPE=JPEG:/9j/4AAQSkZJRgABAQAAAQABAAD\r\n" +
	"X-SOCIALPROFILE;type=twitter:x-apple:ali\r\nNOTE:Met at FOSDEM\r\n" +
	"UID:ABC-123\r\nEND:VCARD\r\n"

// A card as Google's CardDAV gives it.
const googleCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nN:de Vries;Anna;;;\r\nFN:Anna de Vries\r\n" +
	"TEL;TYPE=CELL:+31 6 9876 5432\r\nEMAIL;TYPE=INTERNET;TYPE=HOME:anna@gmail.com\r\n" +
	"BDAY:1990-07-04\r\nUID:g-1\r\nEND:VCARD\r\n"

const groupCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nN:Family\r\nFN:Family\r\nX-ADDRESSBOOKSERVER-KIND:group\r\n" +
	"X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:ABC-123\r\nUID:grp-1\r\nEND:VCARD\r\n"

func read(t *testing.T, data string) Contact {
	t.Helper()
	card, err := parseCard(data)
	if err != nil {
		t.Fatal(err)
	}
	return readContact(card, "/book/", "/book/x.vcf", `"e1"`)
}

func TestReadICloudCard(t *testing.T) {
	c := read(t, icloudCard)
	if c.Name != "Ali Ahmadi" || c.First != "Ali" || c.Last != "Ahmadi" || c.Company != "iRaven" || c.Department != "Engineering" || c.Title != "Engineer" {
		t.Fatalf("names: %+v", c)
	}
	if len(c.Phones) != 2 || c.Phones[0] != (Labeled{"mobile", "+31 6 1234 5678"}) || c.Phones[1] != (Labeled{"Tehran office", "+98 21 555 0101"}) {
		t.Fatalf("phones: %+v", c.Phones)
	}
	if len(c.Emails) != 2 || c.Emails[0].Label != "work" || c.Emails[1].Label != "other" {
		t.Fatalf("emails: %+v", c.Emails)
	}
	if a := c.Addresses[0]; a.Street != "Keizersgracht 1" || a.City != "Amsterdam" || a.Postcode != "1015 CJ" || a.Label != "home" {
		t.Fatalf("address: %+v", a)
	}
	if c.Birthday != "--03-12" || !c.HasPhoto || c.Notes != "Met at FOSDEM" || c.Initials() != "AA" {
		t.Fatalf("birthday %q photo %v notes %q", c.Birthday, c.HasPhoto, c.Notes)
	}
	next, age, ok := c.NextBirthday(time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC))
	if !ok || !next.Equal(time.Date(2027, 3, 12, 0, 0, 0, 0, time.UTC)) || age != 0 {
		t.Fatalf("next birthday %v age %d", next, age)
	}
}

func TestReadGoogleAndGroupCards(t *testing.T) {
	c := read(t, googleCard)
	if c.Phones[0].Label != "mobile" || c.Emails[0].Label != "home" || c.Birthday != "1990-07-04" {
		t.Fatalf("%+v", c)
	}
	if _, age, _ := c.NextBirthday(time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)); age != 37 {
		t.Fatalf("age %d", age)
	}
	g := read(t, groupCard)
	if !g.group || len(g.members) != 1 || g.members[0] != "ABC-123" || g.Name != "Family" {
		t.Fatalf("group: %+v", g)
	}
}

func TestEditKeepsWhatIsNotEdited(t *testing.T) {
	out, err := editCardData(icloudCard, Draft{
		Phones:    []Labeled{{"mobile", "+31 6 1111 2222"}, {"Studio", "+31 20 123 4567"}},
		SetPhones: true, Title: ptr("Lead engineer")})
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"PHOTO", "X-SOCIALPROFILE", "item2.X-ABLABEL:_$!<Other>!$_", "BDAY;X-APPLE-OMIT-YEAR=1604:1604-03-12", "NOTE:Met at FOSDEM", "UID:ABC-123"} {
		if !strings.Contains(strings.ToUpper(out), strings.ToUpper(keep)) {
			t.Errorf("lost %q:\n%s", keep, out)
		}
	}
	if strings.Contains(out, "Tehran office") || strings.Contains(out, "1234 5678") {
		t.Errorf("the old phones and their labels must go:\n%s", out)
	}
	c := read(t, out)
	if len(c.Phones) != 2 || c.Phones[0] != (Labeled{"mobile", "+31 6 1111 2222"}) || c.Phones[1] != (Labeled{"Studio", "+31 20 123 4567"}) || c.Title != "Lead engineer" {
		t.Fatalf("after the edit: %+v", c)
	}
	if len(c.Emails) != 2 || c.Emails[1].Label != "other" {
		t.Fatalf("emails untouched: %+v", c.Emails)
	}
	again, _ := editCardData(out, Draft{Title: ptr("Lead engineer")})
	if strings.Count(again, "\n") != strings.Count(out, "\n") {
		t.Errorf("an edit that changes nothing changes no lines")
	}
}

func TestNewCard(t *testing.T) {
	uid, data, err := newCardData(Draft{First: ptr("Bas"), Last: ptr("Jansen"), Company: ptr("Studio; Amsterdam"),
		Phones: []Labeled{{"work", "+31 20 000"}}, SetPhones: true, Birthday: ptr("--05-01")})
	if err != nil || uid == "" {
		t.Fatal(err)
	}
	c := read(t, data)
	if c.Name != "Bas Jansen" || c.Company != "Studio, Amsterdam" || c.Phones[0].Label != "work" || c.Birthday != "--05-01" || c.UID != uid {
		t.Fatalf("%+v\n%s", c, data)
	}
	if _, _, err := newCardData(Draft{}); err == nil {
		t.Fatal("a contact without a name or company must be refused")
	}
	_, co, _ := newCardData(Draft{Company: ptr("Albert Heijn")})
	if c := read(t, co); c.Name != "Albert Heijn" || !c.IsCompany || c.Initials() != "AH" {
		t.Fatalf("a company card: %+v", c)
	}
}

func TestLabelsReadAlike(t *testing.T) {
	for in, want := range map[string]string{"Mobile": "mobile", "_$!<Mobile>!$_": "mobile", "WORK": "work", "iPhone": "iPhone", "old number": "old number"} {
		if got := cleanLabel(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestOrderAndInitialsOfOddNames(t *testing.T) {
	odd := Contact{First: "AFX", Last: "(Amir)", Name: "AFX (Amir)"}
	if odd.sortKey(true) != "afx (amir)" || odd.Initials() != "AA" {
		t.Fatalf("%q %q", odd.sortKey(true), odd.Initials())
	}
	num := Contact{Name: "+31 6 1234"}
	persian := Contact{First: "علی", Last: "رضایی", Name: "علی رضایی"}
	if bucket(num.sortKey(true)) != 2 || bucket(persian.sortKey(true)) != 1 || bucket("ahmadi") != 0 || num.Initials() != "#" {
		t.Fatal("buckets: Latin, then other scripts, then the rest")
	}
}
