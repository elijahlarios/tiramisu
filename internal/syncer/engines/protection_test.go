package engines

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"tiramisu/internal/catalog/tmdb"
	"tiramisu/internal/config"
	"tiramisu/internal/library"
	"tiramisu/internal/metadb"
	"tiramisu/internal/protection"
	"tiramisu/internal/prowlarr"
)

const protectionHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type protectionBackend struct {
	files         []FileStat
	adds, removes int
	infoErr       error
}

func (b *protectionBackend) Add(context.Context, string, string) (string, bool, error) {
	b.adds++
	return protectionHash, true, nil
}
func (b *protectionBackend) AddTorrentFile(context.Context, []byte, string) (string, error) {
	return protectionHash, nil
}
func (b *protectionBackend) Info(context.Context, string) (*TorrentStats, error) {
	return &TorrentStats{FileStats: b.files}, b.infoErr
}
func (b *protectionBackend) Remove(context.Context, string) error       { b.removes++; return nil }
func (b *protectionBackend) Refs(context.Context) ([]TorrentRef, error) { return nil, nil }
func (b *protectionBackend) Hydrated(context.Context) ([]string, error) { return nil, nil }

func protectionServer(t *testing.T, release, date string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/find/") {
			fmt.Fprintf(w, `{"movie_results":[{"id":1,"title":"Dune","release_date":%q}]}`, date)
			return
		}
		if strings.Contains(r.URL.Path, "/stream/") {
			_ = json.NewEncoder(w).Encode(map[string]any{"streams": []any{map[string]string{"name": "Torrentio 4K", "title": release + "\n👤 50\n💾 12 GB", "infoHash": protectionHash}}})
			return
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(server.Close)
	old := tmdb.SetBaseURLForTest(server.URL)
	t.Cleanup(func() { tmdb.SetBaseURLForTest(old) })
	return server.URL
}

func TestMovieProtectionBeforeStubCreation(t *testing.T) {
	for _, tc := range []struct {
		name, release, date, file string
		extra                     bool
		p                         protection.Config
		created                   bool
		adds                      int
	}{
		{name: "legacy allows mismatched file", release: "Dune.2021.2160p", date: "2021-01-01", file: "Other.1984.mkv", created: true, adds: 1},
		{name: "strict correct", release: "Dune.2021.2160p", date: "2021-01-01", file: "Dune.2021.mkv", p: protection.Config{StrictIdentity: true}, created: true, adds: 1},
		{name: "wrong listing", release: "Dune.Part.Two.2024.2160p", date: "2021-01-01", file: "Dune.2021.mkv", p: protection.Config{StrictIdentity: true}, adds: 0},
		{name: "mislabelled contents", release: "Dune.2021.2160p", date: "2021-01-01", file: "Other.1984.mkv", p: protection.Config{StrictIdentity: true}, adds: 1},
		{name: "future release", release: "Dune.2021.2160p", date: "2099-01-01", file: "Dune.2021.mkv", p: protection.Config{Availability: "released"}, adds: 0},
		{name: "unknown date", release: "Dune.2021.2160p", file: "Dune.2021.mkv", p: protection.Config{Availability: "released"}, adds: 0},
		{name: "unsafe attachment", release: "Dune.2021.2160p", date: "2021-01-01", file: "Dune.2021.mkv", extra: true, p: protection.Config{SuspiciousFiles: true}, adds: 1},
		{name: "size profile", release: "Dune.2021.2160p", date: "2021-01-01", file: "Dune.2021.mkv", p: protection.Config{MovieSize: &protection.SizeRange{MaxGB: 8}}, adds: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := protectionServer(t, tc.release, tc.date)
			dir := t.TempDir()
			backend := &protectionBackend{files: []FileStat{{ID: 1, Path: tc.file, Length: 12 << 30}}}
			if tc.extra {
				backend.files = append(backend.files, FileStat{ID: 2, Path: "setup.exe", Length: 1024})
			}
			e := NewMovieGoEngine(MovieEngineConfig{Torrents: backend, GoStormURL: "http://test", TorrentioURL: url, MoviesDir: dir, StateDir: t.TempDir(), LogsDir: t.TempDir(), Weights: config.DefaultMovieWeights(), Protection: tc.p})
			got := e.evaluateTitle(context.Background(), "tt1160419", "Dune", "2021-01-01", 2021, movieFile{}, map[string]bool{})
			if got != tc.created || backend.adds != tc.adds {
				t.Fatalf("created=%v adds=%d, want %v/%d", got, backend.adds, tc.created, tc.adds)
			}
			files, _ := filepath.Glob(filepath.Join(dir, "*.mkv"))
			if (len(files) > 0) != tc.created {
				t.Fatalf("stubs=%v", files)
			}
			if !tc.created && tc.adds > 0 && backend.removes != 1 {
				t.Fatalf("rejected unused release not released: %d", backend.removes)
			}
		})
	}
}

