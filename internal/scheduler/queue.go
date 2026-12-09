package scheduler

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gclunies/lineup/internal/github"
	"github.com/gclunies/lineup/internal/lifecycle"
	"github.com/gclunies/lineup/internal/store"
)

// membersEvery is how long the Scheduler keeps the members of a team.
const membersEvery = time.Hour

// pausedKey is the setting that holds `lineup reviews pause` across restarts.
const pausedKey = "reviews_paused"

// fill starts the review Tasks that the queues want. Only one fill runs at a
// time: a fill that is due while another runs is skipped. The candidate
// check, the count, and the add, which starts the Task, happen in one loop
// call, so a second fill in the same state starts nothing.
func (s *Scheduler) fill(ctx context.Context) {
	if len(s.d.Queues) == 0 || !s.filling.CompareAndSwap(false, true) {
		return
	}
	defer s.filling.Store(false)
	var paused bool
	s.call(func() { paused = s.paused })
	if paused {
		return
	}
	rows, err := s.readQueues(ctx)
	if err != nil {
		s.d.Log.Error("review queues", "err", err)
		return
	}
	if len(rows.Unmapped) > 0 {
		s.d.Log.Warn("review queues leave out PRs", "why", strings.Join(rows.Unmapped, "; "))
	}
	s.call(func() { s.applyFill(planFill(s.fillInput(rows))) })
}

// queueRows is what a fill reads outside the loop: each queue's search rows,
// the Repo of each GitHub repository that has a candidate, and why the other
// repositories have none.
type queueRows struct {
	Found    map[string][]github.PullRequest
	Repos    map[string]queueRepo
	Unmapped []string
}

// readQueues searches every queue in one SearchPRs pass, then finds the Repo
// of each repository that has a candidate. A failed search fails the fill.
// It reads GitHub and files, so only lanes and API handlers call it, never the
// loop.
func (s *Scheduler) readQueues(ctx context.Context) (queueRows, error) {
	members, err := s.teamMembers(ctx)
	if err != nil {
		return queueRows{}, err
	}
	var searches []github.Search
	for _, q := range s.d.Queues {
		// With every author team empty, the search would match every author.
		if query, ok := q.Filter.Query(members); ok {
			searches = append(searches, github.Search{Key: q.Name, Name: "Q: " + q.Name, Query: query})
		}
	}
	found, err := s.d.GitHub.SearchPRs(ctx, searches)
	if err != nil {
		return queueRows{}, err
	}
	for _, q := range s.d.Queues {
		if prs, ok := found[q.Name]; ok {
			found[q.Name] = q.Filter.Keep(prs)
		}
	}
	rows := queueRows{Found: found, Repos: map[string]queueRepo{}}
	tried := map[string]bool{}
	for _, q := range s.d.Queues {
		for _, c := range github.Rank(found[q.Name], github.Holds{}) {
			slug := strings.ToLower(c.PR.Repo)
			if tried[slug] {
				continue
			}
			tried[slug] = true
			repo, policy, err := s.reviewRepo(c.PR.Repo)
			if err != nil {
				rows.Unmapped = append(rows.Unmapped, err.Error())
				continue
			}
			rows.Repos[slug] = queueRepo{Repo: repo, Policy: policy}
		}
	}
	return rows, nil
}

// teamMembers reads the members of the queues' author teams once an hour.
func (s *Scheduler) teamMembers(ctx context.Context) (map[string][]string, error) {
	var teams []string
	for _, q := range s.d.Queues {
		for _, t := range q.Filter.AuthorTeam {
			if !slices.Contains(teams, t) {
				teams = append(teams, t)
			}
		}
	}
	if len(teams) == 0 {
		return nil, nil
	}
	var members map[string][]string
	var at time.Time
	s.call(func() { members, at = s.members, s.membersAt })
	if s.now().Sub(at) < membersEvery {
		return members, nil
	}
	members, err := s.d.GitHub.TeamMembers(ctx, teams)
	if err != nil {
		return nil, err
	}
	at = s.now()
	s.call(func() { s.members, s.membersAt = members, at })
	return members, nil
}

