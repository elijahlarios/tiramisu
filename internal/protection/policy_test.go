package protection

import (
	"math"
	"testing"
	"time"
	"tiramisu/internal/catalog/tmdb"
)

func TestStrictIdentity(t *testing.T) {
	p := Config{StrictIdentity: true}
	movie := Identity{Titles: []string{"Dune"}, Year: 2021, IMDB: "tt1160419"}
	for _, tc := range []struct {
		name, id string
		want     Identity
		ok       bool
	}{
		{"Dune.2021.2160p.mkv", "", movie, true},
		{"Dune.Part.Two.2024.2160p.mkv", "", movie, false},
		{"Dune.1984.2160p.mkv", "", movie, false},
		{"Dune.2021.tt0087182.2160p.mkv", "", movie, false},
		{"Dune_2021_tt0087182.mkv", "", movie, false},
		{"Dune.2021.tt1160419.tt0087182.mkv", "", movie, false},
		{"Dune.2021.2160p.mkv", "tt0087182", movie, false},
		{"Dune.2021.2160p.mkv", "tt1160419", movie, true},
		{"Dune.2160p.mkv", "", movie, false},
		{"Dune Messiah.2021.2160p.mkv", "", movie, false},
		{"1917.2019.2160p.mkv", "", Identity{Titles: []string{"1917"}, Year: 2019, IMDB: "tt8579674"}, true},
		{"Show.2024.S01E02.1080p.mkv", "", Identity{Titles: []string{"Show"}, Year: 2024, IMDB: "tt1234567", TV: true, Season: 1, Episode: 2}, true},
		{"Show.S01E02.1080p.mkv", "", Identity{Titles: []string{"Show"}, Year: 2024, IMDB: "tt1234567", TV: true, Season: 1, Episode: 2}, false},
		{"Show.2015.S01E02.1080p.mkv", "", Identity{Titles: []string{"Show"}, Year: 2024, IMDB: "tt1234567", TV: true, Season: 1, Episode: 2}, false},
		{"Show.S01E03.1080p.mkv", "", Identity{Titles: []string{"Show"}, Year: 2024, IMDB: "tt1234567", TV: true, Season: 1, Episode: 2}, false},
		{"E02.mkv", "", Identity{Titles: []string{"Show"}, Year: 2024, IMDB: "tt1234567", TV: true}, false},
	} {
		t.Run(tc.name+tc.id, func(t *testing.T) {
			err := p.Match(tc.name, tc.id, tc.want)
			if (err == nil) != tc.ok {
				t.Fatalf("Match()=%v, want pass=%v", err, tc.ok)
			}
		})
	}
	if err := (Config{}).Match("wrong", "wrong", Identity{}); err != nil {
		t.Fatal("legacy policy changed", err)
	}
}

func TestSuspiciousFiles(t *testing.T) {
	p := Config{SuspiciousFiles: true}
	for _, name := range []string{"movie.mkv.exe", "movie.EXE.mkv", "dir/setup.py", "dir/../movie.mkv", "/tmp/movie.mkv", `C:\movie.mkv`, `..\movie.mkv`, "movie\u202ekvm.exe", "movie.mkv\x00", "archive.rar", "file.ps1", "folder/setup.dll", "Installer.app/Contents/code", "payload.tar.gz"} {
		if err := p.CheckPaths([]string{"movie.mkv", name}); err == nil {
			t.Errorf("accepted %q", name)
		}
		if err := (Config{}).CheckPaths([]string{name}); err != nil {
			t.Errorf("legacy rejected %q", name)
		}
	}
	if err := p.CheckPaths([]string{"Dune/movie.mkv", "Dune/subtitles.en.srt", "Dune/info.nfo", "Dune/poster.jpg"}); err != nil {
		t.Fatal(err)
	}
}

func TestSizeRange(t *testing.T) {
	r := &SizeRange{MinGB: 1, MaxGB: 3}
	for _, tc := range []struct {
		gb           float64
		metadata, ok bool
	}{{0, false, true}, {0, true, false}, {1, true, true}, {3, true, true}, {.5, true, false}, {4, true, false}, {-1, false, false}, {math.NaN(), true, false}, {math.Inf(1), true, false}} {
		if got := r.Allows(tc.gb, tc.metadata); got != tc.ok {
			t.Errorf("%v metadata=%v got=%v", tc.gb, tc.metadata, got)
		}
	}
	if !(&SizeRange{}).Allows(99, true) {
		t.Fatal("explicit unbounded range")
	}
	if !(*SizeRange)(nil).Allows(0, true) {
		t.Fatal("absent profile changed behavior")
	}
}

func TestAudioIsAnExplicitLabelPreference(t *testing.T) {
	standard := Config{AudioPreference: "standard"}
	descriptive := Config{AudioPreference: "descriptive"}
	for _, name := range []string{"Movie Audio.Description 1080p", "Movie descriptive audio", "Movie audio-described"} {
		if standard.AudioRank(name) != -1 || descriptive.AudioRank(name) != 1 {
			t.Errorf("not recognized %s", name)
		}
	}
	for _, name := range []string{"Ad Astra", "Movie AD 1080p", "Movie DDP Atmos", "Movie Dual Audio"} {
		if standard.AudioRank(name) != 0 || descriptive.AudioRank(name) != 0 {
			t.Errorf("false positive %s", name)
		}
	}
}

func TestAvailabilityDatesAndRegions(t *testing.T) {
	now := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	for _, date := range []string{"", "2026", "bad", "2026-12-07"} {
		if Released(date, now) {
			t.Errorf("accepted %q", date)
		}
	}
	if !Released("2026-12-06", now) {
		t.Fatal("release day")
	}
	groups := []tmdb.RegionalReleaseDates{{Region: "US", Dates: []tmdb.ReleaseDate{{Type: 3, Date: "2026-01-01T00:00:00.000Z"}, {Type: 4, Date: "2027-01-01T00:00:00Z"}}}, {Region: "GB", Dates: []tmdb.ReleaseDate{{Type: 5, Date: "2026-02-01T00:00:00Z"}}}}
	p := Config{Availability: "digital_physical", ReleaseRegion: "US"}
	if p.HasRelease(groups, now) {
		t.Fatal("theatrical or future is not digital availability")
	}
	p.ReleaseRegion = "GB"
	if !p.HasRelease(groups, now) {
		t.Fatal("physical release missed")
	}
	p.ReleaseRegion = ""
	if !p.HasRelease(groups, now) {
		t.Fatal("any region")
	}
}

func TestQueueDefaultsAndValidation(t *testing.T) {
	var legacy *QueueConfig
	n, span := legacy.Thresholds()
	if n != 3 || span != 24*time.Hour || legacy.KeepUnreplaced() {
		t.Fatal("legacy changed")
	}
	q := &QueueConfig{}
	if !q.Audit() || !q.KeepUnreplaced() {
		t.Fatal("new config must not delete")
	}
	n, span = (&QueueConfig{Failures: 6, MinSpanHours: 48}).Thresholds()
	if n != 6 || span != 48*time.Hour {
		t.Fatal("threshold ignored")
	}
	for _, p := range []Config{{Availability: "typo"}, {ReleaseRegion: "usa"}, {AudioPreference: "AD"}, {Queue: &QueueConfig{Mode: "delete"}}, {Queue: &QueueConfig{MinSpanHours: -1}}, {MovieSize: &SizeRange{MinGB: 4, MaxGB: 2}}, {EpisodeSize: &SizeRange{MinGB: -1}}} {
		if p.Validate() == nil {
			t.Errorf("accepted invalid configuration %+v", p)
		}
	}
}
