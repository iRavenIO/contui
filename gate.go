package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gitlab.com/koushamad/tuikit/approve"
)

// A change to the contacts for a Claude Code agent (add, edit, delete) goes
// only with Kousha's yes to that exact change, given in susu's window
// (tuikit/approve). Kousha's own shell and window change freely.

// changeFromAgent: this contui runs for a Claude Code agent (replaced in
// the tests, which Claude Code may run).
var changeFromAgent = func() bool { return approve.FromAgent(os.Getpid()) }

// gate refuses a change the agent has no yes for; the error carries the
// question to put to Kousha.
func gate(act approve.Action) error {
	if !changeFromAgent() || approve.TakeAction(act) {
		return nil
	}
	return fmt.Errorf("not done: Kousha has not said yes to this (susu askme --yesno %q)", act.Question())
}

// draftDigest stands for every field of a draft, so a yes fits only that
// change.
func draftDigest(d Draft, more ...string) string {
	val := func(p *string) string {
		if p == nil {
			return "\x00unset"
		}
		return *p
	}
	parts := []string{val(d.First), val(d.Last), val(d.Company), val(d.Title), val(d.Notes), val(d.Birthday), val(d.Nickname),
		strconv.FormatBool(d.SetPhones), strconv.FormatBool(d.SetEmails), strconv.FormatBool(d.SetAddresses)}
	for _, l := range append(append([]Labeled{}, d.Phones...), d.Emails...) {
		parts = append(parts, l.Label+"="+l.Value)
	}
	for _, ad := range d.Addresses {
		parts = append(parts, fmt.Sprintf("%+v", ad))
	}
	return approve.Digest(append(parts, more...)...)
}

func addAction(d Draft, name, where, book string) approve.Action {
	return approve.Action{Kind: approve.KindConAdd,
		Summary: fmt.Sprintf("Add contact '%s' to %s", approve.Plain(name), approve.Plain(where)),
		Keys:    []string{"contact=" + draftDigest(d, book)}}
}

func editAction(c Contact, d Draft) approve.Action {
	what := "'" + approve.Plain(c.Name) + "'"
	var fields []string
	for _, f := range []struct {
		name string
		set  bool
	}{{"name", d.First != nil || d.Last != nil}, {"company", d.Company != nil}, {"title", d.Title != nil},
		{"birthday", d.Birthday != nil}, {"note", d.Notes != nil}, {"nickname", d.Nickname != nil},
		{"phones", d.SetPhones}, {"emails", d.SetEmails}, {"addresses", d.SetAddresses}} {
		if f.set {
			fields = append(fields, f.name)
		}
	}
	if len(fields) > 0 {
		what += ": " + strings.Join(fields, ", ")
	}
	return approve.Action{Kind: approve.KindConEdit, Summary: "Change contact " + what,
		Keys: []string{"contact=" + strings.ToLower(c.ID), "to=" + draftDigest(d)}}
}

func deleteAction(c Contact) approve.Action {
	return approve.Action{Kind: approve.KindConDelete, Summary: "Delete contact '" + approve.Plain(c.Name) + "'",
		Keys: []string{"contact=" + strings.ToLower(c.ID)}}
}
