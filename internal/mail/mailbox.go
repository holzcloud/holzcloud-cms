// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package mail

import (
	"strings"
	"unicode"
)

// Both outboxes bound how much one mailbox is sent: this one for the receipts
// of a form, internal/outbox for the confirmations of an order. What counts as
// the same mailbox is decided here, once.

// SameMailbox reports whether two spellings of an address name one mailbox, for
// counting. Letter case does not matter, and neither does what mailboxKey
// takes away.
func SameMailbox(a, b string) bool {
	return strings.EqualFold(mailboxKey(a), mailboxKey(b))
}

// mailboxKey is an address without what only varies the spelling of its
// mailbox: a "+tag" in the local part, a dot ending the domain and characters
// that cannot be seen. Letter case is left to the comparison. It is for counting
// alone; the mail goes to the address as typed.
func mailboxKey(address string) string {
	address = strings.Map(func(r rune) rune {
		if Unseen(r) {
			return -1
		}
		return r
	}, address)
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return address
	}
	local, domain := address[:at], address[at+1:]
	// A "+" at the very start is the local part itself, not a tag to it.
	if plus := strings.IndexByte(local, '+'); plus > 0 {
		local = local[:plus]
	}
	return local + "@" + strings.TrimRight(domain, ".")
}

// Unseen reports whether r is a character that cannot be seen in an address: a
// control, format or space character, or one that a mail server may drop from a
// domain. With one of them a mailbox gets a second spelling.
func Unseen(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Z,
		unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}
