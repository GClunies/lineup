package route

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

var both = []string{"crexi/backend", "crexi/data"}

// choose runs Choose on the clues, with a judge that answers verdict and
// counts its calls.
func choose(t *testing.T, cands []string, project string, c Clues, verdict string) (string, Step, int) {
	t.Helper()
	asked := 0
	key, step, err := Choose(context.Background(), Inputs{
		Candidates: cands, Project: project,
		Clues: func(context.Context) (Clues, error) { return c, nil },
		Judge: func(_ context.Context, got Clues, cs []string) string {
			asked++
			if got.Title != c.Title || !slices.Equal(cs, cands) {
				t.Errorf("the judge got %+v %v", got, cs)
			}
			return verdict
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return key, step, asked
}

func TestEachStepPicksTheRepo(t *testing.T) {
	for _, c := range []struct {
		name    string
		cands   []string
		project string
		clues   Clues
		verdict string
		key     string
		step    Step
	}{
		{"one candidate", []string{"crexi/data"}, "", Clues{}, "crexi/backend", "crexi/data", One},
		{"a Repo line", both, "", Clues{Description: "Fix the load.\n\nRepo: crexi/data\n"}, "", "crexi/data", Named},
		{"a Repo line in backticks and another case", both, "", Clues{Description: "repo: `Crexi/Data`"}, "", "crexi/data", Named},
		{"a repo label by name", both, "", Clues{Labels: []string{"bug", "repo:data"}}, "", "crexi/data", Named},
		{"a repo label by key", both, "", Clues{Labels: []string{"Repo: crexi/backend"}}, "", "crexi/backend", Named},
		{"the Project's Repo", both, "crexi/backend", Clues{}, "", "crexi/backend", Project},
		{"the name beats the Project", both, "crexi/backend", Clues{Description: "Repo: crexi/data"}, "", "crexi/data", Named},
		{"a link in the description", both, "", Clues{Description: "See https://github.com/crexi/data/blob/main/models/x.sql"}, "", "crexi/data", Linked},
		{"an attached PR", both, "", Clues{Links: []string{"https://github.com/crexi/backend/pull/12"}}, "", "crexi/backend", Linked},
		{"a link to a Repo that is no candidate", both, "", Clues{Description: "https://github.com/crexi/web/pull/3"}, "crexi/data", "crexi/data", Content},
		{"the model's pick", both, "", Clues{Title: "Add a dbt model"}, "crexi/data", "crexi/data", Content},
		{"the model is not sure", both, "", Clues{Title: "Tidy up"}, "unsure", "", ""},
		{"the model names no candidate", both, "", Clues{Title: "Tidy up"}, "crexi/web", "", ""},
		{"the model fails", both, "", Clues{Title: "Tidy up"}, "", "", ""},
		{"links to two candidates", both, "", Clues{Description: "https://github.com/crexi/data/pull/1 https://github.com/crexi/backend/pull/2"}, "", "", ""},
		{"Repo lines that name two candidates", both, "", Clues{Description: "Repo: crexi/data\nRepo: crexi/backend"}, "crexi/data", "crexi/data", Content},
		{"Repo lines that name two Repos in no list", both, "", Clues{Description: "Repo: acme/site\nRepo: acme/app"}, "crexi/data", "crexi/data", Content},
	} {
		t.Run(c.name, func(t *testing.T) {
			key, step, _ := choose(t, c.cands, c.project, c.clues, c.verdict)
			if key != c.key || step != c.step {
				t.Fatalf("Choose = %q %q, want %q %q", key, step, c.key, c.step)
			}
		})
	}
}

func TestOnlyTheModelStepRunsTheModel(t *testing.T) {
	if _, _, asked := choose(t, both, "", Clues{Description: "Repo: crexi/data"}, "crexi/backend"); asked != 0 {
		t.Fatalf("a named Repo ran the model %d times", asked)
	}
	if _, _, asked := choose(t, both, "", Clues{}, "unsure"); asked != 1 {
		t.Fatalf("an Issue with no clue ran the model %d times, want 1", asked)
	}
}

// The only candidate wins over the links and the model when the Issue names
// no Repo.
func TestOneCandidateWinsWhenTheIssueNamesNoRepo(t *testing.T) {
	asked := 0
	key, step, err := Choose(context.Background(), Inputs{
		Candidates: []string{"crexi/data"}, Fallback: linear,
		Clues: func(context.Context) (Clues, error) {
			return Clues{Description: "See https://github.com/crexi/web/pull/3", Links: []string{"https://github.com/crexi/backend/pull/1"}}, nil
		},
		Judge: func(context.Context, Clues, []string) string { asked++; return "crexi/backend" },
	})
	if err != nil || key != "crexi/data" || step != One || asked != 0 {
		t.Fatalf("Choose = %q %q %v, model ran %d times, want crexi/data %q and no model", key, step, err, asked, One)
	}
}

// Choose reads the Issue for one candidate too, because a Repo line comes
// before the only candidate.
func TestChooseReportsAFailedRead(t *testing.T) {
	for _, cands := range [][]string{{"crexi/data"}, both} {
		_, _, err := Choose(context.Background(), Inputs{
			Candidates: cands,
			Clues:      func(context.Context) (Clues, error) { return Clues{}, errors.New("Linear is down") },
		})
		if err == nil {
			t.Fatalf("%v: a failed read picked a Repo", cands)
		}
	}
}

func TestOnlyTheLinkAndModelStepsWriteTheRepoLine(t *testing.T) {
	for step, want := range map[Step]bool{One: false, Named: false, Project: false, Linked: true, Content: true} {
		if step.Writes() != want {
			t.Errorf("%q.Writes() = %v, want %v", step, !want, want)
		}
	}
}

func TestWithRepoLineLeavesOneRepoLineThatNamedRepoReads(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "Repo: crexi/data"},
		{"Fix the load.\n", "Fix the load.\n\nRepo: crexi/data"},
		{"Fix the load.\n\nRepo: crexi/backend\n", "Fix the load.\n\nRepo: crexi/data"},
	} {
		got := WithRepoLine(c.in, "crexi/data")
		if got != c.want {
			t.Errorf("WithRepoLine(%q) = %q, want %q", c.in, got, c.want)
		}
		if k := NamedRepo(Clues{Description: got}, both); k != "crexi/data" {
			t.Errorf("NamedRepo(%q) = %q", got, k)
		}
	}
}

// linear is each Repo whose Tracker is Linear, the fallback of each Issue.
var linear = []string{"crexi/backend", "crexi/data", "crexi/web"}

func TestDecideTakesTheStepsThatNeedNoReadBeyondTheIssue(t *testing.T) {
	for _, c := range []struct {
		name    string
		cands   []string
		project string
		clues   Clues
		key     string
		step    Step
	}{
		{"one candidate", []string{"crexi/data"}, "crexi/backend", Clues{Title: "Tidy up"}, "crexi/data", One},
		{"one candidate and a Repo line of another Repo", []string{"crexi/data"}, "", Clues{Description: "Repo: crexi/backend"}, "crexi/backend", Named},
		{"a Repo line", both, "", Clues{Description: "Fix the load.\n\nRepo: crexi/data"}, "crexi/data", Named},
		{"a Repo line of a Linear Repo that is no candidate", both, "crexi/data", Clues{Description: "Repo: crexi/web"}, "crexi/web", Named},
		{"a Repo line of a Repo in no list", both, "crexi/data", Clues{Description: "Repo: Acme/Site"}, "Acme/Site", Named},
		{"a Repo line of a candidate beats one of another Repo", both, "", Clues{Description: "Repo: crexi/web\nRepo: crexi/data"}, "crexi/data", Named},
		{"Repo lines that name two Repos in no list", both, "", Clues{Description: "Repo: acme/site\nRepo: acme/app"}, "", ""},
		{"a repo label of a Repo in no list", both, "", Clues{Labels: []string{"repo:acme/site"}}, "", ""},
		{"a repo label", both, "", Clues{Labels: []string{"repo:backend"}}, "crexi/backend", Named},
		{"the Project's Repo", both, "crexi/backend", Clues{}, "crexi/backend", Project},
		{"a Project's Repo that is no candidate", both, "crexi/web", Clues{}, "", ""},
		{"Repo lines that name two candidates", both, "", Clues{Description: "Repo: crexi/data\nRepo: crexi/backend"}, "", ""},
		{"a link, which needs the next steps", both, "", Clues{Description: "https://github.com/crexi/data/pull/1"}, "", ""},
		{"no team Repo and a Repo line of a Linear Repo", nil, "crexi/backend", Clues{Description: "Repo: crexi/web"}, "crexi/web", Named},
		{"no team Repo and a repo label of a Linear Repo", nil, "", Clues{Labels: []string{"repo:data"}}, "crexi/data", Named},
		{"no team Repo and a Repo line of another Repo", nil, "", Clues{Description: "Repo: acme/site"}, "acme/site", Named},
		{"no team Repo and the Project's Repo", nil, "acme/site", Clues{}, "acme/site", Project},
		{"no team Repo and nothing", nil, "", Clues{Title: "Tidy up"}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if key, step := Decide(c.clues, c.cands, linear, c.project); key != c.key || step != c.step {
				t.Fatalf("Decide = %q %q, want %q %q", key, step, c.key, c.step)
			}
		})
	}
}

