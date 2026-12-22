package claude

import (
	"slices"
	"strings"
)

// thinkingBound are the models whose thinking works only in the account that
// produced it, or one linked to it, each named by how its ids start, which
// its snapshots share. A request on another account has the thinking dropped
// before the model sees it, silently, and succeeds without that reasoning.
// They're those Anthropic lists, as read on 22 December 2026, but Claude Mythos
// 5.2, which no subscription can use; Claude Opus 5.5's and Claude Fable 5.1's
// thinking isn't bound.
var thinkingBound = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-sonnet-5-5", "claude-fable-5-2", "claude-haiku-5-5"}

// ThinkingBound reports whether the thinking model produces is bound to the
// account that produced it, so a conversation on it moved to another account
// carries on without its earlier reasoning.
func (Provider) ThinkingBound(model string) bool {
	return slices.ContainsFunc(thinkingBound, func(prefix string) bool { return strings.HasPrefix(model, prefix) })
}
