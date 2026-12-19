package core

import (
	"net/http"
	"slices"
)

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
	return jobs
}

func (c *Core) catalogWarmup(r *http.Request) (any, error) {
	q := r.URL.Query()
	return warmPlan(c.allModes(), c.env.settings.Get().HiddenModes, Mode(q.Get("preferred")), q.Get("light") == "1"), nil
}
