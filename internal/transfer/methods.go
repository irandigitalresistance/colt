package transfer

import (
	"context"
	"strings"

	"github.com/irandigitalresistance/colt/internal/methodtest"
	"github.com/irandigitalresistance/colt/methods"
)

// TestAllMethods preserves Check's authentication, protocol checks and journal.
func (c *Client) TestAllMethods(ctx context.Context, experiment string) (methodtest.Report, error) {
	report := methodtest.NewReport()
	checks, err := c.Check(ctx, experiment)
	if err != nil {
		return report, err
	}
	for _, check := range checks {
		method, _ := methods.ByID(check.Method)
		outcome := check.Outcome
		if outcome == "unsupported" {
			outcome = "skipped"
		}
		report.Add(methodtest.Result{
			Method: method.Protocol, Outcome: outcome, Millis: check.Millis,
			Detail: strings.ReplaceAll(check.Category, "-", " "),
		})
	}
	return report, nil
}
