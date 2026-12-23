package claude

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

// Sent on every request to the messages API; the id survives --resume.
const SessionHeader = "X-Claude-Code-Session-Id"

const messagesPath = "/v1/messages"

// These leave nothing behind on the account. The rest of the messages API, such
// as batches, names things that belong to the account that made them.
var routablePaths = []string{messagesPath, messagesPath + "/count_tokens"}

type Provider struct{}

// Every other path keeps the client's own token, as the identity-bound ones, such
// as /v1/code/..., file uploads and batches, must.
func (Provider) Routable(path string) bool {
	return slices.Contains(routablePaths, path)
}

// Counting tokens spends nothing, so its success says nothing of the limits.
func (Provider) Spends(path string) bool {
	return path == messagesPath
}

func (Provider) Session(h http.Header) string {
	return h.Get(SessionHeader)
}

const betaHeader = "Anthropic-Beta"

func (Provider) Betas(h http.Header) []string {
	var betas []string
	for _, listed := range h.Values(betaHeader) {
		for beta := range strings.SplitSeq(listed, ",") {
			if beta = strings.TrimSpace(beta); beta != "" {
				betas = append(betas, beta)
			}
		}
	}
	return betas
}

// What Claude Code's quota check asks, in its one message.
const quotaCheck = "quota"

// check is Claude Code's quota check, sent as it starts: one message, "quota",
// for one token. The body can run to megabytes, so only a one-token request is
// read twice.
func (Provider) Asks(body []byte) (model string, check bool, shape ledger.Shape) {
	var req asked
	if !readAsked(body, &req) {
		return "", false, ledger.Shape{}
	}
	check = req.MaxTokens.given && req.MaxTokens.read == 1 && asksOnly(body, quotaCheck)
	return req.Model, check, req.shape(len(body))
}

func asksOnly(body []byte, text string) bool {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.Messages) != 1 {
		return false
	}
	content := req.Messages[0].Content
	var asked string
	if json.Unmarshal(content, &asked) == nil {
		return asked == text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	return json.Unmarshal(content, &blocks) == nil && len(blocks) == 1 && blocks[0].Type == "text" && blocks[0].Text == text
}

func (Provider) Family(model string) string {
	return ledger.FamilyOf(model)
}

func (Provider) Usage(h http.Header) quota.Usage {
	return ParseUsage(h)
}

// Judges by the text alone, for a state file from an older router.
func (Provider) RefusedReadIn(text string) quota.ReadRefusal {
	return refusedReadIn(text)
}

func (Provider) ErrorMessage(body io.Reader, token string) string {
	return errorMessage(body, token)
}
