package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

// Usage is what one conversation spent on one day: the tokens of its API
// messages, its subagents' included, and its agent time.
type Usage struct {
	Input, Output, CacheWrite, CacheRead int64
	// AgentTime is the time that the Worker worked on prompts. It leaves out
	// the time that the Worker waited for the user.
	AgentTime time.Duration
}

type tokens struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
}

type entry struct {
	Type       string `json:"type"`
	Subtype    string `json:"subtype"`
	UUID       string `json:"uuid"`
	DurationMs int64  `json:"durationMs"`
	// Timestamp stays a string, so that an entry with an odd time keeps its tokens.
	Timestamp string `json:"timestamp"`
	Message   struct {
		ID    string  `json:"id"`
		Usage *tokens `json:"usage"`
	} `json:"message"`
}

var (
	usageKey = []byte(`"usage"`)
	turnKey  = []byte(`"turn_duration"`)
)

// ReadUsage adds up the usage of the conversation id for each day, keyed by
// the date in loc, for example 2026-11-20. Claude writes one entry for each
// content block of a message, each with the whole message's usage, so each
// message counts once, on the day of its first entry. Claude ends each turn
// with an entry that holds the turn's duration less the time that it waited
// for the user, and the agent time is the sum of those durations, each on the
// day of its entry (ARCH-HARNESS-011). A subagent works inside a turn, so
// only the conversation's own files add time. A resume from another folder
// can copy entries into a file there, so each message and each turn counts
// once across every file. The map is nil when no file of the conversation is
// left.
func ReadUsage(configDir, id string, loc *time.Location) (map[string]Usage, error) {
	mains, subagents, err := conversationFiles(configDir, id)
	if err != nil || len(mains) == 0 {
		return nil, err
	}
	t := tally{messages: map[string]message{}, turns: map[string]turn{}}
	for _, f := range mains {
		if err := t.read(f, true); err != nil {
			return nil, err
		}
	}
	for _, f := range subagents {
		if err := t.read(f, false); err != nil {
			return nil, err
		}
	}
	days := map[string]Usage{}
	day := func(at time.Time) string { return at.In(loc).Format(time.DateOnly) }
	for _, m := range t.messages {
		u := days[day(m.at)]
		u.Input += m.Input
		u.Output += m.Output
		u.CacheWrite += m.CacheWrite
		u.CacheRead += m.CacheRead
		days[day(m.at)] = u
	}
	for _, tr := range t.turns {
		u := days[day(tr.at)]
		u.AgentTime += tr.d
		days[day(tr.at)] = u
	}
	return days, nil
}

type message struct {
	tokens
	at time.Time
}

type turn struct {
	d  time.Duration
	at time.Time
}

type tally struct {
	messages map[string]message
	turns    map[string]turn
}

func (t tally) read(path string, main bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// A line that holds an image can be megabytes long, past a Scanner's limit.
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		t.add(line, main)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (t tally) add(line []byte, main bool) {
	isTurn := main && bytes.Contains(line, turnKey)
	if !isTurn && !bytes.Contains(line, usageKey) {
		return
	}
	var e entry
	if json.Unmarshal(line, &e) != nil {
		return // Claude can still be writing the last line.
	}
	at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
	if e.Message.ID != "" && e.Message.Usage != nil {
		m, seen := t.messages[e.Message.ID]
		if !seen {
			m.at = at
		}
		m.tokens = *e.Message.Usage
		t.messages[e.Message.ID] = m
	}
	if isTurn && e.Type == "system" && e.Subtype == "turn_duration" {
		t.turns[e.UUID] = turn{time.Duration(e.DurationMs) * time.Millisecond, at}
	}
}
