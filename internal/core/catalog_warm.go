package core

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/assetcache"
)

// One cancellable slot per provider, including work initiated by a visible
// window, a previous launch or a stale image refresh. Foreground callers
// bypass this gate and can still join an in-flight catalog request.
func (e *env) warmSlot(ctx context.Context, m Mode) (func(), error) {
	value, _ := e.warmSlots.LoadOrStore(m, make(chan struct{}, 1))
	slot := value.(chan struct{})
	release := func() {}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-assetcache.Promotion(ctx):
		// The visible reader now owns this fetch. Do not take or release
		// the slot held by an unrelated prefetch.
	case slot <- struct{}{}:
		release = func() { <-slot }
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	if e.settings != nil && slices.Contains(e.settings.Get().HiddenModes, m) {
		release()
		return nil, context.Canceled
	}
	return release, nil
}

// Keep parallel foreground aggregation but do not fan out background lists.
func catalogPart(ctx context.Context, wg *sync.WaitGroup, work func()) {
	if assetcache.IsSpeculative(ctx) {
		if ctx.Err() == nil {
			work()
		}
		return
	}
	wg.Go(work)
}

// Only list operations with an account-checked snapshot. No inboxes,
// watch history, private libraries, playback or arbitrary plugin calls.
type warmJob struct {
	Mode      Mode   `json:"mode"`
	Channel   string `json:"channel"`
	Secondary bool   `json:"secondary"`
}

func warmPlan(enabled, hidden []Mode, preferred Mode, light bool) []warmJob {
	jobs := []warmJob{}
	add := func(m Mode, ch string, secondary bool) {
		if !slices.Contains(enabled, m) || slices.Contains(hidden, m) {
			return
		}
		if light {
			directory := m == ModeFanqie && ch == "category"
			recent := m == preferred && ((m == ModeBili && ch == "home") || (m == ModeHongguo && ch == "comic"))
			if secondary || (!directory && !recent) {
				return
			}
		}
		jobs = append(jobs, warmJob{m, ch, secondary})
	}
	// The recommendation feed has a fast preview followed by two serial
	// requests. Give it a first-wave slot before any cover downloads.
	add(ModeHongguo, "recommend", false)
	add(ModeFanqie, "category", false)
	add(ModeHongguo, "comic", false)
	add(ModeFanqie, "discover", false)
	add(ModeBili, "home", false)
	add(ModeYouTube, "home", false)
	add(ModeHongguo, "live_action", false)
	add(ModeXimalaya, "home", false)
	add(ModeRenren, "home", false)
	add(ModeDongpian, "home", false)
	add(ModeTVBox, "discover", false)
	if i := slices.IndexFunc(jobs, func(j warmJob) bool { return j.Mode == preferred }); i > 0 {
		job := jobs[i]
		copy(jobs[1:i+1], jobs[:i])
		jobs[0] = job
	}
	add(ModeBili, "hot", true)
	add(ModeHongguo, "rank", true)
	add(ModeFanqie, "charts", true)
	add(ModeFanqie, "hot", true)
	add(ModeFanqie, "publication", true)
	add(ModeXimalaya, "rank", true)
	add(ModeRenren, "rank", true)
	add(ModeBili, "pgc", true)
	add(ModeFanqie, "rank", true)
	add(ModeXimalaya, "filter", true)
	add(ModeRenren, "filter", true)
	for _, tab := range ytChannels {
		if ytTopics[tab.ID] != "" && tab.Kind == "grid" {
			add(ModeYouTube, tab.ID, true)
		}
	}
	for _, ch := range []string{"movie", "series", "anime", "variety", "calendar"} {
		add(ModeDongpian, ch, true)
	}
	return jobs
}

// Fetch the site directories separately so a slow Channels call cannot hold
// up the first recommendation. IDs must also pass previewScope on use.
func directoryJobs(mode Mode, tabs []ChannelTab) []warmJob {
	jobs := []warmJob{}
	seen := map[string]bool{}
	for _, tab := range tabs {
		if seen[tab.ID] || tab.Kind != "shelves" || len(tab.ID) > 128 {
			continue
		}
		switch mode {
		case ModeXimalaya:
			id, err := strconv.Atoi(strings.TrimPrefix(tab.ID, "hc:"))
			if err != nil || id <= 0 || tab.ID != "hc:"+strconv.Itoa(id) {
				continue
			}
		case ModeRenren:
			pos, ok := strings.CutPrefix(tab.ID, "cat:")
			if !ok || pos == "" || pos == "CHANNEL_INDEX" {
				continue
			}
		default:
			continue
		}
		seen[tab.ID] = true
		jobs = append(jobs, warmJob{mode, tab.ID, true})
		if len(jobs) == 64 {
			break
		}
	}
	return jobs
}

type filteredJob struct {
	warmJob
	Filter map[string]string `json:"filter"`
}

// Expand only navigation controls from account-scoped public snapshots.
// No cross product of arbitrary sort, date, region and status fields.
var navigationKeys = map[Mode]map[string][]string{
	ModeBili:     {"home": {"tid"}, "hot": {"rid"}, "pgc": {"type"}},
	ModeHongguo:  {"rank": {"content", "board"}},
	ModeFanqie:   {"charts": {"1", "2"}},
	ModeXimalaya: {"home": {"tab"}, "filter": {"category"}, "rank": {"board"}},
	ModeRenren:   {"filter": {"dramatype", "type"}, "rank": {"board"}},
}

