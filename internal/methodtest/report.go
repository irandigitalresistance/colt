// Package methodtest diagnoses a COLT profile without changing device routes.
package methodtest

import (
	"fmt"
	"strings"
	"time"
)

// A payload is checked independently of the connection's outer transport.
type Payload struct {
	Network string `json:"network"`
	Outcome string `json:"outcome"`
	Millis  int64  `json:"elapsed_ms"`
}

type Result struct {
	Method   string    `json:"method"`
	Outcome  string    `json:"outcome"`
	Millis   int64     `json:"elapsed_ms"`
	Detail   string    `json:"detail,omitempty"`
	Payloads []Payload `json:"payloads,omitempty"`
}

// Only fixed labels and sanitized descriptions belong in a shareable report.
type Report struct {
	Started time.Time `json:"started_utc"`
	Passed  int       `json:"passed"`
	Failed  int       `json:"failed"`
	Skipped int       `json:"skipped"`
	Results []Result  `json:"results"`
}

func NewReport() Report {
	return Report{Started: time.Now().UTC()}
}

func (r *Report) Add(result Result) {
	switch result.Outcome {
	case "passed":
		r.Passed++
	case "skipped":
		r.Skipped++
	default:
		r.Failed++
	}
	r.Results = append(r.Results, result)
}

func (r *Report) record(label string, start time.Time, failure string) {
	outcome := "passed"
	if failure != "" {
		outcome = "failed"
	}
	r.Add(Result{Method: label, Outcome: outcome, Millis: time.Since(start).Milliseconds(), Detail: failure})
}

func (r *Report) skip(label, detail string) {
	r.Add(Result{Method: label, Outcome: "skipped", Detail: detail})
}

func (r Report) Text() string {
	var out strings.Builder
	fmt.Fprintf(&out, "%d passed · %d failed · %d skipped\n", r.Passed, r.Failed, r.Skipped)
	for _, result := range r.Results {
		fmt.Fprintf(&out, "\n%s  ·  %s", result.Method, result.Outcome)
		if result.Outcome != "skipped" {
			fmt.Fprintf(&out, "  ·  %d ms", result.Millis)
		}
		if result.Detail != "" {
			fmt.Fprintf(&out, "\n%s", result.Detail)
		}
	}
	return out.String()
}
