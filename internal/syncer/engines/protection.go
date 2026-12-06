package engines

import (
	"log"
	"tiramisu/internal/protection"
	"tiramisu/internal/prowlarr"
)

func filterIdentity(p protection.Config, streams []prowlarr.Stream, want protection.Identity, logger *log.Logger) []prowlarr.Stream {
	if !p.StrictIdentity {
		return streams
	}
	out := make([]prowlarr.Stream, 0, len(streams))
	for _, s := range streams {
		if err := p.Match(s.Title, s.IMDBID, want); err != nil {
			logger.Printf("[Protection] %s: %v", firstLine(s.Title), err)
			continue
		}
		out = append(out, s)
	}
	return out
}

func (e *TVGoEngine) preferTV(a, b TVStream) bool {
	if ar, br := e.protection.AudioRank(a.Title), e.protection.AudioRank(b.Title); ar != br {
		return ar > br
	}
	return a.Priority > b.Priority
}

func (e *TVGoEngine) episodeSizeOK(size int64, title string, pack bool) bool {
	if r := e.protection.EpisodeSize; r != nil {
		return r.Allows(float64(size)/(1<<30), true)
	}
	return size >= e.minEpisodeSize(title) && (!pack || size <= tvMaxEpisodeSize)
}

func (e *MovieGoEngine) movieCandidateBlocked(dead bool, candidate, existing int) (bool, bool) {
	if q := e.protection.Queue; q != nil && q.Mode == "replace" && dead && candidate >= existing {
		return false, false
	}
	return candidateBlocked(dead, candidate, existing)
}