func TestSeparateTVSizesAndTorrentioFileScope(t *testing.T) {
	e := &TVGoEngine{reITA: CompileLanguageRegex(nil, nil), weights: config.DefaultTVWeights(), reExclLang: CompileLanguageRegex(nil, nil), protection: protection.Config{EpisodeSize: &protection.SizeRange{MinGB: .25, MaxGB: 2}, SeasonPackSize: &protection.SizeRange{MinGB: 5, MaxGB: 25}}}
	stream := func(title string, gb float64, file bool) *TVStream {
		return e.classifyStream(prowlarr.Stream{Title: title + "\n👤 50", SizeGB: gb, SizeIsFile: file, InfoHash: protectionHash})
	}
	if stream("Show.S01E01.1080p", 1, false) == nil {
		t.Fatal("episode within bounds rejected")
	}
	if stream("Show.S01E01.1080p", 10, false) != nil {
		t.Fatal("episode used pack bounds")
	}
	if stream("Show.S01.1080p", 10, false) == nil {
		t.Fatal("pack used episode bounds")
	}
	if stream("Show.S01.1080p", 30, false) != nil {
		t.Fatal("pack max ignored")
	}
	if stream("Show.S01.1080p", 1, true) == nil {
		t.Fatal("Torrentio selected episode mistaken for total pack size")
	}
	if !e.episodeSizeOK(512<<20, "Show", true) || e.episodeSizeOK(3<<30, "Show", false) {
		t.Fatal("actual episode size limits ignored")
	}
	info := &TorrentStats{FileStats: []FileStat{{Path: "Show.S01E01.mkv", Length: 1 << 30}, {Path: "Show.S01E02.mkv", Length: 1 << 30}}}
	if library.CheckTorrentFiles(e.protection, info, true) == nil {
		t.Fatal("actual total below pack minimum accepted")
	}
}

func TestTVFullpackRejectsUnsafeAndWrongFiles(t *testing.T) {
	for _, unsafe := range []bool{false, true} {
		t.Run(fmt.Sprint(unsafe), func(t *testing.T) {
			dir := t.TempDir()
			b := &protectionBackend{files: []FileStat{{ID: 1, Path: "Show.2024.S01E01.mkv", Length: 2 << 30}, {ID: 2, Path: "Other.2024.S01E02.mkv", Length: 2 << 30}}}
			if unsafe {
				b.files[1] = FileStat{ID: 2, Path: "run.cmd", Length: 20}
			}
			e := NewTVGoEngine(TVEngineConfig{Torrents: b, GoStormURL: "http://test", TVDir: dir, LogsDir: t.TempDir(), StateDir: t.TempDir(), Weights: config.DefaultTVWeights(), Protection: protection.Config{StrictIdentity: true, SuspiciousFiles: true}}, nil)
			n := e.processFullpack(context.Background(), "Show", "tt1234567", TVStream{Hash: protectionHash, Title: "Show.2024.S01.1080p", Season: 1, IsFullpack: true}, "2024-01-01", []string{"Show"})
			if n != 0 || b.removes != 1 {
				t.Fatalf("created=%d removes=%d", n, b.removes)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatal("wrote partial pack")
			}
		})
	}
}

func TestWatchlistProtectionIsAppliedToEarlyProwlarrAndTorrentioResults(t *testing.T) {
	// The same shared identity filter runs on every return path of getStreams.
	url := protectionServer(t, "Wrong.Movie.2021.2160p", "2021-01-01")
	e := NewWatchlistGoEngine(WatchlistConfig{TorrentioURL: url, LogsDir: t.TempDir(), Protection: protection.Config{StrictIdentity: true}, Weights: config.DefaultMovieWeights()})
	streams, err := e.getStreams(context.Background(), "tt1160419", "Dune", 2021)
	if err != nil || len(streams) != 0 {
		t.Fatalf("streams=%v err=%v", streams, err)
	}
}