func filteredJobs(m Mode, channel string, groups []FilterGroup) []filteredJob {
	jobs := []filteredJob{}
	seen := map[[2]string]bool{}
	for _, group := range groups {
		channelKey := channel
		key := group.Key
		if m == ModeXimalaya && strings.HasPrefix(channel, "hc:") {
			channelKey = "home"
		}
		if m == ModeRenren {
			key = strings.ToLower(key)
		}
		if !slices.Contains(navigationKeys[m][channelKey], key) {
			continue
		}
		key = group.Key
		if m == ModeFanqie {
			key = "board"
		}
		for _, opt := range group.Options {
			if opt.Value == "" || len(opt.Value) > 128 {
				continue
			}
			values := []string{opt.Value}
			if m == ModeFanqie {
				// FanqieStoreView receives numeric category IDs, then builds
				// gender_kind_category for reading (2) and new (1) charts.
				if id, err := strconv.Atoi(opt.Value); err != nil || id <= 0 {
					continue
				}
				gender := "0"
				if group.Key == "1" {
					gender = "1"
				}
				values = []string{gender + "_2_" + opt.Value, gender + "_1_" + opt.Value}
			}
			for _, value := range values {
				id := [2]string{key, value}
				if seen[id] {
					continue
				}
				seen[id] = true
				jobs = append(jobs, filteredJob{warmJob{m, channel, true}, map[string]string{key: value}})
				if len(jobs) == 128 {
					return jobs
				}
			}
		}
	}
	return jobs
}

func (c *Core) catalogWarmup(r *http.Request) (any, error) {
	q := r.URL.Query()
	light := q.Get("light") == "1"
	jobs := warmPlan(c.allModes(), c.env.settings.Get().HiddenModes, Mode(q.Get("preferred")), light)
	if m := Mode(q.Get("mode")); m != "" {
		jobs = slices.DeleteFunc(jobs, func(j warmJob) bool { return j.Mode != m })
	}
	stage := q.Get("stage")
	if stage == "" {
		return jobs, nil
	}
	if light {
		return []warmJob{}, nil
	}
	ctx := assetcache.Speculative(r.Context())
	switch stage {
	case "channels":
		out := []warmJob{}
		for _, j := range jobs {
			if j.Channel != "home" || (j.Mode != ModeXimalaya && j.Mode != ModeRenren) {
				continue
			}
			if a, err := c.modeLocked(j.Mode); err == nil {
				release, err := c.env.warmSlot(ctx, j.Mode)
				if err != nil {
					return nil, err
				}
				tabs, err := a.Channels(ctx)
				release()
				if err == nil {
					out = append(out, directoryJobs(j.Mode, tabs)...)
				}
			}
		}
		return out, nil
	case "filters", "boards":
		out := []filteredJob{}
		for _, j := range jobs {
			if stage == "boards" && (j.Mode != ModeHongguo || j.Channel != "rank") {
				continue
			}
			if len(navigationKeys[j.Mode][j.Channel]) == 0 {
				continue
			}
			a, err := c.modeLocked(j.Mode)
			if err != nil {
				continue
			}
			page, err := c.env.warmHeader(ctx, j.Mode, a, FeedQuery{Channel: j.Channel})
			if err != nil {
				continue
			}
			filters := filteredJobs(j.Mode, j.Channel, page.Filters)
			if stage == "filters" {
				if j.Mode == ModeXimalaya && j.Channel == "home" {
					// Use the already discovered in-memory tabs. Planning
					// filtered reads must never issue a directory request.
					if source, ok := a.(interface{ warmTabs() []ChannelTab }); ok {
						for _, tab := range directoryJobs(j.Mode, source.warmTabs()) {
							p, err := c.env.warmHeader(ctx, j.Mode, a, FeedQuery{Channel: tab.Channel})
							if err == nil {
								out = append(out, filteredJobs(j.Mode, tab.Channel, p.Filters)...)
							}
						}
					}
				}
				out = append(out, filters...)
				continue
			}
			// Each drama type advertises its own valid boards. Only expand
			// successful snapshots instead of guessing invalid combinations.
			for _, parent := range filters {
				content := parent.Filter["content"]
				if content == "" {
					continue
				}
				child, err := c.env.warmHeader(ctx, j.Mode, a, FeedQuery{Channel: j.Channel, Filter: url.Values{"content": {content}}})
				if err != nil {
					continue
				}
				for _, board := range filteredJobs(j.Mode, j.Channel, child.Filters) {
					if board.Filter["board"] == "" {
						continue
					}
					board.Filter["content"] = content
					out = append(out, board)
					if len(out) == 128 {
						return out, nil
					}
				}
			}
		}
		return out, nil
	default:
		return nil, errBadRequest("未知预热阶段")
	}
}

// warmHeader never resolves a provider or loads the 1..80 card packs. A
// missing or stale dependency is not evidence for another prediction.
func (e *env) warmHeader(ctx context.Context, m Mode, a adapter, q FeedQuery) (feedPreview, error) {
	q = canonicalFeed(m, q)
	scope := previewScope(a, q.Channel)
	if e.catalog == nil || e.catalog.disk == nil || scope == "" || q.Channel == "live" {
		return feedPreview{}, errIncompleteSnapshot
	}
	page, err := e.catalog.readManifest(ctx, m, feedIdentity(m, q, scope), scope)
	if err != nil {
		return feedPreview{}, err
	}
	for _, id := range page.Batches {
		if ctx.Err() != nil || !e.catalog.disk.Contains(id) {
			return feedPreview{}, errIncompleteSnapshot
		}
	}
	h := page.Header
	age := e.catalog.now().Sub(h.Saved)
	if age < 0 || age >= 24*time.Hour || scope != previewScope(a, q.Channel) || ctx.Err() != nil {
		return feedPreview{}, errIncompleteSnapshot
	}
	return h, nil
}
