package protection

import (
	"context"
	"fmt"
	"strconv"
	"time"
	"tiramisu/internal/catalog/tmdb"
)

func Year(date string) int {
	if len(date) < 4 {
		return 0
	}
	n, _ := strconv.Atoi(date[:4])
	return n
}

func (c Config) AvailabilityEnabled() bool { return c.Availability != "" && c.Availability != "off" }

// MovieIdentity verifies the requested identity and release availability against TMDB, never the release label.
func (c Config) MovieIdentity(ctx context.Context, client *tmdb.Client, imdb, title string, year int) (Identity, error) {
	want := Identity{Titles: []string{title}, Year: year, IMDB: imdb}
	if !c.StrictIdentity && !c.AvailabilityEnabled() {
		return want, nil
	}
	if client == nil {
		return want, fmt.Errorf("availability: TMDB unavailable")
	}
	movies, _, err := client.FindByIMDB(ctx, imdb)
	if err != nil {
		return want, fmt.Errorf("identity lookup: %w", err)
	}
	if len(movies) != 1 {
		return want, fmt.Errorf("identity: IMDb must resolve to one movie")
	}
	movie := movies[0]
	canonical := Identity{Titles: []string{movie.Title, movie.OriginalTitle}, Year: Year(movie.ReleaseDate), IMDB: imdb}
	if c.StrictIdentity {
		if err := c.Match(fmt.Sprintf("%s (%d)", title, year), "", canonical); err != nil {
			return want, err
		}
	}
	if c.AvailabilityEnabled() {
		if !Released(movie.ReleaseDate, time.Now()) {
			return want, fmt.Errorf("availability: unknown or future release date")
		}
		if c.Availability == "digital_physical" || c.ReleaseRegion != "" {
			dates, err := client.MovieReleaseDates(ctx, movie.ID)
			if err != nil {
				return want, fmt.Errorf("availability lookup: %w", err)
			}
			if !c.HasRelease(dates, time.Now()) {
				return want, fmt.Errorf("availability: no qualifying release date")
			}
		}
	}
	return canonical, nil
}

func (c Config) HasRelease(groups []tmdb.RegionalReleaseDates, now time.Time) bool {
	for _, g := range groups {
		if c.ReleaseRegion != "" && c.ReleaseRegion != g.Region {
			continue
		}
		for _, d := range g.Dates {
			if c.Availability == "digital_physical" && d.Type != 4 && d.Type != 5 {
				continue
			}
			if d.Type < 1 || d.Type > 6 {
				continue
			}
			date, err := time.Parse(time.RFC3339, d.Date)
			if err == nil && !date.After(now) {
				return true
			}
		}
	}
	return false
}

// AiredEpisodes fails closed on missing dates; the caller reuses the map for every file in a pack.
func (c Config) AiredEpisodes(ctx context.Context, client *tmdb.Client, imdb string, season int) (map[int]bool, error) {
	_, shows, err := client.FindByIMDB(ctx, imdb)
	if err != nil {
		return nil, err
	}
	if len(shows) != 1 {
		return nil, fmt.Errorf("availability: IMDb must resolve to one show")
	}
	dates, err := client.SeasonAirDates(ctx, shows[0].ID, season)
	if err != nil {
		return nil, err
	}
	aired := map[int]bool{}
	for _, d := range dates {
		aired[d.Number] = Released(d.Date, time.Now())
	}
	return aired, nil
}

func (c Config) ShowIdentity(ctx context.Context, client *tmdb.Client, imdb, title string, year int) (Identity, error) {
	want := Identity{Titles: []string{title}, Year: year, IMDB: imdb, TV: true}
	if !c.StrictIdentity {
		return want, nil
	}
	_, shows, err := client.FindByIMDB(ctx, imdb)
	if err != nil {
		return want, err
	}
	if len(shows) != 1 {
		return want, fmt.Errorf("identity: IMDb must resolve to one show")
	}
	show := shows[0]
	want.Titles = []string{show.Name, show.OriginalName}
	want.Year = Year(show.FirstAirDate)
	if year != want.Year {
		return want, fmt.Errorf("identity: show year mismatch")
	}
	for _, name := range want.Titles {
		if normalized(name) == normalized(title) {
			return want, nil
		}
	}
	return want, fmt.Errorf("identity: show title mismatch")
}
