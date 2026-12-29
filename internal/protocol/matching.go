package protocol

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func IsMailbox(target string) bool {
	return strings.HasPrefix(target, "@") && len(target) > 1
}

func (session Session) isOnBranch(work string) bool {
	return containsWholeWord(strings.ToLower(session.Branch), strings.ToLower(work))
}

func (session Session) claims(work string) bool {
	return slices.ContainsFunc(session.Claims, func(claim Claim) bool {
		return containsWholeWord(strings.ToLower(claim.Branch), strings.ToLower(work))
	})
}

func (message Message) Recipient(sessions []Session) (Session, bool) {
	if IsMailbox(message.Target) {
		return Session{}, false
	}
	var candidates []Session
	for _, session := range sessions {
		if session.ID == message.Target {
			return session, true
		}
		if session.ID != message.From.Session && (session.claims(message.Target) || session.isOnBranch(message.Target) || session.name(message.Target)) {
			candidates = append(candidates, session)
		}
	}
	if len(candidates) == 0 {
		return Session{}, false
	}
	return slices.MaxFunc(candidates, func(first, second Session) int {
		return cmp.Or(
			prefer(first.claims(message.Target), second.claims(message.Target)),
			prefer(first.isOnBranch(message.Target), second.isOnBranch(message.Target)),
			prefer(first.DeviceID == "", second.DeviceID == ""),
			prefer(first.Repository == message.Repository, second.Repository == message.Repository),
			first.LastActive.Compare(second.LastActive),
		)
	}), true
}

func prefer(first, second bool) int {
	switch {
	case first == second:
		return 0
	case first:
		return 1
	}
	return -1
}

func containsWholeWord(text, word string) bool {
	if word == "" {
		return false
	}
	for from := 0; ; {
		found := strings.Index(text[from:], word)
		if found < 0 {
			return false
		}
		start, end := from+found, from+found+len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if !partOfWord(before) && !partOfWord(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
}

func partOfWord(character rune) bool {
	return character != utf8.RuneError && (unicode.IsLetter(character) || unicode.IsDigit(character))
}
