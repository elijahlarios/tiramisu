package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"tiramisu/internal/catalog"
)

type ReleaseDate struct {
	Type int    `json:"type"`
	Date string `json:"release_date"`
}
type RegionalReleaseDates struct {
	Region string        `json:"iso_3166_1"`
	Dates  []ReleaseDate `json:"release_dates"`
}
type AiredEpisode struct {
	Number int    `json:"episode_number"`
	Date   string `json:"air_date"`
}

func (c *Client) releaseData(ctx context.Context, route string, dst any) error {
	if err := c.limiter.Wait(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%s?api_key=%s", baseURL, route, c.apiKey), nil)
	if err != nil {
		return err
	}
	resp, err := catalog.Do(ctx, c.http, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(dst)
}

func (c *Client) MovieReleaseDates(ctx context.Context, id int) ([]RegionalReleaseDates, error) {
	var data struct {
		Results []RegionalReleaseDates `json:"results"`
	}
	err := c.releaseData(ctx, fmt.Sprintf("movie/%d/release_dates", id), &data)
	return data.Results, err
}

func (c *Client) SeasonAirDates(ctx context.Context, id, season int) ([]AiredEpisode, error) {
	var data struct {
		Episodes []AiredEpisode `json:"episodes"`
	}
	err := c.releaseData(ctx, fmt.Sprintf("tv/%d/season/%d", id, season), &data)
	return data.Episodes, err
}
