package router

import (
	"context"
	"testing"
)

func TestReviewLevel(t *testing.T) {
	low := Decision{Route: "strong", TaskType: "bugfix", Risk: "low"}
	cases := []struct {
		name string
		d    Decision
		in   ReviewInput
		want string
	}{
		{"no changes", low, ReviewInput{DiffKnown: true}, ReviewSkip},
		{"one-line fix", low, ReviewInput{DiffKnown: true, DiffLines: 2, ChangedFiles: []string{"src/cart.js"}}, ReviewSkip},
		{"docs only, large", low, ReviewInput{DiffKnown: true, DiffLines: 250, ChangedFiles: []string{"README.md", "docs/ROLES.md"}}, ReviewSkip},
		{"ordinary change", low, ReviewInput{DiffKnown: true, DiffLines: 60, ChangedFiles: []string{"a.go", "a_test.go"}}, ReviewLight},
		{"tiny but three files", low, ReviewInput{DiffKnown: true, DiffLines: 6, ChangedFiles: []string{"a.go", "b.go", "c.go"}}, ReviewLight},
		{"dependency bump", low, ReviewInput{DiffKnown: true, DiffLines: 2, ChangedFiles: []string{"package.json"}}, ReviewLight},
		{"large diff", low, ReviewInput{DiffKnown: true, DiffLines: 420, ChangedFiles: []string{"a.go"}}, ReviewStrong},
		{"many files", low, ReviewInput{DiffKnown: true, DiffLines: 90, ChangedFiles: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}}, ReviewStrong},
		{"sensitive path", low, ReviewInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{"server/auth.js"}}, ReviewStrong},
		{"workflow", low, ReviewInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{".github/workflows/ci.yml"}}, ReviewStrong},
		{"author is not auth", low, ReviewInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{"src/author.js"}}, ReviewSkip},
		{"deployer role doc is not a deploy config", low, ReviewInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{"internal/roles/defs/deployer.md"}}, ReviewSkip},
		{"high risk tiny", Decision{TaskType: "security", Risk: "high", HardGate: true}, ReviewInput{DiffKnown: true, DiffLines: 1, ChangedFiles: []string{"x.go"}}, ReviewStrong},
		{"medium risk mid size", Decision{TaskType: "implementation", Risk: "medium"}, ReviewInput{DiffKnown: true, DiffLines: 150, ChangedFiles: []string{"x.go"}}, ReviewStrong},
		{"medium risk trivial", Decision{TaskType: "implementation", Risk: "medium"}, ReviewInput{DiffKnown: true, DiffLines: 3, ChangedFiles: []string{"x.go"}}, ReviewLight},
		{"unknown diff low risk", low, ReviewInput{}, ReviewLight},
		{"unknown diff medium risk is not decided yet", Decision{Risk: "medium"}, ReviewInput{}, ReviewLight},
		{"unknown diff tier S", Decision{Risk: "low", Tier: TierS}, ReviewInput{}, ReviewSkip},
		{"unknown diff sensitive", Decision{Risk: "medium", Tier: TierM, Sensitive: "скидк"}, ReviewInput{}, ReviewStrong},
		{"sensitive tiny diff", Decision{Risk: "medium", Tier: TierM, Sensitive: "password"}, ReviewInput{DiffKnown: true, DiffLines: 1, ChangedFiles: []string{"x.go"}}, ReviewStrong},
		{"discovery gate alone does not raise review", Decision{Route: "strong", Risk: "low", HardGate: true, DiscoveryRequired: true, Tier: TierS}, ReviewInput{}, ReviewSkip},
		{"docs-only diff beats a sensitive task text", Decision{Risk: "medium", Sensitive: "login", RequireStrongReview: true, Tier: TierM}, ReviewInput{DiffKnown: true, DiffLines: 10, ChangedFiles: []string{"docs/login.md"}}, ReviewSkip},
		{"tier S with a strong-review requirement is not skipped", Decision{Route: "local-verify", Risk: "low", RequireStrongReview: true, Tier: TierS}, ReviewInput{}, ReviewLight},
	}
	for _, c := range cases {
		got, reason := ReviewLevel(c.d, c.in)
		if got != c.want {
			t.Errorf("%s: review = %s (%s), want %s", c.name, got, reason, c.want)
		}
		if reason == "" {
			t.Errorf("%s: empty reason", c.name)
		}
	}
}

func TestDecideAlwaysSetsReview(t *testing.T) {
	d, err := (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "fix typo in cart total", DiffKnown: true, DiffLines: 1, ChangedFiles: []string{"src/cart.js"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Route != "strong" || d.Review != ReviewSkip {
		t.Fatalf("decision = %#v", d)
	}
	d, _ = (Router{DisableLocal: true}).Decide(context.Background(), Request{Task: "rotate JWT secret handling in auth middleware"})
	if d.Review != ReviewStrong {
		t.Fatalf("security task review = %s", d.Review)
	}
}
