package protocol

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func IsMailbox(target string) bool {
	return strings.HasPrefix(target, "@") && len(target) > 1
}

func (session Session) IsOn(work string) bool {
	return containsWholeWord(strings.ToLower(session.Branch), strings.ToLower(work))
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
		if session.ID != message.From.Session && session.IsOn(message.Target) {
			candidates = append(candidates, session)
		}
	}
	if len(candidates) == 0 {
		return Session{}, false
	}
	return slices.MaxFunc(candidates, func(first, second Session) int {
		firstIsHere, secondIsHere := first.Repository == message.Repository, second.Repository == message.Repository
		if firstIsHere != secondIsHere {
			if firstIsHere {
				return 1
			}
			return -1
		}
		return first.LastActive.Compare(second.LastActive)
	}), true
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
