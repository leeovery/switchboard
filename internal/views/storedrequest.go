package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// storedRequest is the stored form of a request, keys short and zeros left out. What a held request
// derives, and its price, aren't stored: the store prices it at its own day.
type storedRequest struct {
	storedFlight
	Dir      string        `json:"d,omitempty"`
	Project  string        `json:"pj,omitempty"`
	Name     string        `json:"nm,omitempty"`
	Model    string        `json:"m,omitempty"`
	Account  string        `json:"ac,omitempty"`
	Reason   string        `json:"rs,omitempty"`
	From     string        `json:"f,omitempty"`
	Class    string        `json:"c,omitempty"`
	AgentID  string        `json:"ag,omitempty"`
	Geo      string        `json:"g,omitempty"`
	Prompt   string        `json:"p,omitempty"`
	Stop     string        `json:"st,omitempty"`
	Tools    []string      `json:"tl,omitempty"`
	Upstream bool          `json:"u,omitzero"`
	Tried    []storedTried `json:"t,omitzero"`
	Spend    ledger.Spend  `json:"sp,omitzero"`
}

type storedTried struct {
	Account string `json:"a,omitempty"`
	Why     string `json:"w,omitempty"`
}

type storedFlight struct {
	Request string        `json:"r,omitempty"`
	At      storedInstant `json:"a,omitzero"`
	End     storedInstant `json:"e,omitzero"`
}

// Seconds since the epoch and the nanoseconds after, exact in any year.
type storedInstant struct {
	Sec  int64 `json:"s,omitzero"`
	Nsec int32 `json:"n,omitzero"`
}

func (r *heldRequest) stored() storedRequest {
	d := r.decoded()
	return d.stored()
}

func (r *heldRequest) decoded() decodedRequest {
	return decodedRequest{
		flight: r.flight, dir: r.dir.Value(), project: r.project.Value(), name: r.name.Value(), model: r.model.Value(), account: r.account.Value(), reason: r.reason.Value(), from: r.from.Value(),
		class: r.class.Value(), agentID: r.agentID.Value(), geo: r.geo.Value(), prompt: r.prompt.Value(), stop: r.stop.Value(),
		tools: slices.Collect(r.calls()), upstream: r.upstream, tried: r.tried, spend: r.spend,
	}
}

func (s *storedRequest) restored() heldRequest {
	return newHeldRequest(s.decoded())
}

func (d *decodedRequest) stored() storedRequest {
	return storedRequest{
		storedFlight: d.flight.stored(), Dir: d.dir, Project: d.project, Name: d.name, Model: d.model, Account: d.account, Reason: d.reason, From: d.from, Class: d.class,
		AgentID: d.agentID, Geo: d.geo, Prompt: d.prompt, Stop: d.stop, Tools: d.tools, Upstream: d.upstream, Tried: storedTriedOf(d.tried),
		Spend: d.spend,
	}
}

func (s *storedRequest) decoded() decodedRequest {
	return decodedRequest{
		flight: s.flight(), dir: s.Dir, project: s.Project, name: s.Name, model: s.Model, account: s.Account, reason: s.Reason, from: s.From, class: s.Class, agentID: s.AgentID,
		geo: s.Geo, prompt: s.Prompt, stop: s.Stop, tools: s.Tools, upstream: s.Upstream, tried: triedOf(s.Tried), spend: s.Spend,
	}
}

func storedTriedOf(tried []ledger.Tried) []storedTried {
	return eachAs(tried, func(t ledger.Tried) storedTried { return storedTried(t) })
}

// An empty list, which a digest an earlier release wrote may hold, restores as nil.
func triedOf(stored []storedTried) []ledger.Tried {
	return eachAs(stored, func(t storedTried) ledger.Tried { return ledger.Tried(t) })
}

func eachAs[T, U any](items []T, as func(T) U) []U {
	if len(items) == 0 {
		return nil
	}
	each := make([]U, len(items))
	for i, item := range items {
		each[i] = as(item)
	}
	return each
}

func (f flight) stored() storedFlight {
	return storedFlight{Request: f.request, At: f.at.stored(), End: f.end.stored()}
}

func (s storedFlight) flight() flight {
	return flight{request: s.Request, at: s.At.instant(), end: s.End.instant()}
}

func (i instant) stored() storedInstant {
	return storedInstant{Sec: i.sec, Nsec: i.nsec}
}

func (s storedInstant) instant() instant {
	return instant{sec: s.Sec, nsec: s.Nsec}
}