func TestQueueAuditThresholdsAndNoUnreplacedDeletion(t *testing.T) {
	db, err := metadb.New(filepath.Join(t.TempDir(), "state.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	_, err = db.SQL().Exec(`INSERT INTO metadata_failures(hash,fail_count,first_fail,last_fail) VALUES(?,?,?,?)`, protectionHash, 4, now-49*3600, now)
	if err != nil {
		t.Fatal(err)
	}
	logger := log.New(io.Discard, "", 0)
	path := filepath.Join(t.TempDir(), "Dune.mkv")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	mf := movieFile{hash: protectionHash, path: path}
	for _, mode := range []string{"", "audit", "off", "replace"} {
		e := &MovieGoEngine{db: db, logger: logger, protection: protection.Config{Queue: &protection.QueueConfig{Mode: mode}}, noMKVCache: map[string]CacheEntry{}, recheckCache: map[string]CacheEntry{}, noStreamsCache: map[string]CacheEntry{}, addFailCache: map[string]CacheEntry{}}
		e.flagDeadTitles(map[string]movieFile{"tt1160419": mf})
		if e.deadTitles["tt1160419"] != (mode == "replace") {
			t.Fatalf("mode=%s flags=%v", mode, e.deadTitles)
		}
		e.deadTitles["tt1160419"] = true
		if e.dropDeadStub(context.Background(), "tt1160419", mf, true, true) {
			t.Fatal("new queue deleted unreplaced stub")
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	e := &MovieGoEngine{db: db, logger: logger, protection: protection.Config{Queue: &protection.QueueConfig{Mode: "replace", Failures: 5}}}
	e.flagDeadTitles(map[string]movieFile{"tt1160419": mf})
	if len(e.deadTitles) != 0 {
		t.Fatal("ignored threshold")
	}
	if err := db.UpsertEpisode("show_s01e01", metadb.EpisodeEntry{Hash: protectionHash, FilePath: path}); err != nil {
		t.Fatal(err)
	}
	tv := &TVGoEngine{db: db, logger: logger, protection: protection.Config{Queue: &protection.QueueConfig{}}, registry: map[string]TVEpisodeEntry{"show_s01e01": {Hash: protectionHash, FilePath: path}}}
	if packs := tv.flagDeadPacks(); len(packs) != 0 || len(tv.deadEpisodeKeys) != 0 || len(tv.deadPackHashes) != 0 {
		t.Fatal("audit mutated TV state")
	}
	tv.dropReplacedPack(context.Background(), deadPack{Hash: protectionHash, Seasons: []int{1}, Episodes: []metadb.EpisodeEntry{{EpisodeKey: "show_s01e01", Hash: protectionHash, FilePath: path}}}, map[int]seasonSearch{1: {Complete: true, RawSeen: true}})
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.GetEpisode("show_s01e01"); err != nil || !ok {
		t.Fatal("audit removed registry row")
	}
}

func TestAudioPreferencePreservesDefaultRanking(t *testing.T) {
	e := &MovieGoEngine{weights: config.DefaultMovieWeights(), reExclLang: CompileLanguageRegex(nil, nil), reITA: CompileLanguageRegex(nil, nil), logger: log.New(io.Discard, "", 0)}
	streams := []prowlarr.Stream{{Title: "Film.2021.2160p.Audio.Description\n👤 50", SizeGB: 12}, {Title: "Film.2021.1080p\n👤 50", SizeGB: 5}}
	if got := e.filterMovieStreams(streams); len(got) != 2 || !got[0].Is4K {
		t.Fatal("default ranking changed")
	}
	e.protection.AudioPreference = "standard"
	if got := e.filterMovieStreams(streams); len(got) != 2 || got[0].Is4K {
		t.Fatal("standard preference ignored")
	}
	e.protection.AudioPreference = "descriptive"
	if got := e.filterMovieStreams(streams); len(got) != 2 || !got[0].Is4K {
		t.Fatal("descriptive preference ignored")
	}
}

func TestReplaceModeAcceptsEqualQualityWithoutDowngrade(t *testing.T) {
	e := &MovieGoEngine{}
	if blocked, _ := e.movieCandidateBlocked(true, 100, 100); !blocked {
		t.Fatal("legacy upgrade threshold changed")
	}
	e.protection.Queue = &protection.QueueConfig{Mode: "replace"}
	if blocked, _ := e.movieCandidateBlocked(true, 100, 100); blocked {
		t.Fatal("dead release cannot be replaced at equal quality")
	}
	if blocked, _ := e.movieCandidateBlocked(true, 99, 100); !blocked {
		t.Fatal("replacement downgraded quality")
	}
	if blocked, _ := e.movieCandidateBlocked(false, 100, 100); !blocked {
		t.Fatal("live title unnecessarily replaced")
	}
}

func TestMovieSearcherUsesProtection(t *testing.T) {
	url := protectionServer(t, "Dune.Part.Two.2024.2160p", "2021-01-01")
	s := NewMovieSearcher(SearchConfig{TorrentioURL: url, Protection: protection.Config{StrictIdentity: true}, MovieWeights: config.DefaultMovieWeights()})
	result, err := s.Search(context.Background(), "tt1160419", "Dune", 2021)
	if err != nil || len(result.Candidates) != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestWatchlistRejectedProwlarrResultDoesNotSuppressFallback(t *testing.T) {
	torrentioURL := protectionServer(t, "Dune.2021.2160p", "2021-01-01")
	pr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/indexer" {
			fmt.Fprint(w, `[]`)
			return
		}
		_ = json.NewEncoder(w).Encode([]prowlarr.ProwlarrResult{{Title: "Dune.1984.2160p", IMDBID: 87182, InfoHash: protectionHash, Seeders: 50, Size: 12 << 30}})
	}))
	defer pr.Close()
	e := NewWatchlistGoEngine(WatchlistConfig{TorrentioURL: torrentioURL, LogsDir: t.TempDir(), ProwlarrCfg: prowlarr.ConfigProwlarr{Enabled: true, URL: pr.URL}, Protection: protection.Config{StrictIdentity: true}, Weights: config.DefaultMovieWeights()})
	streams, err := e.getStreams(context.Background(), "tt1160419", "Dune", 2021)
	if err != nil || len(streams) != 1 || !strings.Contains(streams[0].Title, "2021") {
		t.Fatalf("streams=%v err=%v", streams, err)
	}
}
