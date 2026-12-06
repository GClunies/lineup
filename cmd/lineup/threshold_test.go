package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gclunies/lineup/internal/config"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/scheduler"
)

// lineup threshold prints the count and the threshold of each kind, one line
// each, in order. A prompt hook runs it before each turn of the Orchestrator
// (ARCH-ORCH-003).
func TestThresholdPrintsEachKind(t *testing.T) {
	v := scheduler.BoardView{Thresholds: []scheduler.ThresholdView{{Kind: lifecycle.ThresholdProjects},
		{Kind: lifecycle.ThresholdBuild, Count: 4, Threshold: 5}, {Kind: lifecycle.ThresholdReview, Count: 4, Threshold: 3}, {Kind: lifecycle.ThresholdQA}}}
	c, got := fakeScheduler(t, map[string]scheduler.Response{"ls": dataReply(t, v)})
	var out bytes.Buffer
	if err := cmdThreshold(c, nil, &out); err != nil {
		t.Fatal(err)
	}
	if want := "projects 0, no threshold\nbuild 4/5\nreview 4/3\nqa 0, no threshold\n"; out.String() != want {
		t.Errorf("lineup threshold printed\n%s\nwant\n%s", out.String(), want)
	}
	if reqs := got(); len(reqs) != 1 || reqs[0].Op != "ls" || reqs[0].Usage {
		t.Errorf("requests %+v, want one ls with no usage", reqs)
	}
}

// lineup threshold <kind> <n> writes [thresholds] in the config file and keeps
// its comments, then gives the value to the Scheduler.
func TestThresholdSetsTheFileThenTheScheduler(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	before := "# My lineup.\nroots = [\"~/repos\"]\n\n[thresholds]\n# Few builds at once.\nbuild = 5\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LINEUP_CONFIG", path)
	c, got := fakeScheduler(t, map[string]scheduler.Response{"threshold": {OK: true}})
	var out bytes.Buffer
	if err := cmdThreshold(c, []string{"build", "6"}, &out); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != strings.Replace(before, "build = 5", "build = 6", 1) {
		t.Errorf("the file is\n%s", data)
	}
	if out.String() != "Set the build threshold to 6.\n" {
		t.Errorf("out %q", out.String())
	}
	if err := cmdThreshold(c, []string{"qa", "2"}, &out); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if th := cfg.Thresholds(); th[lifecycle.ThresholdBuild] != 6 || th[lifecycle.ThresholdQA] != 2 || th[lifecycle.ThresholdReview] != 3 {
		t.Errorf("the file loads the thresholds %v, want build 6, review 3, and qa 2", th)
	}
	want := []scheduler.Request{{Op: "threshold", Key: "build", Value: "6"}, {Op: "threshold", Key: "qa", Value: "2"}}
	if reqs := got(); !reflect.DeepEqual(reqs, want) {
		t.Errorf("requests %+v, want %+v", reqs, want)
	}
}

// lineup threshold <kind> off writes "off" to [thresholds] and gives it to
// the Scheduler. The kind has no threshold, also past its default, and the
// other kinds keep theirs. A number sets it again (PROD-LIFE-024).
func TestThresholdOffTurnsOneKindOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	before := "[thresholds]\nqa = 2\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LINEUP_CONFIG", path)
	c, got := fakeScheduler(t, map[string]scheduler.Response{"threshold": {OK: true}})
	var out bytes.Buffer
	if err := cmdThreshold(c, []string{"build", "off"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Turned off the build threshold.\n" {
		t.Errorf("out %q", out.String())
	}
	if data, _ := os.ReadFile(path); string(data) != before+"build = \"off\"\n" {
		t.Errorf("the file is\n%s", data)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if th := cfg.Thresholds(); th[lifecycle.ThresholdBuild] != 0 || th[lifecycle.ThresholdReview] != 3 || th[lifecycle.ThresholdQA] != 2 {
		t.Errorf("the file loads the thresholds %v, want build 0, review 3, and qa 2", th)
	}
	if err := cmdThreshold(c, []string{"build", "4"}, &out); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Load(path); err != nil || cfg.Thresholds()[lifecycle.ThresholdBuild] != 4 {
		t.Errorf("after lineup threshold build 4, the file loads %v %v, want build 4", cfg.Thresholds(), err)
	}
	want := []scheduler.Request{{Op: "threshold", Key: "build", Value: "off"}, {Op: "threshold", Key: "build", Value: "4"}}
	if reqs := got(); !reflect.DeepEqual(reqs, want) {
		t.Errorf("requests %+v, want %+v", reqs, want)
	}
}

// With no Scheduler, the file still takes the value, and the Scheduler reads
// it at its next start.
func TestThresholdWithNoSchedulerWritesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("LINEUP_CONFIG", path)
	c := scheduler.Client{Path: filepath.Join(t.TempDir(), "none.sock")}
	var out bytes.Buffer
	if err := cmdThreshold(c, []string{"review", "4"}, &out); err != nil {
		t.Fatalf("lineup threshold review 4 with no Scheduler: %v, want no error", err)
	}
	if want := "Set the review threshold to 4 in " + path + ". The Scheduler is not running, so it takes the value at its next start.\n"; out.String() != want {
		t.Errorf("out %q, want %q", out.String(), want)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := cfg.Thresholds()[lifecycle.ThresholdReview]; n != 4 {
		t.Errorf("the file loads review %d, want 4", n)
	}
	out.Reset()
	if err := cmdThreshold(c, []string{"review", "off"}, &out); err != nil {
		t.Fatalf("lineup threshold review off with no Scheduler: %v, want no error", err)
	}
	if want := "Turned off the review threshold in " + path + ". The Scheduler is not running, so it takes the value at its next start.\n"; out.String() != want {
		t.Errorf("out %q, want %q", out.String(), want)
	}
	if cfg, err = config.Load(path); err != nil || cfg.Thresholds()[lifecycle.ThresholdReview] != 0 {
		t.Errorf("the file loads %v %v, want review 0", cfg.Thresholds(), err)
	}
}

func TestThresholdRefusesABadKindOrNumber(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("LINEUP_CONFIG", path)
	c, got := fakeScheduler(t, nil)
	for _, args := range [][]string{{"build"}, {"wip", "3"}, {"wip", "off"}, {"build", "0"}, {"build", "x"}, {"build", "Off"}, {"build", "3", "4"}} {
		if err := cmdThreshold(c, args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("lineup threshold %q: %v, want the usage", args, err)
		}
	}
	if reqs := got(); len(reqs) != 0 {
		t.Errorf("a refused threshold sent %+v", reqs)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused threshold wrote the file: %v", err)
	}
}
