package claude

import (
	"maps"
	"testing"
	"time"
)

const usageProfile = "testdata/usage"

func readDays(t *testing.T, id string, loc *time.Location) map[string]Usage {
	t.Helper()
	days, err := ReadUsage(usageProfile, id, loc)
	if err != nil {
		t.Fatal(err)
	}
	if days == nil {
		t.Fatalf("usage of %s is unknown", id)
	}
	return days
}

// readUsage is the usage of the conversation id on all its days.
func readUsage(t *testing.T, id string) Usage {
	t.Helper()
	var u Usage
	for _, d := range readDays(t, id, time.UTC) {
		u.Input += d.Input
		u.Output += d.Output
		u.CacheWrite += d.CacheWrite
		u.CacheRead += d.CacheRead
		u.AgentTime += d.AgentTime
	}
	return u
}

func tokensOf(u Usage) [4]int64 { return [4]int64{u.Input, u.Output, u.CacheWrite, u.CacheRead} }

func TestReadUsageCountsEachMessageOnceAndAddsTheSubagents(t *testing.T) {
	want := [4]int64{10 + 20 + 3, 100 + 200 + 30, 1000 + 2000 + 300, 10000 + 20000 + 3000}
	if got := tokensOf(readUsage(t, "c1")); got != want {
		t.Errorf("input, output, cache write, cache read = %v, want %v", got, want)
	}
}

func TestReadUsageLeavesTheWaitForTheUserOutOfTheAgentTime(t *testing.T) {
	if got := readUsage(t, "c1").AgentTime; got != 150*time.Second {
		t.Errorf("agent time = %s, want 2m30s", got)
	}
}

func TestReadUsageCountsTheCopyOfAResumeOnce(t *testing.T) {
	u := readUsage(t, "c2")
	if got, want := tokensOf(u), [4]int64{1 + 2, 10 + 20, 100 + 200, 1000 + 2000}; got != want {
		t.Errorf("input, output, cache write, cache read = %v, want %v", got, want)
	}
	if u.AgentTime != 90*time.Second {
		t.Errorf("agent time = %s, want 1m30s", u.AgentTime)
	}
}

func TestReadUsageOfAMissingConversationIsUnknown(t *testing.T) {
	u, err := ReadUsage(usageProfile, "gone", time.UTC)
	if u != nil || err != nil {
		t.Fatalf("usage %+v, err %v, want nil and no error", u, err)
	}
}

func TestReadUsageCountsEachMessageAndTurnOnItsLocalDay(t *testing.T) {
	first := Usage{Input: 1, Output: 10, CacheWrite: 100, CacheRead: 1000, AgentTime: time.Minute}
	second := Usage{Input: 2, Output: 20, CacheWrite: 200, CacheRead: 2000, AgentTime: 30 * time.Second}
	if got, want := readDays(t, "c3", time.UTC), map[string]Usage{"2026-11-20": first, "2026-11-21": second}; !maps.Equal(got, want) {
		t.Errorf("days in UTC = %+v, want %+v", got, want)
	}
	both := Usage{Input: 3, Output: 30, CacheWrite: 300, CacheRead: 3000, AgentTime: 90 * time.Second}
	if got, want := readDays(t, "c3", time.FixedZone("PST", -8*3600)), map[string]Usage{"2026-11-20": both}; !maps.Equal(got, want) {
		t.Errorf("days at UTC-8 = %+v, want %+v", got, want)
	}
}
