package protocol

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const mentionLimit = 20

type PullRequest struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
}

type Document struct {
	File string `json:"file"`
}

type Mentions struct {
	PullRequests []PullRequest `json:"pull_requests,omitempty"`
	Documents    []Document    `json:"documents,omitempty"`
}

var (
	pullRequestPattern = regexp.MustCompile(`github\.com/([A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+)/pull/(\d+)`)
	documentPattern    = regexp.MustCompile(`\.apl/([A-Za-z0-9_-]+/(?:[A-Za-z0-9_-][A-Za-z0-9._-]*/)*[A-Za-z0-9._-]+\.md)`)
)

func MentionsIn(text string) Mentions {
	var mentions Mentions
	for _, match := range pullRequestPattern.FindAllStringSubmatch(text, -1) {
		if number, err := strconv.Atoi(match[2]); err == nil {
			mentions.PullRequests = append(mentions.PullRequests, PullRequest{Repository: match[1], Number: number})
		}
	}
	for _, match := range documentPattern.FindAllStringSubmatch(text, -1) {
		mentions.Documents = append(mentions.Documents, Document{File: match[1]})
	}
	slices.Reverse(mentions.PullRequests)
	slices.Reverse(mentions.Documents)
	return mentions
}

func (mentions Mentions) After(earlier Mentions) Mentions {
	return Mentions{
		PullRequests: latest(mentions.PullRequests, earlier.PullRequests),
		Documents:    latest(mentions.Documents, earlier.Documents),
	}
}

func latest[Mention comparable](newer, older []Mention) []Mention {
	var kept []Mention
	for _, mention := range slices.Concat(newer, older) {
		if len(kept) < mentionLimit && !slices.Contains(kept, mention) {
			kept = append(kept, mention)
		}
	}
	return kept
}

func (mentions Mentions) name(work string) bool {
	if named := MentionsIn(work); len(named.PullRequests) > 0 {
		return slices.Contains(mentions.PullRequests, named.PullRequests[0])
	}
	return slices.ContainsFunc(mentions.PullRequests, func(pullRequest PullRequest) bool {
		return strings.EqualFold(fmt.Sprintf("%s#%d", pullRequest.Repository, pullRequest.Number), work)
	}) || slices.ContainsFunc(mentions.Documents, func(document Document) bool {
		file, wanted := strings.ToLower(document.File), strings.ToLower(work)
		if _, inside, found := strings.Cut(wanted, ".apl/"); found {
			wanted = inside
		}
		return file == wanted || strings.TrimSuffix(file, ".md") == wanted || containsWholeWord(path.Base(file), wanted)
	})
}