// fillInput is the state that planFill reads. A pause that lands while a
// fill searches holds that fill too. Only the loop calls it.
func (s *Scheduler) fillInput(rows queueRows) fillInput {
	return fillInput{Paused: s.paused, Threshold: s.board.Thresholds[lifecycle.ThresholdReview], Queues: s.d.Queues, Records: s.list(), Skips: s.skips, Found: rows.Found, Repos: rows.Repos}
}

// pauseReviews stops or restarts every queue fill. A pause stops no review
// that started, and no PR waits while the fills are paused.
func (s *Scheduler) pauseReviews(paused bool) error {
	var err error
	s.call(func() {
		if err = s.d.Store.SetSetting(pausedKey, strconv.FormatBool(paused)); err == nil {
			s.paused = paused
			if paused {
				s.waiting = nil
			}
			s.publish()
		}
	})
	return err
}

// SkipResult is what `reviews-skip` or `reviews-unskip` did. Changed is false
// when the PR was in the state that the op asked for. Closed is the review Task
// that a skip ended, or "".
type SkipResult struct {
	github.Skip
	Changed bool   `json:"changed"`
	Closed  string `json:"closed,omitempty"`
}

// skip holds the PR out of every queue at every head until the user unskips
// it. It ends the PR's open review Task with the outcome skipped, in the same
// loop call, so no fill can start a review of the PR between the two. A Done
// review Task stays as it is. It writes nothing to GitHub. Running it twice
// changes nothing the second time.
func (s *Scheduler) skip(ctx context.Context, url string) (SkipResult, error) {
	key, err := ParseReviewKey(url)
	if err != nil {
		return SkipResult{}, err
	}
	var sk github.Skip
	var known bool
	s.call(func() { sk, known = s.skipOf(key) })
	if !known {
		prs, err := s.d.GitHub.ReviewPRs(ctx, []ReviewKey{key})
		if err != nil {
			return SkipResult{}, err
		}
		pr, ok := prs[key]
		switch {
		case !ok:
			return SkipResult{}, fmt.Errorf("GitHub has no PR %s#%d", key.Repo, key.Number)
		case pr.State != "OPEN":
			return SkipResult{}, fmt.Errorf("%s#%d is %s", pr.Repo, pr.Number, strings.ToLower(pr.State))
		}
		sk = github.Skip{URL: pr.URL, Title: pr.Title, At: s.now()}
	}
	res := SkipResult{Skip: sk}
	err = s.withLoop(func() error {
		added, err := s.d.Store.AddSkip(store.Skip(sk))
		if err != nil {
			return err
		}
		if added {
			s.skips = append(slices.Clone(s.skips), sk)
		}
		res.Changed = added
		for _, r := range s.list() {
			if r.Review != nil && r.Review.is(key) && r.Stage != lifecycle.Done {
				if err := s.apply(r, lifecycle.TaskClosed{Skipped: true}, "skip"); err != nil {
					return err
				}
				res.Closed, res.Changed = r.ID, true
			}
		}
		s.publish()
		return nil
	})
	return res, err
}

// skipOf finds the skip of the PR. Only the loop calls it.
func (s *Scheduler) skipOf(key ReviewKey) (github.Skip, bool) {
	i := slices.IndexFunc(s.skips, func(k github.Skip) bool { return strings.EqualFold(k.URL, key.URL()) })
	if i < 0 {
		return github.Skip{}, false
	}
	return s.skips[i], true
}

// unskip lets the queues pick the PR again, at the next fill. A PR that is not
// skipped is not an error.
func (s *Scheduler) unskip(url string) (SkipResult, error) {
	key, err := ParseReviewKey(url)
	if err != nil {
		return SkipResult{}, err
	}
	var res SkipResult
	err = s.withLoop(func() error {
		sk, ok := s.skipOf(key)
		if !ok {
			return nil
		}
		if _, err := s.d.Store.RemoveSkip(sk.URL); err != nil {
			return err
		}
		s.skips = slices.DeleteFunc(slices.Clone(s.skips), func(k github.Skip) bool { return k.URL == sk.URL })
		res = SkipResult{Skip: sk, Changed: true}
		s.publish()
		return nil
	})
	return res, err
}

