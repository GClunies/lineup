package config

import (
	"path/filepath"
	"testing"

	"github.com/gclunies/lineup/internal/lifecycle"
)

const shapingConfig = `roots = ["~/repos"]

[defaults.stage.default]
model = "sonnet"
skill = "kit:tdd"

[repos."crexi/web".stage.shaping]
model = "opus"
effort = "max"
skill = "kit:grill-me"
`

// A Lead grills the user by default. [stage.default] gives Shaping its model
// and its effort but not its skill, and [stage.shaping] sets each of them
// (PROD-PROJ-002, ARCH-HARNESS-010).
func TestShapingGrillsUnlessItsOwnTableSetsASkill(t *testing.T) {
	g, home := loadFixture(t, shapingConfig)
	for rel, want := range map[string]StageConfig{
		"repos/crexi/data": {Model: "sonnet", Effort: "high", Skill: "grilling"},
		"repos/crexi/web":  {Model: "opus", Effort: "max", Skill: "kit:grill-me"},
	} {
		r, err := g.Resolve(filepath.Join(home, rel), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Stages[lifecycle.Shaping]; got != want {
			t.Errorf("%s: Shaping = %+v, want %+v", rel, got, want)
		}
		if got := r.Stages[lifecycle.Working].Skill; got != "kit:tdd" {
			t.Errorf("%s: Working skill = %q, want the skill of Every Stage", rel, got)
		}
	}
}

// The config panel shows the skill that Resolve gives Shaping, and no value
// of Every Stage below it.
func TestTheSettingsShowTheOwnSkillOfShaping(t *testing.T) {
	f := readEdit(t, t.TempDir(), shapingConfig)
	for repo, want := range map[string]string{"crexi/data": "grilling", "crexi/web": "kit:grill-me"} {
		s := row(t, f.Settings(repo), "stage.shaping.skill")
		if s.Value != want || s.From != "" {
			t.Errorf("%s: stage.shaping.skill = %q from %q, want %q from no stage.default key", repo, s.Value, s.From, want)
		}
	}
	if s := row(t, f.Settings("crexi/data"), "stage.shaping.model"); s.Value != "sonnet" {
		t.Errorf("stage.shaping.model = %q, want the model of Every Stage", s.Value)
	}
}
