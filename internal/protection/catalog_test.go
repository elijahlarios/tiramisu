package protection

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"tiramisu/internal/catalog/tmdb"
)

func TestCatalogAvailabilityFailsClosed(t *testing.T) {
	date := "2021-10-01"
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(503)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/find/"):
			fmt.Fprintf(w, `{"movie_results":[{"id":1,"title":"Dune","original_title":"Dune","release_date":%q}],"tv_results":[{"id":2,"name":"Show","first_air_date":"2020-01-01"}]}`, date)
		case strings.HasSuffix(r.URL.Path, "/release_dates"):
			fmt.Fprint(w, `{"results":[{"iso_3166_1":"US","release_dates":[{"type":4,"release_date":"2022-01-01T00:00:00.000Z"}]}]}`)
		case strings.HasSuffix(r.URL.Path, "/season/1"):
			fmt.Fprint(w, `{"episodes":[{"episode_number":1,"air_date":"2020-01-01"},{"episode_number":2,"air_date":"2099-01-01"},{"episode_number":3,"air_date":""}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	old := tmdb.SetBaseURLForTest(server.URL)
	defer tmdb.SetBaseURLForTest(old)
	p := Config{StrictIdentity: true, Availability: "digital_physical", ReleaseRegion: "US"}
	run := func() error {
		_, err := p.MovieIdentity(context.Background(), tmdb.NewClient("test"), "tt1160419", "Dune", 2021)
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	date = "2099-01-01"
	if err := run(); err == nil {
		t.Fatal("future title accepted")
	}
	date = ""
	if err := run(); err == nil {
		t.Fatal("unknown date accepted")
	}
	date = "2021-10-01"
	fail = true
	if err := run(); err == nil {
		t.Fatal("TMDB failure accepted")
	}
	fail = false
	aired, err := p.AiredEpisodes(context.Background(), tmdb.NewClient("test"), "tt1234567", 1)
	if err != nil || !aired[1] || aired[2] || aired[3] || aired[4] {
		t.Fatalf("aired=%v err=%v", aired, err)
	}
}
