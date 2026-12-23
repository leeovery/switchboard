package claude

import (
	"regexp"
	"slices"
	"strings"
)

// From Anthropic's page on preserved thinking, read on 22 December 2026. Ids are
// without a snapshot's date. Models no subscription can use, or retired before
// the request ledger began, aren't named.
//
// Bound thinking is silently dropped on another account, so an unlisted model is
// taken as bound: keeping a session loses less than moving it without its
// reasoning.
var (
	thinkingFree = []string{
		"claude-fable-5-1", "claude-fable-5",
		"claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5",
		"claude-sonnet-5", "claude-sonnet-4-6", "claude-sonnet-4-5",
		"claude-haiku-4-5",
	}
	thinkingBound = []string{"claude-fable-5-2", "claude-opus-5-6", "claude-sonnet-5-6", "claude-sonnet-5-5", "claude-haiku-5-5"}
)

// A version number is shorter than a date, so claude-opus-5 doesn't take in
// claude-opus-5-6.
var snapshotDate = regexp.MustCompile(`^-[0-9]{8}$`)

func (Provider) ThinkingBound(model string) bool {
	return model != "" && !listsModel(thinkingFree, model)
}

func (Provider) ThinkingKnown(model string) bool {
	return model == "" || listsModel(thinkingFree, model) || listsModel(thinkingBound, model)
}

func listsModel(ids []string, model string) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		rest, ok := strings.CutPrefix(model, id)
		return ok && (rest == "" || snapshotDate.MatchString(rest))
	})
}
