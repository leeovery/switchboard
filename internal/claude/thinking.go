package claude

import (
	"regexp"
	"slices"
	"strings"
)

// thinkingFree are the models whose thinking works in any account, and
// thinkingBound those whose thinking works only in the account that produced
// it, or one linked to it: each named by its id without a snapshot's date.
// They're as Anthropic's page on preserved thinking lists the bound, read on
// 22 December 2026. Neither names a model no subscription can use, as the
// Mythos models, or one retired before the request ledger began.
//
// A request on another account has bound thinking dropped, silently, so a
// model in neither is taken as bound: a session kept where it is loses less
// than one moved without its reasoning.
var (
	thinkingFree = []string{
		"claude-fable-5-1", "claude-fable-5",
		"claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5",
		"claude-sonnet-5", "claude-sonnet-4-6", "claude-sonnet-4-5",
		"claude-haiku-4-5",
	}
	thinkingBound = []string{"claude-fable-5-2", "claude-opus-5-6", "claude-sonnet-5-6", "claude-sonnet-5-5", "claude-haiku-5-5"}
)

// snapshotDate is what a snapshot's id adds to its model's. A version's
// number is shorter, so claude-opus-5 doesn't take in claude-opus-5-6.
var snapshotDate = regexp.MustCompile(`^-[0-9]{8}$`)

// ThinkingBound reports whether the thinking model produces is bound to the
// account that produced it, so a conversation on it moved to another account
// carries on without its earlier reasoning. A model switchboard doesn't know
// is taken as bound, and a request that names none isn't.
func (Provider) ThinkingBound(model string) bool {
	return model != "" && !listsModel(thinkingFree, model)
}

// ThinkingKnown reports whether ThinkingBound knows model, rather than takes
// it as bound for want of knowing. A request that names none leaves nothing
// to know.
func (Provider) ThinkingKnown(model string) bool {
	return model == "" || listsModel(thinkingFree, model) || listsModel(thinkingBound, model)
}

// listsModel reports whether model is one of ids, or a snapshot of one.
func listsModel(ids []string, model string) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		rest, ok := strings.CutPrefix(model, id)
		return ok && (rest == "" || snapshotDate.MatchString(rest))
	})
}