// ReviewsView is the review queues as `lineup reviews` shows them. Threshold
// is the review threshold, or 0 for none. Started counts every started review
// Task, from the queues and from `lineup review` (ARCH-REVIEW-002). Skips are
// the PRs that the user holds out of every queue, oldest first. Unmapped says
// why the PRs of some repositories never start.
type ReviewsView struct {
	Paused    bool          `json:"paused"`
	Threshold int           `json:"threshold,omitempty"`
	Started   int           `json:"started"`
	Queues    []QueueView   `json:"queues"`
	Skips     []github.Skip `json:"skips"`
	Unmapped  []string      `json:"unmapped,omitempty"`
}

// QueueView is one queue: its started review Tasks, and the PRs that wait,
// in the order that fills start them.
type QueueView struct {
	Name    string             `json:"name"`
	Started []TaskView         `json:"started"`
	Ranked  []github.Candidate `json:"ranked"`
}

// reviews searches every queue now and ranks its PRs against the Tasks on
// the Board, also while the queues are paused.
func (s *Scheduler) reviews(ctx context.Context) (ReviewsView, error) {
	rows, err := s.readQueues(ctx)
	if err != nil {
		return ReviewsView{}, err
	}
	v := ReviewsView{Queues: []QueueView{}, Skips: []github.Skip{}, Unmapped: rows.Unmapped}
	s.call(func() {
		in := s.fillInput(rows)
		v.Skips = append(v.Skips, in.Skips...)
		ranked := planFill(in).Ranked
		v.Paused = in.Paused
		v.Threshold, v.Started = in.Threshold, reviewsStarted(in.Records)
		for _, q := range s.d.Queues {
			qv := QueueView{Name: q.Name, Started: []TaskView{}, Ranked: []github.Candidate{}}
			qv.Ranked = append(qv.Ranked, ranked[q.Name]...)
			for _, r := range in.Records {
				if r.Review != nil && r.Queue == q.Name && r.Stage.Started() {
					qv.Started = append(qv.Started, r.view())
				}
			}
			v.Queues = append(v.Queues, qv)
		}
	})
	return v, nil
}

// reviewsStarted is the review count: every started review Task, also one
// that the user asked for.
func reviewsStarted(records []*Record) int {
	n := 0
	for _, r := range records {
		if lifecycle.ThresholdReview.Counts(&r.Task) {
			n++
		}
	}
	return n
}

// applyFill adds what the plan names, and each add starts its Task. Then the
// plan's PRs that wait replace the ones of the last fill. Only the loop calls
// it.
func (s *Scheduler) applyFill(p fillPlan) {
	for _, a := range p.Add {
		if _, err := s.addReview(a.review(false)); err != nil {
			s.d.Log.Error("review queue add", "queue", a.Queue, "pr", a.PR.URL, "err", err)
		}
	}
	if !slices.EqualFunc(s.waiting, p.Wait, func(a, b fillAdd) bool { return a.view() == b.view() }) {
		s.waiting = p.Wait
		s.publish()
	}
}

// startWaiting starts each review that waits and that urls names, past the
// review threshold, because the user said yes (PROD-REVIEW-020). A URL that
// does not wait starts nothing.
func (s *Scheduler) startWaiting(urls []string) ([]TaskView, error) {
	started := []TaskView{}
	err := s.withLoop(func() error {
		for _, a := range slices.Clone(s.waiting) {
			if !slices.ContainsFunc(urls, func(u string) bool { return strings.EqualFold(u, a.PR.URL) }) {
				continue
			}
			r, err := s.addReview(a.review(true))
			if err != nil {
				return err
			}
			started = append(started, r.view())
		}
		return nil
	})
	return started, err
}

// Queue is a [[review.queues]] entry and the filter of its search. The review
// threshold paces all queues together (ARCH-REVIEW-002).
type Queue struct {
	Name   string
	Filter github.Filter
}

// queueRepo is the Repo whose main checkout reviews a GitHub repository's
// PRs, and that Repo's policy.
type queueRepo struct {
	Repo   string
	Policy lifecycle.Policy
}

