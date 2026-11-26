package decide

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

// Jev asks TypeSafe AI's Jev through the TypeSafeAI connector. Jev returns
// probabilities, not text, so every explanation Omnidelta shows is the
// evidence it assembled, never generated prose.
type Jev struct {
	GW      *gateway.Client
	Model   string        // "jev-latest" when empty; the answer names the resolved version
	ModelOf func() string // the model as the settings name it now; Model when nil
}

const jevProvider = "typesafe"

func (j *Jev) Name() string { return "jev" }

type jevQuestion struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     any                    `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevAnswer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul"`
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"`
}

type jevResponse struct {
	Model   string               `json:"model"`
	Answers map[string]jevAnswer `json:"answers"`
}

// ask sends one request, retrying rate limits (429) and overload (529) with
// exponential backoff.
func (j *Jev) ask(ctx context.Context, req jevRequest) (jevResponse, error) {
	if req.Model == "" && j.ModelOf != nil {
		req.Model = j.ModelOf()
	}
	if req.Model == "" {
		req.Model = j.Model
	}
	if req.Model == "" {
		req.Model = "jev-latest"
	}
	var resp jevResponse
	var err error
	for attempt := range 4 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return resp, err
			case <-time.After(time.Duration(1<<attempt) * jevBackoff):
			}
		}
		actx, cancel := context.WithTimeout(ctx, 60*time.Second)
		err = j.GW.JSON(actx, jevProvider, http.MethodPost, "/v1/systemone", req, &resp)
		cancel()
		var se *gateway.StatusError
		if err == nil || !errors.As(err, &se) || (se.Status != http.StatusTooManyRequests && se.Status != 529 && se.Status < 500) {
			break
		}
	}
	if err != nil {
		return resp, fmt.Errorf("jev: %w", err)
	}
	return resp, nil
}

// jevBackoff is the base wait between retries.
var jevBackoff = 500 * time.Millisecond

// Verdict asks Jev's choice question. The card's confidence is the top
// probability, which is what the threshold is set on.
func (j *Jev) Verdict(ctx context.Context, c Case) (Choice, error) {
	resp, err := j.ask(ctx, jevRequest{State: c, Questions: map[string]jevQuestion{
		"verdict": {Type: "choice", Instructions: verdictInstructions, Criteria: verdictCriteria},
	}})
	if err != nil {
		return Choice{}, err
	}
	a, ok := resp.Answers["verdict"]
	if !ok || a.Choice == "" {
		return Choice{}, fmt.Errorf("jev: no verdict")
	}
	return Choice{Answer: a.Choice, P: a.Probabilities[a.Choice], Probabilities: a.Probabilities, Model: resp.Model}, nil
}

// reachBatch is how many advisories one request asks about.
const reachBatch = 10

// Reachability asks one choice question per advisory, ten to a request.
func (j *Jev) Reachability(ctx context.Context, c ReachCase) (map[string]Choice, error) {
	keys := make([]string, 0, len(c.Advisories))
	for k := range c.Advisories {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]Choice{}
	for start := 0; start < len(keys); start += reachBatch {
		part := keys[start:min(start+reachBatch, len(keys))]
		state := ReachCase{Dependency: c.Dependency, InUse: c.InUse, Advisories: map[string]CaseAdvisory{}}
		questions := map[string]jevQuestion{}
		for _, k := range part {
			state.Advisories[k] = c.Advisories[k]
			questions[k] = jevQuestion{Type: "choice", Instructions: reachQuestion(k), Criteria: reachCriteria}
		}
		resp, err := j.ask(ctx, jevRequest{State: state, Questions: questions})
		if err != nil {
			return nil, err
		}
		for _, k := range part {
			a, ok := resp.Answers[k]
			if !ok || a.Choice == "" {
				return nil, fmt.Errorf("jev: no reachability answer for %s", c.Advisories[k].ID)
			}
			out[k] = Choice{Answer: a.Choice, P: a.Probabilities[a.Choice], Probabilities: a.Probabilities, Model: resp.Model}
		}
	}
	return out, nil
}

// touchBatch is how many changes one request asks about.
const touchBatch = 10

// Touches asks one choice question per change, ten to a request: which of
// the pieces found for it, or none.
func (j *Jev) Touches(ctx context.Context, c TouchCase) (map[string]Choice, error) {
	keys := make([]string, 0, len(c.Changes))
	for k := range c.Changes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]Choice{}
	for start := 0; start < len(keys); start += touchBatch {
		part := keys[start:min(start+touchBatch, len(keys))]
		state := TouchCase{Changes: map[string]CaseTouch{}}
		questions := map[string]jevQuestion{}
		for _, k := range part {
			state.Changes[k] = c.Changes[k]
			questions[k] = jevQuestion{Type: "choice", Instructions: touchQuestion(k), Criteria: touchCriteria(k, c.Changes[k])}
		}
		resp, err := j.ask(ctx, jevRequest{State: state, Questions: questions})
		if err != nil {
			return nil, err
		}
		for _, k := range part {
			a, ok := resp.Answers[k]
			if !ok || a.Choice == "" {
				return nil, fmt.Errorf("jev: no answer on the code found for %q", c.Changes[k].Change.Title)
			}
			out[k] = Choice{Answer: a.Choice, P: a.Probabilities[a.Choice], Probabilities: a.Probabilities, Model: resp.Model}
		}
	}
	return out, nil
}

func (j *Jev) OfficialSources(ctx context.Context, dep Dependency, cands []Candidate) (map[string]Answer, error) {
	cands = candidateIDs(cands)
	state := struct {
		Dependency Dependency           `json:"dependency"`
		Candidates map[string]Candidate `json:"candidates"`
	}{Dependency: dep, Candidates: map[string]Candidate{}}
	questions := map[string]jevQuestion{}
	for _, c := range cands {
		state.Candidates[c.ID] = c
		questions[c.ID] = jevQuestion{Type: "noul", Instructions: officialQuestion(c.ID)}
	}
	resp, err := j.ask(ctx, jevRequest{State: state, Questions: questions})
	if err != nil {
		return nil, err
	}
	out := map[string]Answer{}
	for _, c := range cands {
		a, ok := resp.Answers[c.ID]
		if !ok || a.Noul == nil {
			return nil, fmt.Errorf("jev: no answer for %s (%s)", c.ID, c.URL)
		}
		out[c.ID] = Answer{P: *a.Noul, Model: resp.Model}
	}
	return out, nil
}
