package main

import (
	"encoding/json"
	"strings"
	"time"
)

// PR is an open pull request as `gh pr list --json` gives it.
type PR struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	HeadRefName    string `json:"headRefName"`
	BaseRefName    string `json:"baseRefName"`
	IsDraft        bool   `json:"isDraft"`
	IsCrossRepo    bool   `json:"isCrossRepository"`
	ReviewDecision string `json:"reviewDecision"`
	Checks         []struct {
		Type       string `json:"__typename"`
		Name       string `json:"name"`       // CheckRun
		Context    string `json:"context"`    // StatusContext
		Status     string `json:"status"`     // CheckRun
		Conclusion string `json:"conclusion"` // CheckRun
		State      string `json:"state"`      // StatusContext
	} `json:"statusCheckRollup"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	// For the right-click details only.
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	Additions    int       `json:"additions"`
	Deletions    int       `json:"deletions"`
	ChangedFiles int       `json:"changedFiles"`
	Labels       []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

const prFields = "number,title,url,headRefName,baseRefName,isDraft,isCrossRepository,reviewDecision,statusCheckRollup,author," +
	"createdAt,updatedAt,additions,deletions,changedFiles,labels"

func prArgs(slug string) []string {
	return []string{"pr", "list", "-R", slug, "--state", "open", "--limit", "100", "--json", prFields}
}

func parsePRs(b []byte) ([]PR, error) {
	var prs []PR
	if err := json.Unmarshal(b, &prs); err != nil {
		return nil, err
	}
	return prs, nil
}

// CI is the combined state of a PR's checks.
type CI int

const (
	CINone CI = iota
	CIPass
	CIPending
	CIFail
)

func (p PR) CI() CI {
	fail, pending, any := false, false, false
	for _, c := range p.Checks {
		any = true
		switch strings.ToUpper(c.Type) {
		case "STATUSCONTEXT":
			switch strings.ToUpper(c.State) {
			case "FAILURE", "ERROR":
				fail = true
			case "PENDING", "EXPECTED":
				pending = true
			}
		default: // CheckRun
			if strings.ToUpper(c.Status) != "COMPLETED" {
				pending = true
				continue
			}
			switch strings.ToUpper(c.Conclusion) {
			case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
				fail = true
			}
		}
	}
	switch {
	case fail:
		return CIFail
	case pending:
		return CIPending
	case any:
		return CIPass
	}
	return CINone
}

// Review is the review state in words, "" when none is asked for.
func (p PR) Review() string {
	switch p.ReviewDecision {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes requested"
	case "REVIEW_REQUIRED":
		return "review required"
	}
	return ""
}

// prsByBranch maps each branch with an open PR from this repo to its PRs.
// A PR from a fork names a branch that is not ours, so it gets no badge.
func prsByBranch(prs []PR) map[string][]PR {
	m := map[string][]PR{}
	for _, p := range prs {
		if !p.IsCrossRepo {
			m[p.HeadRefName] = append(m[p.HeadRefName], p)
		}
	}
	return m
}

// rowPRs are the PRs whose head branch is one of this row's refs, each once.
func rowPRs(refs []Ref, by map[string][]PR) []PR {
	var out []PR
	seen := map[int]bool{}
	for _, r := range refs {
		if r.Kind == RefTag || r.Kind == RefDetached {
			continue
		}
		for _, p := range by[r.Branch()] {
			if !seen[p.Number] {
				seen[p.Number] = true
				out = append(out, p)
			}
		}
	}
	return out
}