// Choose stops after Decide for a team on no Repo, so neither the links nor
// the model pick among the Linear Repos (PROD-REPO-012).
func TestChooseForATeamOnNoRepoRunsNoModel(t *testing.T) {
	for _, c := range []struct {
		name  string
		clues Clues
		key   string
		step  Step
	}{
		{"a Repo line", Clues{Description: "Repo: crexi/data"}, "crexi/data", Named},
		{"a link only", Clues{Title: "Add a model", Description: "https://github.com/crexi/data/pull/1"}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked := 0
			key, step, err := Choose(context.Background(), Inputs{Fallback: linear,
				Clues: func(context.Context) (Clues, error) { return c.clues, nil },
				Judge: func(context.Context, Clues, []string) string { asked++; return "crexi/data" },
			})
			if err != nil || key != c.key || step != c.step || asked != 0 {
				t.Fatalf("Choose = %q %q %v, model ran %d times, want %q %q and no model", key, step, err, asked, c.key, c.step)
			}
		})
	}
}

// lineNames finds the same Repo lines as repoLine over the whole description.
func TestLineNamesFindsWhatTheRegularExpressionFinds(t *testing.T) {
	parts := []string{"Repo:", "repo: ", "REPO:", "Repos:", " ", "\t", "\n", "\r\n", "crexi/data", "Crexi/Web", "`", "x", "/", "é"}
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		for _, i := range rapid.SliceOfN(rapid.IntRange(0, len(parts)-1), 0, 30).Draw(t, "parts") {
			b.WriteString(parts[i])
		}
		d := b.String()
		var want []string
		for _, m := range repoLine.FindAllStringSubmatch(d, -1) {
			want = append(want, m[1])
		}
		if got := lineNames(d); !slices.Equal(got, want) {
			t.Fatalf("lineNames(%q) = %q, want %q", d, got, want)
		}
	})
}