// fillInput is everything that one fill decides from.
type fillInput struct {
	Paused bool
	// Threshold is the review threshold: how many review Tasks can be started
	// at one time before a fill starts no more, or 0 for none.
	Threshold int
	// Queues are the configured queues, in config order.
	Queues []Queue
	// Records is every Task, oldest first.
	Records []*Record
	// Skips are the PRs that the user holds out of every queue.
	Skips []github.Skip
	// Found is each queue's search rows, by queue name.
	Found map[string][]github.PullRequest
	// Repos maps each GitHub repository, owner/name in lower case, to its
	// Repo. A repository with no checkout is absent.
	Repos map[string]queueRepo
}

// fillPlan is what one fill does: it adds and starts a review Task for each
// PR in Add. Wait holds the PRs that the review threshold holds back, first to
// start first (PROD-REVIEW-007). Ranked is each queue's candidates that have
// a Repo, in rank order.
type fillPlan struct {
	Ranked map[string][]github.Candidate
	Add    []fillAdd
	Wait   []fillAdd
}

type fillAdd struct {
	Queue string
	PR    github.PullRequest
	Repo  queueRepo
}

// review is the review Task that starts the PR. yes is the user's yes to a
// start past the review threshold.
func (a fillAdd) review(yes bool) reviewAdd {
	pr := a.PR
	return reviewAdd{
		PR:    ReviewPR{Repo: pr.Repo, Number: pr.Number, URL: pr.URL, Head: pr.Head, Base: pr.Base},
		Title: pr.Title, Repo: a.Repo.Repo, Policy: a.Repo.Policy, Queue: a.Queue, Yes: yes,
	}
}

// WaitingReview is a PR that a fill past the review threshold left waiting
// for the user's yes (PROD-REVIEW-020).
type WaitingReview struct {
	Queue  string `json:"queue"`
	URL    string `json:"url"`
	Repo   string `json:"repo"` // owner/name as GitHub spells it
	Number int    `json:"number"`
	Title  string `json:"title"`
}

func (a fillAdd) view() WaitingReview {
	return WaitingReview{Queue: a.Queue, URL: a.PR.URL, Repo: a.PR.Repo, Number: a.PR.Number, Title: a.PR.Title}
}

// planFill decides what one fill starts. The first queue in config order
// owns a PR that several queues find, so a later queue never ranks it. Each
// queue starts its top-ranked candidates, until the review count reaches the
// threshold (ARCH-REVIEW-002). Past it the PRs wait, and the next fill gives
// the first free start to the first queue that has a candidate
// (PROD-REVIEW-007). A fill starts at most one review in each Repo, because
// each start fetches into the Repo's main checkout. A PR that only a busy
// Repo holds back does not wait, because the next fill starts it.
func planFill(in fillInput) fillPlan {
	holds := github.Holds{Skips: in.Skips}
	for _, r := range in.Records {
		if t, ok := r.reviewTask(); ok {
			holds.Tasks = append(holds.Tasks, t)
		}
	}
	p := fillPlan{Ranked: map[string][]github.Candidate{}}
	owned := map[string]bool{}
	for _, q := range in.Queues {
		var urls []string
		for _, c := range github.Rank(in.Found[q.Name], holds) {
			u := strings.ToLower(c.PR.URL)
			if owned[u] {
				continue
			}
			urls = append(urls, u)
			if _, ok := in.Repos[strings.ToLower(c.PR.Repo)]; ok {
				p.Ranked[q.Name] = append(p.Ranked[q.Name], c)
			}
		}
		for _, u := range urls {
			owned[u] = true
		}
	}
	if in.Paused {
		return p
	}
	free := math.MaxInt
	if in.Threshold > 0 {
		free = in.Threshold - reviewsStarted(in.Records)
	}
	busy := map[string]bool{}
	for _, q := range in.Queues {
		for _, c := range p.Ranked[q.Name] {
			a := fillAdd{Queue: q.Name, PR: c.PR, Repo: in.Repos[strings.ToLower(c.PR.Repo)]}
			switch {
			case free <= 0:
				p.Wait = append(p.Wait, a)
			case !busy[a.Repo.Repo]:
				p.Add = append(p.Add, a)
				busy[a.Repo.Repo] = true
				free--
			}
		}
	}
	return p
}
