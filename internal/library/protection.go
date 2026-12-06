package library

import (
	"context"
	"fmt"
	"tiramisu/internal/catalog/tmdb"
	"tiramisu/internal/protection"
)

// CheckTorrentFiles inspects names only; no file is opened or executed.
func CheckTorrentFiles(p protection.Config, info *TorrentStats, pack bool) error {
	if !p.SuspiciousFiles && (!pack || p.SeasonPackSize == nil) {
		return nil
	}
	paths := make([]string, 0, len(info.FileStats))
	var total float64
	for _, f := range info.FileStats {
		paths = append(paths, f.Path)
		if f.Length < 0 {
			if p.SuspiciousFiles || (pack && p.SeasonPackSize != nil) {
				return fmt.Errorf("invalid file length")
			}
		}
		total += float64(f.Length) / (1 << 30)
	}
	if err := p.CheckPaths(paths); err != nil {
		return err
	}
	if pack && !p.SeasonPackSize.Allows(total, true) {
		return fmt.Errorf("size: season pack outside configured limits")
	}
	return nil
}

func CheckVideoFile(p protection.Config, file FileStat, want protection.Identity) error {
	if err := p.Match(file.Path, "", want); err != nil {
		return err
	}
	size := p.MovieSize
	if want.TV {
		size = p.EpisodeSize
	}
	if !size.Allows(float64(file.Length)/(1<<30), true) {
		return fmt.Errorf("size: video outside configured limits")
	}
	return nil
}

// CheckEpisodeAvailability checks every selected episode before a pack writes its first stub.
func CheckEpisodeAvailability(ctx context.Context, p protection.Config, client *tmdb.Client, imdb string, episodes [][2]int) error {
	if !p.AvailabilityEnabled() {
		return nil
	}
	seasons := map[int]map[int]bool{}
	for _, ep := range episodes {
		if seasons[ep[0]] == nil {
			aired, err := p.AiredEpisodes(ctx, client, imdb, ep[0])
			if err != nil {
				return err
			}
			seasons[ep[0]] = aired
		}
		if !seasons[ep[0]][ep[1]] {
			return fmt.Errorf("availability: S%02dE%02d has no past air date", ep[0], ep[1])
		}
	}
	return nil
}

func (m *Manager) prepareProtection(ctx context.Context, kind string, req *AddRequest) error {
	p := m.cfg.Protection
	var want protection.Identity
	var err error
	client := tmdb.NewClient(m.cfg.TMDBAPIKey)
	if kind == "movie" {
		year := req.Year
		if year == 0 {
			year = protection.Year(req.ReleaseDate)
		}
		want, err = p.MovieIdentity(ctx, client, req.IMDB, req.Title, year)
	} else {
		year := req.Year
		if year == 0 {
			year = protection.Year(req.FirstAirDate)
		}
		want, err = p.ShowIdentity(ctx, client, req.IMDB, req.Title, year)
		want.Season, want.Episode = req.Season, req.Episode
	}
	if err != nil {
		return err
	}
	if err = p.Match(req.ReleaseTitle, "", want); err != nil {
		return err
	}
	req.protectionIdentity = want
	return nil
}
